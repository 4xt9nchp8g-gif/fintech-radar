package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
)

// ExpenseRisk is an advisory, read-only snapshot in kopecks, not a debit.
type ExpenseRisk struct {
	Known        bool
	Exceeded     bool
	DailyLimit   int64
	DeficitAfter int64
	TotalBalance int64
	Amount       int64
}

func calculateExpenseRisk(balance, bills, days, amount int64) (ExpenseRisk, error) {
	if balance < 0 || bills < 0 || days <= 0 || amount <= 0 || amount > balance {
		return ExpenseRisk{}, fmt.Errorf("invalid expense forecast inputs")
	}
	limit := domain.CalculateDailySafeToSpend(balance, bills, days)
	// Compare before subtracting: no overflow or negative deficit.
	remaining := balance - amount
	var deficit int64
	if bills > remaining {
		deficit = bills - remaining
	}
	return ExpenseRisk{Known: true, Exceeded: amount > limit, DailyLimit: limit,
		DeficitAfter: deficit, TotalBalance: balance, Amount: amount}, nil
}

// PreviewExpenseRisk uses the same calendar and reserve calculation as the
// budget status. Read fresh data rather than relying on a cached daily limit.
func PreviewExpenseRisk(ctx context.Context, queries *storage.Queries, userID int64, today time.Time, amount int64) (ExpenseRisk, error) {
	today = incomeCalendarDate(today)
	income, err := GetNextIncome(ctx, queries, userID, today)
	if errors.Is(err, ErrIncomeNotConfigured) || errors.Is(err, ErrIncomeDue) {
		return ExpenseRisk{}, nil // No future income date: forecast unavailable, not zero.
	}
	if err != nil {
		return ExpenseRisk{}, err
	}
	if !income.Date.After(today) {
		return ExpenseRisk{}, nil
	}
	balance, err := queries.GetUserTotalBalance(ctx, userID)
	if err != nil {
		return ExpenseRisk{}, err
	}
	items, err := queries.ListUnpaidObligations(ctx, userID)
	if err != nil {
		return ExpenseRisk{}, err
	}
	bills, err := SumProjectedObligations(items, today, income.Date)
	if err != nil {
		return ExpenseRisk{}, err
	}
	days := int64(income.Date.Sub(today) / (24 * time.Hour))
	return calculateExpenseRisk(balance, bills, days, amount)
}
