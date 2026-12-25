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
		FromDate: pgtype.Date{
			Time:  today,
			Valid: true,
		},
		ToDate: pgtype.Date{
			Time:  today.AddDate(0, 0, 30),
			Valid: true,
		},
	}
	rows, err := queries.ListUpcomingObligations(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("Получение списка обязательных платежей пользователя за указанный период: %w ", err)
	}
	obligations := make([]domain.Obligation, 0, len(rows))
	for _, row := range rows {
		obligation := domain.Obligation{
			DueDate:     row.DueDate.Time,
			AmountCents: row.AmountCents,
		}
		obligations = append(obligations, obligation)
	}
	result := domain.PredictCashGap(today, balance, obligations, salaryDate, salaryAmount)
	return result, nil
}
