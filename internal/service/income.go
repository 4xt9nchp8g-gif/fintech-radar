package service

import (
	"context"
	"errors"
	"fintech-radar/internal/storage"
	"fintech-radar/internal/userclock"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"
)

// ErrIncomeNotConfigured означает, что пользователь
// ещё не указал настройки ожидаемого дохода.
var ErrIncomeNotConfigured = errors.New("доход не настроен")

// SetIncomeSettings сохраняет настройки ожидаемого дохода
// пользователя и инвалидирует кэш дневного лимита.
func SetIncomeSettings(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	userID int64,
	incomeDate time.Time,
	incomeCents int64,
) error {

	if userID <= 0 {
		return errors.New("некорректный ID пользователя")
	}

	if incomeCents <= 0 {
		return errors.New("сумма дохода должна быть положительной")
	}

	incomeDate = time.Date(
		incomeDate.Year(),
		incomeDate.Month(),
		incomeDate.Day(),
		0, 0, 0, 0, time.UTC,
	)

	loc, err := UserLocation(ctx, queries, userID)
	if err != nil {
		return err
	}
	if !incomeDate.After(userclock.Date(time.Now(), loc)) {
		return errors.New("дата дохода должна быть в будущем")
	}

	params := storage.SetIncomeSettingsParams{
		ID: userID,
		NextIncomeDate: pgtype.Date{
			Time:  incomeDate,
			Valid: true,
		},
		NextIncomeCents: pgtype.Int8{
			Int64: incomeCents,
			Valid: true,
		},
	}

	if err := queries.SetIncomeSettings(ctx, params); err != nil {
		return fmt.Errorf("сохранить настройки дохода: %w", err)
	}

	if err := InvalidateUserStatus(ctx, rdb, userID); err != nil {
		log.Printf("InvalidateUserStatus: %v", err)
	}

	return nil
}

// GetIncomeSettings получает дату и сумму
// ожидаемого дохода пользователя из PostgreSQL.
func GetIncomeSettings(
	ctx context.Context,
	queries *storage.Queries,
	userID int64,
) (time.Time, int64, error) {
	settings, err := queries.GetIncomeSettings(ctx, userID)
	if err != nil {
		return time.Time{}, 0,
			fmt.Errorf("получить настройки дохода: %w", err)
	}

	if !settings.NextIncomeDate.Valid ||
		!settings.NextIncomeCents.Valid {
		return time.Time{}, 0, ErrIncomeNotConfigured
	}

	return settings.NextIncomeDate.Time,
		settings.NextIncomeCents.Int64,
		nil
}
