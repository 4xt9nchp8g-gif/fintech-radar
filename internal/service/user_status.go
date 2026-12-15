package service

import (
	"context"
	"errors"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/redis/go-redis/v9"
)

// calculateUserLimit читает общий баланс и обязательные платежи пользователя
// из PostgreSQL и возвращает дневной лимит в копейках.
// Платежи учитываются с today включительно до дня зарплаты.
func calculateUserLimit(
	ctx context.Context,
	queries *storage.Queries,
	userID int64,
	today, salaryDate time.Time,
) (int64, error) {
	total_balance, err := queries.GetUserTotalBalance(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("Получение итогового баланса: %w", err)
	}
	params := storage.GetUpcomingBillsSumParams{
		UserID:    userID,
		DueDate:   pgtype.Date{Time: today, Valid: true},
		DueDate_2: pgtype.Date{Time: salaryDate, Valid: true},
	}
	total_obligation, err := queries.GetUpcomingBillsSum(ctx, params)
	if err != nil {
		return 0, fmt.Errorf("Получение итоговых трат до зп: %w", err)
	}
	// Обе даты передаём на полночь UTC, чтобы деление на 24 часа дало число дней.
	daysUntilIncome := int64(salaryDate.Sub(today) / (24 * time.Hour))
	result_sum := domain.CalculateDailySafeToSpend(total_balance, total_obligation, daysUntilIncome)
	return result_sum, nil
}

// GetUserStatus возвращает дневной лимит пользователя в копейках.
// Сначала читает лимит из Redis. При промахе рассчитывает его и кэширует на час.
func GetUserStatus(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	userID int64,
	today, salaryDate time.Time,
) (int64, error) {
	key := fmt.Sprintf("user:status:%d", userID)
	limit, err := rdb.Get(ctx, key).Int64()
	// Нулевой лимит тоже может быть в кэше. Попадание определяем по err.
	if err == nil {
		return limit, nil
	}
	if errors.Is(err, redis.Nil) {
		res, err := calculateUserLimit(ctx, queries, userID, today, salaryDate)
		if err != nil {
			return 0, fmt.Errorf("РАссчитать лимит: %w", err)
		}
		if err := rdb.Set(ctx, key, res, time.Hour).Err(); err != nil {
			return 0, fmt.Errorf("сохранить статус в Redis: %w", err)
		}
		return res, nil
	} else {
		return 0, fmt.Errorf("прочитать статус из Redis: %w", err)
	}
}

// удаляем ключ после изменения баланса
func InvalidateUserStatus(
	ctx context.Context,
	rdb *redis.Client,
	userID int64,
) error {
	key := fmt.Sprintf("user:status:%d", userID)
	err := rdb.Del(ctx, key).Err()
	if err != nil {
		return fmt.Errorf("удалить статус из Redis: %w", err)
	}
	return nil
}
