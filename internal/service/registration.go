package service

import (
	"context"
	"fintech-radar/internal/storage"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// RegisterUser регистрирует пользователя
// и создаёт основной счёт в одной транзакции.
func RegisterUser(
	ctx context.Context,
	pool *pgxpool.Pool,
	telegramID int64,
) (int64, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("начать транзакцию: %w", err)
	}

	defer tx.Rollback(ctx)

	queries := storage.New(tx)

	// Создаём пользователя, если его ещё нет.
	if err := queries.CreateUserIfNotExists(ctx, telegramID); err != nil {
		return 0, fmt.Errorf("создать пользователя: %w", err)
	}

	// Получаем внутренний ID пользователя.
	userID, err := queries.GetUserIDByTelegramID(ctx, telegramID)
	if err != nil {
		return 0, fmt.Errorf("получить ID пользователя: %w", err)
	}

	// Создаём основной счёт, если он ещё не существует.
	if err := queries.CreateDefaultAccount(ctx, userID); err != nil {
		return 0, fmt.Errorf("создать основной счёт: %w", err)
	}

	// Фиксируем изменения в PostgreSQL.
	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("зафиксировать транзакцию: %w", err)
	}

	return userID, nil
}
