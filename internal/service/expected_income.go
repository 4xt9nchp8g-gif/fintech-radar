package service

import (
	"context"
	"errors"
	"fintech-radar/internal/storage"
	"fmt"
	"time"
)

var ErrIncomeDue = errors.New(
	"ожидаемый доход требует подтверждения",
)

// ExpectedIncome описывает ближайший ожидаемый доход.
type ExpectedIncome struct {
	Date        time.Time
	AmountCents int64
	DueCount    int
}

// GetNextIncome получает ближайшие будущие поступления.
func GetNextIncome(
	ctx context.Context,
	queries *storage.Queries,
	userID int64,
	today time.Time,
) (ExpectedIncome, error) {

	var result ExpectedIncome

	today = incomeCalendarDate(today)

	sources, err := queries.ListIncomeSources(ctx, userID)
	if err != nil {
		return result, fmt.Errorf(
			"получить источники дохода: %w", err,
		)
	}

	if len(sources) == 0 {
		return result, ErrIncomeNotConfigured
	}

	const maxInt64 = int64(1<<63 - 1)

	for _, source := range sources {

		if !source.NextIncomeDate.Valid ||
			source.AmountCents <= 0 {
			return result, errors.New(
				"некорректные данные источника дохода",
			)
		}

		date := incomeCalendarDate(
			source.NextIncomeDate.Time,
		)

		// Доход сегодня или просроченный требует подтверждения.
		if !date.After(today) {
			result.DueCount++
			continue
		}

		// Находим ближайшую будущую дату.
		if result.Date.IsZero() || date.Before(result.Date) {
			result.Date = date
			result.AmountCents = source.AmountCents

		} else if date.Equal(result.Date) {

			// Защита от переполнения int64.
			if source.AmountCents > maxInt64-result.AmountCents {
				return result, errors.New(
					"переполнение суммы доходов",
				)
			}

			result.AmountCents += source.AmountCents
		}
	}

	if result.Date.IsZero() {
		return result, ErrIncomeDue
	}

	return result, nil
}
