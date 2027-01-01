package service

import (
	"context"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// GetForecast формирует прогноз баланса пользователя на 30 дней.
func GetForecast(
	ctx context.Context,
	queries *storage.Queries,
	userID int64,
	today, salaryDate time.Time,
	salaryAmount int64,
) (*domain.CashGapResult, error) {
	balance, err := queries.GetUserTotalBalance(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("получить баланс: %w", err)
	}

	params := storage.ListUpcomingObligationsParams{
		UserID: userID,
		ToDate: pgtype.Date{
			Time:  today.AddDate(0, 0, 30),
			Valid: true,
		},
	}
	rows, err := queries.ListUpcomingObligations(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("получить список обязательных платежей: %w", err)
	}

	obligations := make([]domain.Obligation, 0, len(rows))
	for _, row := range rows {
		dueDate := row.DueDate.Time

		// В прогнозе просроченный долг считаем подлежащим оплате сегодня.
		// Исходную дату в PostgreSQL не меняем.
		if dueDate.Before(today) {
			dueDate = today
		}

		obligations = append(obligations, domain.Obligation{
			DueDate:     dueDate,
			AmountCents: row.AmountCents,
		})
	}

	result := domain.PredictCashGap(today, balance, obligations, salaryDate, salaryAmount)
	return result, nil
}
