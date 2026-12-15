package service

import (
	"context"
	"fintech-radar/internal/storage"
	"fmt"
	"log"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// удаляем ключ редис, когда списываем сумму с баланса
func Withdraw(
	ctx context.Context,
	pool *pgxpool.Pool,
	rdb *redis.Client,
	userID, accountID, amountCents int64,
) error {
	err := storage.WithdrawMoney(ctx, pool, userID, accountID, amountCents)
	if err != nil {
		return fmt.Errorf("Списывание и проверка баланса: %w", err)
	}
	err = InvalidateUserStatus(ctx, rdb, userID)
	if err != nil {
		log.Printf(
			"средства списаны, ошибка удаления кэша пользователя %d: %v",
			userID, err,
		)
	}
	return nil
}

// удаляем ключ редис, когда начисляем деньги на счет
func Deposit(
	ctx context.Context,
	queries *storage.Queries,
	rdb *redis.Client,
	userID, accountID, amountCents int64,
) error {
	_, err := queries.CreditAccount(ctx, storage.CreditAccountParams{
		ID:           accountID,
		UserID:       userID,
		BalanceCents: amountCents,
	})
	if err != nil {
		return fmt.Errorf("Начисление средств: %w", err)
	}
	err = InvalidateUserStatus(ctx, rdb, userID)
	if err != nil {
		log.Printf(
			"средства зачсилены, ошибка удаления кэша пользователя %d: %v",
			userID, err,
		)
	}
	return nil

}
