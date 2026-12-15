package storage

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TransferMoney переводит amountCents копеек между двумя счетами одного пользователя.
// Списание и зачисление фиксируются вместе в одной транзакции.
func TransferMoney(
	ctx context.Context,
	pool *pgxpool.Pool,
	userID, fromAccountID, toAccountID, amountCents int64,
) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("начать транзакцию: %w", err)
	}
	defer tx.Rollback(ctx)
	queries := New(pool)
	// Оба запроса пойдут через один tx. Если зачисление вернёт ошибку,
	// отложенный Rollback отменит и списание.
	qtx := queries.WithTx(tx)
	_, err = qtx.DebitAccount(ctx, DebitAccountParams{
		ID:           fromAccountID,
		UserID:       userID,
		BalanceCents: amountCents,
	})
	if err != nil {
		return fmt.Errorf("Списать средства: %w", err)
	}
	_, err = qtx.CreditAccount(ctx, CreditAccountParams{
		ID:           toAccountID,
		UserID:       userID,
		BalanceCents: amountCents,
	})
	if err != nil {
		return fmt.Errorf("Зачислить средства: %w", err)
	}

	return tx.Commit(ctx)
}
