package service

import (
	"context"
	"encoding/json"
	"errors"
	"fintech-radar/internal/domain"
	"fintech-radar/internal/storage"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// calculateUserLimit учитывает неоплаченные обязательства,
// включая просроченные платежи и будущие ежемесячные повторения.
func calculateUserLimit(
	ctx context.Context,
	queries *storage.Queries,
	userID int64,
	today, salaryDate time.Time,
) (int64, error) {
	today = incomeCalendarDate(today)
	salaryDate = incomeCalendarDate(salaryDate)

	if !salaryDate.After(today) {
		return 0, nil
	}

	balance, err := queries.GetUserTotalBalance(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("получить баланс: %w", err)
	}

	items, err := queries.ListUnpaidObligations(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("получить обязательства: %w", err)
	}

	totalObligations, err := SumProjectedObligations(
		items, today, salaryDate,
	)
	if err != nil {
		return 0, fmt.Errorf("рассчитать обязательства: %w", err)
	}

	daysUntilIncome := int64(
		salaryDate.Sub(today) / (24 * time.Hour),
	)

	return domain.CalculateDailySafeToSpend(
		balance,
		totalObligations,
		daysUntilIncome,
	), nil
}

// Версия кэша защищает от использования старых расчётов лимита.
const userStatusCacheVersion = 2

type cachedUserStatus struct {
	Version    int    `json:"version"`
	Today      string `json:"today"`
	SalaryDate string `json:"salary_date"`
	Limit      int64  `json:"limit"`
}

// GetUserStatus возвращает дневной лимит пользователя в копейках.
// Сначала читает лимит из Redis, при промахе рассчитывает
// и кэширует результат на час.
func GetUserStatus(
	ctx context.Context,
	rdb *redis.Client,
	queries *storage.Queries,
	userID int64,
	today, salaryDate time.Time,
) (int64, error) {
	today = incomeCalendarDate(today)
	salaryDate = incomeCalendarDate(salaryDate)

	key := fmt.Sprintf("user:status:%d", userID)

	todayStr := today.Format(time.DateOnly)
	salaryStr := salaryDate.Format(time.DateOnly)

	// Проверяем кэш.
	value, err := rdb.Get(ctx, key).Result()

	if err == nil {
		var cached cachedUserStatus

		if json.Unmarshal([]byte(value), &cached) == nil &&
			cached.Version == userStatusCacheVersion &&
			cached.Today == todayStr &&
			cached.SalaryDate == salaryStr {

			return cached.Limit, nil
		}
	} else if !errors.Is(err, redis.Nil) {
		return 0, fmt.Errorf("прочитать статус из Redis: %w", err)
	}

	// Рассчитываем лимит.
	limit, err := calculateUserLimit(
		ctx, queries, userID, today, salaryDate,
	)
	if err != nil {
		return 0, fmt.Errorf("рассчитать лимит: %w", err)
	}

	// Подготавливаем данные для кэша.
	cached := cachedUserStatus{
		Version:    userStatusCacheVersion,
		Today:      todayStr,
		SalaryDate: salaryStr,
		Limit:      limit,
	}

	data, err := json.Marshal(cached)
	if err != nil {
		return 0, fmt.Errorf("сериализация кэша: %w", err)
	}

	// Сохраняем кэш на час.
	if err := rdb.Set(ctx, key, data, time.Hour).Err(); err != nil {
		return 0, fmt.Errorf("сохранить статус в Redis: %w", err)
	}

	return limit, nil
}

// InvalidateUserStatus удаляет кэш после изменения финансовых данных.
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
