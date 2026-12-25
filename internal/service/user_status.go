package service

import (
	"context"
	"encoding/json"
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

type cachedUserStatus struct {
	Today      string `json:"today"`
	SalaryDate string `json:"salary_date"`
	Limit      int64  `json:"limit"`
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

	todayStr := today.Format("2006-01-02")
	salaryStr := salaryDate.Format("2006-01-02")

	// Проверяем кэш
	value, err := rdb.Get(ctx, key).Result()

	if err == nil {
		var cached cachedUserStatus

		if json.Unmarshal([]byte(value), &cached) == nil &&
			cached.Today == todayStr &&
			cached.SalaryDate == salaryStr {
			return cached.Limit, nil
		}
	} else if !errors.Is(err, redis.Nil) {
		return 0, fmt.Errorf("прочитать статус из Redis: %w", err)
	}

	// Рассчитываем лимит
	limit, err := calculateUserLimit(
		ctx, queries, userID, today, salaryDate,
	)
	if err != nil {
		return 0, fmt.Errorf("рассчитать лимит: %w", err)
	}

	// Подготавливаем данные для кэша
	cached := cachedUserStatus{
		Today:      todayStr,
		SalaryDate: salaryStr,
		Limit:      limit,
	}

	data, err := json.Marshal(cached)
	if err != nil {
		return 0, fmt.Errorf("сериализация кэша: %w", err)
	}

	// Сохраняем кэш на час
	if err := rdb.Set(ctx, key, data, time.Hour).Err(); err != nil {
		return 0, fmt.Errorf("сохранить статус в Redis: %w", err)
	}

	return limit, nil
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
