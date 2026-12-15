package storage

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// WithdrawMoney списывает amountCents копеек со счёта пользователя.
// Проверка баланса и списание выполняются под одной блокировкой строки.
func WithdrawMoney(
	ctx context.Context,
	pool *pgxpool.Pool,
	userID, accountID, amountCents int64,
) error {
	if amountCents <= 0 {
		return fmt.Errorf("не корректная сумма")
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("создание транзакции: %w", err)
	}
	defer tx.Rollback(ctx)
	queries := New(pool)
	qtx := queries.WithTx(tx)
	// Читаем баланс и блокируем строку до завершения транзакции.
	// Второе списание с этого счёта подождёт и проверит уже свежий баланс.
	account, err := qtx.LockAccountForUpdate(ctx, LockAccountForUpdateParams{
		ID:     accountID,
		UserID: userID,
	})
	if err != nil {
		return fmt.Errorf("заблокировать счёт: %w", err)
	}
	if account.BalanceCents < amountCents {
		return fmt.Errorf("недостаточно средств")
	}
	_, err = qtx.DebitAccount(ctx, DebitAccountParams{
		ID:           accountID,
		UserID:       userID,
		BalanceCents: amountCents,
	})
	if err != nil {
		return fmt.Errorf("списать средства: %w", err)
	}
	return tx.Commit(ctx)
}
