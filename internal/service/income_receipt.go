package service

import (
	"context"
	"errors"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

var ErrIncomeSourceStale = errors.New("источник дохода или дата поступления изменились")

// ReceiveIncome preserves the previously tested service API.
func ReceiveIncome(ctx context.Context, pool *pgxpool.Pool, rdb *redis.Client, userID, sourceID int64, scheduledDate time.Time, operationID pgtype.UUID) (TransactionResult, error) {
	return receiveIncome(ctx, pool, rdb, userID, sourceID, scheduledDate, operationID, nil, 0)
}

// ReceiveIncomeChecked verifies the settings the user saw on the confirmation
// screen while holding the same row lock as the credit operation.
func ReceiveIncomeChecked(ctx context.Context, pool *pgxpool.Pool, rdb *redis.Client, userID, sourceID int64, scheduledDate time.Time, operationID pgtype.UUID, expected storage.IncomeSource) (TransactionResult, error) {
	if expected.ID != sourceID || expected.UserID != userID {
		return TransactionResult{}, ErrIncomeSourceStale
	}
	return receiveIncome(ctx, pool, rdb, userID, sourceID, scheduledDate, operationID, &expected, 0)
}

// ReceiveIncomeActual records the actual amount for this occurrence only.
func ReceiveIncomeActual(ctx context.Context, pool *pgxpool.Pool, rdb *redis.Client, userID, sourceID int64, scheduledDate time.Time, operationID pgtype.UUID, expected storage.IncomeSource, actual int64) (TransactionResult, error) {
	if actual <= 0 || expected.ID != sourceID || expected.UserID != userID {
		return TransactionResult{}, ErrIncomeSourceStale
	}
	return receiveIncome(ctx, pool, rdb, userID, sourceID, scheduledDate, operationID, &expected, actual)
}

func incomeConfirmationMatches(source, expected storage.IncomeSource) bool {
	return source.ID == expected.ID && source.UserID == expected.UserID &&
		source.Title == expected.Title && source.CategoryID == expected.CategoryID && source.AmountCents == expected.AmountCents &&
		source.Frequency == expected.Frequency && source.AnchorDay == expected.AnchorDay &&
		source.NextIncomeDate.Valid && expected.NextIncomeDate.Valid &&
		incomeCalendarDate(source.NextIncomeDate.Time).Equal(incomeCalendarDate(expected.NextIncomeDate.Time))
}

func receiveIncome(ctx context.Context, pool *pgxpool.Pool, rdb *redis.Client, userID, sourceID int64, scheduledDate time.Time, operationID pgtype.UUID, expected *storage.IncomeSource, actual int64) (TransactionResult, error) {
	if userID <= 0 || sourceID <= 0 {
		return TransactionResult{}, errors.New("некорректный ID")
	}
	if !operationID.Valid || scheduledDate.IsZero() {
		return TransactionResult{}, errors.New("некорректные параметры операции")
	}
	scheduledDate = incomeCalendarDate(scheduledDate)
	date := pgtype.Date{Time: scheduledDate, Valid: true}

	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return TransactionResult{}, fmt.Errorf("начать транзакцию: %w", err)
	}
	defer tx.Rollback(ctx)
	queries := storage.New(tx)

	source, err := queries.LockIncomeSourceForUpdate(ctx, storage.LockIncomeSourceForUpdateParams{ID: sourceID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return TransactionResult{}, ErrIncomeSourceNotFound
	}
	if err != nil {
		return TransactionResult{}, fmt.Errorf("заблокировать источник дохода: %w", err)
	}

	receipt, err := queries.GetIncomeReceipt(ctx, storage.GetIncomeReceiptParams{SourceID: sourceID, ScheduledDate: date, UserID: userID})
	var result TransactionResult
	if err == nil {
		// Check history before active/date settings so a retry stays idempotent.
		result = TransactionResult{TransactionID: receipt.TransactionID, AlreadyApplied: true}
	} else if errors.Is(err, pgx.ErrNoRows) {
		if !source.IsActive || !source.NextIncomeDate.Valid || !incomeCalendarDate(source.NextIncomeDate.Time).Equal(scheduledDate) {
			return TransactionResult{}, ErrIncomeSourceStale
		}
		if expected != nil && !incomeConfirmationMatches(source, *expected) {
			return TransactionResult{}, ErrIncomeSourceStale
		}

		account, err := queries.GetDefaultAccount(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return TransactionResult{}, ErrTransactionAccountNotFound
		}
		if err != nil {
			return TransactionResult{}, fmt.Errorf("получить основной счёт: %w", err)
		}
		amount := source.AmountCents
		if actual > 0 {
			amount = actual
		}
		req := TransactionRequest{
			OperationID: operationID, UserID: userID, AccountID: account.ID,
			Type: "income", AmountCents: amount, Category: "Регулярные доходы",
			Description: fmt.Sprintf("Источник #%d: %s (%s)", sourceID, source.Title, scheduledDate.Format(time.DateOnly)),
		}
		result, err = applyTransactionWithQueries(ctx, queries, req)
		if err != nil {
			return TransactionResult{}, err
		}
		if result.AlreadyApplied {
			return TransactionResult{}, ErrTransactionConflict
		}

		if source.CategoryID != "" {
			if err := queries.SetTransactionCategoryID(ctx, storage.SetTransactionCategoryIDParams{ID: result.TransactionID, CategoryID: source.CategoryID}); err != nil {
				return TransactionResult{}, fmt.Errorf("сохранить категорию поступления: %w", err)
			}
		}
		result.Title = source.Title
		result.ScheduledDate = scheduledDate

		_, err = queries.CreateIncomeReceipt(ctx, storage.CreateIncomeReceiptParams{SourceID: sourceID, ScheduledDate: date, TransactionID: result.TransactionID})
		if err != nil {
			return TransactionResult{}, fmt.Errorf("записать получение дохода: %w", err)
		}

		if source.Frequency == "once" {
			_, err = queries.DeactivateIncomeSource(ctx, storage.DeactivateIncomeSourceParams{ID: sourceID, UserID: userID})
		} else {
			nextDate, dateErr := domain.NextRecurringIncomeDate(scheduledDate, source.Frequency, int(source.AnchorDay.Int16))
			if dateErr != nil {
				return TransactionResult{}, dateErr
			}
			result.NextScheduledDate = nextDate

			_, err = queries.AdvanceIncomeSource(ctx, storage.AdvanceIncomeSourceParams{
				ID: sourceID, UserID: userID, PreviousDate: date,
				NextDate: pgtype.Date{Time: nextDate, Valid: true},
			})
		}
		if err != nil {
			return TransactionResult{}, fmt.Errorf("обновить источник дохода: %w", err)
		}
	} else {
		return TransactionResult{}, fmt.Errorf("проверить получение дохода: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return TransactionResult{}, fmt.Errorf("зафиксировать получение дохода: %w", err)
	}
	invalidateTransactionCache(ctx, rdb, userID)
	return result, nil
}
