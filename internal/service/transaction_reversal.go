package service

import (
	"context"
	"errors"
	"fintech-radar/internal/storage"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

var (
	ErrTransactionNotFound           = errors.New("операция не найдена")
	ErrTransactionReversalNotAllowed = errors.New("отмена этой операции невозможна")
	ErrTransactionLinked             = errors.New("операция связана с обязательством или источником дохода")
)

// ReverseTransaction атомарно отменяет обычную финансовую операцию,
// сохраняя исходную запись в истории.
func ReverseTransaction(
	ctx context.Context,
	pool *pgxpool.Pool,
	rdb *redis.Client,
	userID int64,
	transactionID int64,
	operationID pgtype.UUID,
) (TransactionResult, error) {

	// 1. Проверяем входные данные.
	if userID <= 0 || transactionID <= 0 {
		return TransactionResult{}, errors.New("некорректный ID")
	}

	if !operationID.Valid {
		return TransactionResult{}, errors.New("некорректный UUID")
	}

	// 2. Открываем транзакцию PostgreSQL.
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel: pgx.ReadCommitted,
	})
	if err != nil {
		return TransactionResult{}, fmt.Errorf(
			"начать транзакцию: %w", err,
		)
	}

	defer tx.Rollback(ctx)

	queries := storage.New(tx)

	// 3. Блокируем исходную операцию.
	original, err := queries.LockTransactionForReversal(
		ctx,
		storage.LockTransactionForReversalParams{
			TransactionID: transactionID,
			UserID:        userID,
		},
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return TransactionResult{}, ErrTransactionNotFound
	}

	if err != nil {
		return TransactionResult{}, fmt.Errorf(
			"получить исходную операцию: %w", err,
		)
	}

	// 4. Запрещаем отменять компенсирующую операцию.
	if original.ReversesTransactionID.Valid {
		return TransactionResult{}, ErrTransactionReversalNotAllowed
	}

	// 5. Проверяем, отменялась ли операция ранее.
	reversalID, err := queries.GetTransactionReversal(
		ctx,
		transactionID,
	)

	if err == nil {
		if err := tx.Commit(ctx); err != nil {
			return TransactionResult{}, fmt.Errorf(
				"зафиксировать транзакцию: %w", err,
			)
		}

		invalidateTransactionCache(ctx, rdb, userID)

		return TransactionResult{
			TransactionID:  reversalID,
			AlreadyApplied: true,
		}, nil
	}

	if !errors.Is(err, pgx.ErrNoRows) {
		return TransactionResult{}, fmt.Errorf(
			"проверить предыдущую отмену: %w", err,
		)
	}

	// 6. Связанные операции пока отменяем отдельно.
	linked, err := queries.IsLinkedFinancialTransaction(
		ctx,
		transactionID,
	)
	if err != nil {
		return TransactionResult{}, fmt.Errorf(
			"проверить связь операции: %w", err,
		)
	}

	if linked {
		if err := restoreLinkedTransaction(
			ctx, queries, userID, original,
		); err != nil {
			return TransactionResult{}, err
		}
	}

	// 7. Определяем противоположный тип операции.
	var reversalType string

	switch original.Type {
	case "income":
		reversalType = "expense"
	case "expense":
		reversalType = "income"
	default:
		return TransactionResult{}, ErrTransactionReversalNotAllowed
	}

	// 8. Формируем компенсирующую операцию.
	req := TransactionRequest{
		OperationID: operationID,
		UserID:      userID,
		AccountID:   original.AccountID,
		Type:        reversalType,
		AmountCents: original.AmountCents,
		Category:    "Отмена операции",
		Description: fmt.Sprintf(
			"Отмена операции #%d: %s",
			original.ID,
			original.Category,
		),
	}

	// 9. Записываем операцию и корректируем баланс.
	result, err := applyTransactionWithQueries(
		ctx,
		queries,
		req,
	)
	if err != nil {
		return TransactionResult{}, err
	}

	if result.AlreadyApplied {
		return TransactionResult{}, ErrTransactionConflict
	}

	// 10. Связываем новую операцию с исходной.
	_, err = queries.LinkTransactionReversal(
		ctx,
		storage.LinkTransactionReversalParams{
			ReversalID: result.TransactionID,
			OriginalID: original.ID,
		},
	)
	if err != nil {
		return TransactionResult{}, fmt.Errorf(
			"связать операции: %w", err,
		)
	}

	// 11. Фиксируем изменения.
	if err := tx.Commit(ctx); err != nil {
		return TransactionResult{}, fmt.Errorf(
			"зафиксировать отмену: %w", err,
		)
	}

	// 12. Инвалидируем Redis после COMMIT.
	invalidateTransactionCache(ctx, rdb, userID)

	return result, nil
}
