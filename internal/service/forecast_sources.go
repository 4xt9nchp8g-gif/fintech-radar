package service

import (
	"context"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"fmt"
	"time"
)

// projectIncomeSources expands only future expected income, never actual balances.
// An overdue source is not assumed to be received or advanced without confirmation.
func projectIncomeSources(sources []storage.IncomeSource, today, end time.Time) ([]domain.ExpectedPayment, error) {
	var incomes []domain.ExpectedPayment
	for _, source := range sources {
		if !source.IsActive {
			continue
		}
		if !source.NextIncomeDate.Valid || source.AmountCents <= 0 {
			return nil, fmt.Errorf("некорректный источник дохода #%d", source.ID)
		}
		date := incomeCalendarDate(source.NextIncomeDate.Time)
		if !date.After(today) {
			continue
		}
		for date.Before(end) {
			incomes = append(incomes, domain.ExpectedPayment{Date: date, AmountCents: source.AmountCents})
			if source.Frequency == "once" {
				break
			}
			next, err := domain.NextRecurringIncomeDate(date, source.Frequency, int(source.AnchorDay.Int16))
			if err != nil || !next.After(date) {
				return nil, fmt.Errorf("некорректная периодичность источника #%d", source.ID)
			}
			date = next
		}
	}
	return incomes, nil
}

// projectForecastObligations reserves overdue stored obligations today and
// projects future monthly occurrences within the requested forecast window.
// A historical arrear is counted as the one unpaid amount stored in PostgreSQL.
func projectForecastObligations(items []storage.Obligation, today, end time.Time) ([]domain.Obligation, error) {
	var obligations []domain.Obligation
	for _, item := range items {
		if item.PaidAt.Valid {
			continue
		}
		if !item.DueDate.Valid || item.AmountCents <= 0 {
			return nil, fmt.Errorf("некорректное обязательство #%d", item.ID)
		}
		original := incomeCalendarDate(item.DueDate.Time)
		date := original
		if date.Before(today) {
			date = today
		}
		if !date.Before(end) {
			continue
		}
		obligations = append(obligations, domain.Obligation{DueDate: date, AmountCents: item.AmountCents})
		if !item.IsRecurring {
			continue
		}
		if !item.AnchorDay.Valid || item.AnchorDay.Int16 < 1 || item.AnchorDay.Int16 > 31 {
			return nil, fmt.Errorf("некорректный день обязательства #%d", item.ID)
		}
		anchor := int(item.AnchorDay.Int16)
		// Avoid iterating over all past months for a long-overdue obligation.
		base := original
		if original.Before(today) {
			previousMonth := time.Date(today.Year(), today.Month()-1, 1, 0, 0, 0, 0, time.UTC)
			if base.Before(previousMonth) {
				base = previousMonth
			}
		}
		for {
			next, err := domain.NextMonthlyDueDate(base, anchor)
			if err != nil || !next.After(base) {
				return nil, fmt.Errorf("некорректное повторение обязательства #%d", item.ID)
			}
			if !next.Before(end) {
				break
			}
			if !next.Before(today) {
				obligations = append(obligations, domain.Obligation{DueDate: next, AmountCents: item.AmountCents})
			}
			base = next
		}
	}
	return obligations, nil
}

// GetForecastFromSources returns an end-of-day forecast for 30 days using
// saved active sources instead of a hypothetical salary supplied by a caller.
func GetForecastFromSources(ctx context.Context, queries *storage.Queries, userID int64, today time.Time) (*domain.CashGapResult, error) {
	today = incomeCalendarDate(today)
	end := today.AddDate(0, 0, 30)
	balance, err := queries.GetUserTotalBalance(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("получить баланс: %w", err)
	}
	sources, err := queries.ListIncomeSources(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("получить доходы: %w", err)
	}
	incomes, err := projectIncomeSources(sources, today, end)
	if err != nil {
		return nil, err
	}
	items, err := queries.ListUnpaidObligations(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("получить обязательства: %w", err)
	}
	obligations, err := projectForecastObligations(items, today, end)
	if err != nil {
		return nil, err
	}
	// A conservative absolute-sum bound protects the existing int64 domain
	// accumulator from overflow, including the first shortfall calculation.
	const maxCents = int64(1<<63 - 1)
	if balance < 0 {
		return nil, fmt.Errorf("некорректный исходный баланс")
	}
	remaining := maxCents - balance
	for _, event := range incomes {
		if event.AmountCents > remaining {
			return nil, fmt.Errorf("слишком большая сумма прогноза")
		}
		remaining -= event.AmountCents
	}
	for _, event := range obligations {
		if event.AmountCents > remaining {
			return nil, fmt.Errorf("слишком большая сумма прогноза")
		}
		remaining -= event.AmountCents
	}
	return domain.PredictCashGapWithIncomes(today, balance, obligations, incomes), nil
}

func SumProjectedObligations(
	items []storage.Obligation,
	today, end time.Time,
) (int64, error) {
	today = incomeCalendarDate(today)
	end = incomeCalendarDate(end)

	if !end.After(today) {
		return 0, nil
	}

	obligations, err := projectForecastObligations(
		items, today, end,
	)
	if err != nil {
		return 0, err
	}

	const maxCents = int64(1<<63 - 1)
	var total int64

	for _, obligation := range obligations {
		if obligation.AmountCents > maxCents-total {
			return 0, fmt.Errorf("переполнение суммы обязательств")
		}

		total += obligation.AmountCents
	}

	return total, nil
}
