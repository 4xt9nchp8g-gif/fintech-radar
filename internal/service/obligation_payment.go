package service

import (
	"context"
	"errors"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

var ErrObligationNotFound = errors.New("обязательство не найдено")

// PayObligation атомарно записывает оплату обязательства.
func PayObligation(
	ctx context.Context,
	pool *pgxpool.Pool,
	rdb *redis.Client,
	userID int64,
	obligationID int64,
	operationID pgtype.UUID,
) (TransactionResult, error) {

	return payObligation(ctx, pool, rdb, userID, obligationID, operationID, nil, 0)
}

var ErrObligationStale = errors.New("обязательство изменилось")

// PayObligationActual changes only this payment, not the next recurring amount.
func PayObligationActual(ctx context.Context, pool *pgxpool.Pool, rdb *redis.Client, userID, obligationID int64, operationID pgtype.UUID, expected storage.Obligation, actual int64) (TransactionResult, error) {
	if actual <= 0 || expected.ID != obligationID || expected.UserID != userID {
		return TransactionResult{}, ErrObligationStale
	}
	return payObligation(ctx, pool, rdb, userID, obligationID, operationID, &expected, actual)
}

func obligationConfirmationMatches(ob, expected storage.Obligation) bool {
	return ob.ID == expected.ID && ob.UserID == expected.UserID && ob.Title == expected.Title &&
		ob.CategoryID == expected.CategoryID && ob.AmountCents == expected.AmountCents &&
		ob.IsRecurring == expected.IsRecurring && ob.AnchorDay == expected.AnchorDay &&
		ob.DueDate.Valid && expected.DueDate.Valid && ob.DueDate.Time.Equal(expected.DueDate.Time)
}

func payObligation(ctx context.Context, pool *pgxpool.Pool, rdb *redis.Client, userID, obligationID int64, operationID pgtype.UUID, expected *storage.Obligation, actual int64) (TransactionResult, error) {

	// 1. Проверяем входные данные.
	if userID <= 0 || obligationID <= 0 {
		return TransactionResult{}, errors.New("некорректный ID")
	}

	if !operationID.Valid {
		return TransactionResult{}, errors.New("некорректный UUID")
	}

	// 2. Открываем транзакцию.
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel: pgx.ReadCommitted,
	})
	if err != nil {
		return TransactionResult{}, fmt.Errorf(
			"начать транзакцию: %w", err,
		)
	}

	defer tx.Rollback(ctx)

	queries := storage.New(tx)

	// 3. Блокируем обязательство перед оплатой.
	obligation, err := queries.LockObligationForUpdate(
		ctx,
		storage.LockObligationForUpdateParams{
			ID:     obligationID,
			UserID: userID,
		},
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return TransactionResult{}, ErrObligationNotFound
	}

	if err != nil {
		return TransactionResult{}, fmt.Errorf(
			"получить обязательство: %w", err,
		)
	}

	var result TransactionResult

	// 4. Проверяем, оплачивалось ли обязательство раньше.
	if obligation.PaidAt.Valid {

		if !obligation.PaidTransactionID.Valid {
			return TransactionResult{}, errors.New(
				"отсутствует связь с операцией оплаты",
			)
		}

		result = TransactionResult{
			TransactionID:  obligation.PaidTransactionID.Int64,
			AlreadyApplied: true,
		}

	} else {

		if expected != nil && !obligationConfirmationMatches(obligation, *expected) {
			return TransactionResult{}, ErrObligationStale
		}
		// 5. Получаем основной счёт пользователя.
		account, err := queries.GetDefaultAccount(ctx, userID)

		if errors.Is(err, pgx.ErrNoRows) {
			return TransactionResult{}, ErrTransactionAccountNotFound
		}

		if err != nil {
			return TransactionResult{}, fmt.Errorf(
				"получить основной счёт: %w", err,
			)
		}

		// 6. Формируем запрос на списание.
		amount := obligation.AmountCents
		if actual > 0 {
			amount = actual
		}
		req := TransactionRequest{
			OperationID: operationID,
			UserID:      userID,
			AccountID:   account.ID,
			Type:        "expense",
			AmountCents: amount,
			Category:    "Обязательные платежи",
			Description: fmt.Sprintf(
				"Обязательство #%d: %s",
				obligation.ID,
				obligation.Title,
			),
		}

		// 7. Записываем операцию и изменяем баланс
		// внутри той же транзакции.
		result, err = applyTransactionWithQueries(
			ctx,
			queries,
			req,
		)

		if err != nil {
			return TransactionResult{}, err
		}

		// Если обязательство ещё не оплачено,
		// нельзя привязать к нему ранее созданную операцию.
		if result.AlreadyApplied {
			return TransactionResult{}, ErrTransactionConflict
		}

		if obligation.CategoryID != "" {
			if err := queries.SetTransactionCategoryID(ctx, storage.SetTransactionCategoryIDParams{ID: result.TransactionID, CategoryID: obligation.CategoryID}); err != nil {
				return TransactionResult{}, fmt.Errorf("сохранить категорию оплаты: %w", err)
			}
		}
		result.Title = obligation.Title
		result.ScheduledDate = obligation.DueDate.Time

		// 8. Отмечаем обязательство оплаченным.
		_, err = queries.MarkObligationPaid(
			ctx,
			storage.MarkObligationPaidParams{
				ID:     obligationID,
				UserID: userID,
				PaidTransactionID: pgtype.Int8{
					Int64: result.TransactionID,
					Valid: true,
				},
			},
		)

		if err != nil {
			return TransactionResult{}, fmt.Errorf(
				"отметить обязательство оплаченным: %w", err,
			)
		}

		// 9. Если платёж ежемесячный,
		// создаём следующее обязательство.
		if obligation.IsRecurring {

			if !obligation.AnchorDay.Valid || !obligation.DueDate.Valid {
				return TransactionResult{}, errors.New(
					"некорректные параметры повторения платежа",
				)
			}

			nextDate, err := domain.NextMonthlyDueDate(
				obligation.DueDate.Time,
				int(obligation.AnchorDay.Int16),
			)

			if err != nil {
				return TransactionResult{}, fmt.Errorf(
					"рассчитать следующую дату: %w", err,
				)
			}

			result.NextScheduledDate = nextDate

			_, err = queries.CreateScheduledObligation(
				ctx,
				storage.CreateScheduledObligationParams{
					UserID:      userID,
					Title:       obligation.Title,
					CategoryID:  obligation.CategoryID,
					AmountCents: obligation.AmountCents,
					DueDate: pgtype.Date{
						Time:  nextDate,
						Valid: true,
					},
					IsRecurring: true,
					AnchorDay:   obligation.AnchorDay,
				},
			)

			if err != nil {
				return TransactionResult{}, fmt.Errorf(
					"создать следующее обязательство: %w", err,
				)
			}
		}
	}

	// 10. Фиксируем все изменения.
	if err := tx.Commit(ctx); err != nil {
		return TransactionResult{}, fmt.Errorf(
			"зафиксировать оплату: %w", err,
		)
	}

	// 11. Инвалидируем кэш после успешного COMMIT.
	invalidateTransactionCache(ctx, rdb, userID)

	return result, nil
}
