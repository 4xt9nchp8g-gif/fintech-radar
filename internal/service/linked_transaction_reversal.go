package service

import (
	"context"
	"errors"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// restoreLinkedTransaction восстанавливает состояние связанного
// обязательства или дохода внутри той же транзакции PostgreSQL.
func restoreLinkedTransaction(
	ctx context.Context,
	queries *storage.Queries,
	userID int64,
	original storage.Transaction,
) error {

	obligation, err := queries.GetPaidObligationForReversal(
		ctx,
		storage.GetPaidObligationForReversalParams{
			TransactionID: original.ID,
			UserID:        userID,
		},
	)

	if err == nil {
		if original.Type != "expense" {
			return ErrTransactionReversalNotAllowed
		}

		_, err = queries.ReopenPaidObligation(
			ctx,
			storage.ReopenPaidObligationParams{
				ID:     obligation.ID,
				UserID: userID,
			},
		)

		if err != nil {
			return fmt.Errorf("восстановить обязательство: %w", err)
		}

		return nil
	}

	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("получить обязательство: %w", err)
	}

	receipt, err := queries.GetIncomeReceiptForReversal(
		ctx,
		storage.GetIncomeReceiptForReversalParams{
			TransactionID: original.ID,
			UserID:        userID,
		},
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTransactionLinked
	}

	if err != nil {
		return fmt.Errorf("получить поступление: %w", err)
	}

	if original.Type != "income" {
		return ErrTransactionReversalNotAllowed
	}

	source, err := queries.LockIncomeSourceForUpdate(
		ctx,
		storage.LockIncomeSourceForUpdateParams{
			ID:     receipt.SourceID,
			UserID: userID,
		},
	)

	if err != nil {
		return fmt.Errorf("заблокировать источник: %w", err)
	}

	hasLater, err := queries.HasLaterActiveIncomeReceipt(
		ctx,
		storage.HasLaterActiveIncomeReceiptParams{
			SourceID:      receipt.SourceID,
			ScheduledDate: receipt.ScheduledDate,
		},
	)

	if err != nil {
		return fmt.Errorf("проверить следующие доходы: %w", err)
	}

	if hasLater {
		return fmt.Errorf(
			"%w: существуют более поздние подтверждения",
			ErrTransactionLinked,
		)
	}

	if source.AmountCents != original.AmountCents ||
		!source.NextIncomeDate.Valid ||
		!receipt.ScheduledDate.Valid {
		return ErrTransactionLinked
	}

	scheduled := incomeCalendarDate(receipt.ScheduledDate.Time)
	current := incomeCalendarDate(source.NextIncomeDate.Time)

	expectedDescription := fmt.Sprintf(
		"Источник #%d: %s (%s)",
		source.ID,
		source.Title,
		scheduled.Format("2006-01-02"),
	)

	if !original.Description.Valid ||
		original.Description.String != expectedDescription {
		return ErrTransactionLinked
	}

	// Проверяем, не изменилось ли расписание после получения дохода.
	if source.Frequency == "once" {
		if source.IsActive || !current.Equal(scheduled) {
			return ErrTransactionLinked
		}
	} else {
		expectedNext, err := domain.NextRecurringIncomeDate(
			scheduled,
			source.Frequency,
			int(source.AnchorDay.Int16),
		)

		if err != nil {
			return err
		}

		if !source.IsActive || !current.Equal(expectedNext) {
			return ErrTransactionLinked
		}
	}

	// Сохраняем старое поступление в истории, но помечаем отменённым.
	_, err = queries.MarkIncomeReceiptReversed(
		ctx,
		receipt.ID,
	)
	if err != nil {
		return fmt.Errorf("отметить доход отменённым: %w", err)
	}

	// Восстанавливаем ближайшую дату и активность источника.
	_, err = queries.RestoreIncomeSourceDate(
		ctx,
		storage.RestoreIncomeSourceDateParams{
			SourceID:     source.ID,
			UserID:       userID,
			RestoredDate: receipt.ScheduledDate,
		},
	)

	if err != nil {
		return fmt.Errorf("восстановить дату дохода: %w", err)
	}

	return nil
}
