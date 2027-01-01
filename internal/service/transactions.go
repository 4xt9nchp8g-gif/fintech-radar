package service

import (
	"context"
	"errors"
	"fintech-radar/internal/storage"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

var (
	ErrTransactionInsufficientFunds = errors.New("недостаточно средств")
	ErrTransactionAccountNotFound   = errors.New("счёт не найден")
	ErrTransactionConflict          = errors.New("конфликт идентификатора операции")
)

type TransactionRequest struct {
	OperationID pgtype.UUID
	UserID      int64
	AccountID   int64
	Type        string
	AmountCents int64
	Category    string
	Description string
}

type TransactionResult struct {
	TransactionID  int64
	AlreadyApplied bool

	AccountID   int64
	Type        string
	AmountCents int64

	BalanceBefore    int64
	BalanceAfter     int64
	HasBalanceChange bool

	Title             string
	ScheduledDate     time.Time
	NextScheduledDate time.Time
}

// ApplyTransaction выполняет самостоятельную финансовую операцию.
// Управляет транзакцией PostgreSQL и инвалидацией Redis.
func ApplyTransaction(
	ctx context.Context,
	pool *pgxpool.Pool,
	rdb *redis.Client,
	req TransactionRequest,
) (TransactionResult, error) {

	// Открываем транзакцию PostgreSQL.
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

	// Выполняем общую финансовую логику.
	result, err := applyTransactionWithQueries(
		ctx,
		queries,
		req,
	)
	if err != nil {
		return TransactionResult{}, err
	}

	// Сохраняем изменения.
	if err := tx.Commit(ctx); err != nil {
		return TransactionResult{}, fmt.Errorf(
			"зафиксировать транзакцию: %w", err,
		)
	}

	// Удаляем устаревший кэш после COMMIT.
	invalidateTransactionCache(ctx, rdb, req.UserID)

	return result, nil
}

// applyTransactionWithQueries выполняет финансовую операцию
// внутри уже открытой транзакции.
//
// Ответственность за COMMIT, ROLLBACK и инвалидацию Redis
// находится у вызывающей функции.
func applyTransactionWithQueries(
	ctx context.Context,
	queries *storage.Queries,
	req TransactionRequest,
) (TransactionResult, error) {

	// 1. Валидация входных данных.
	if req.UserID <= 0 || req.AccountID <= 0 {
		return TransactionResult{}, errors.New("некорректный ID")
	}

	if !req.OperationID.Valid {
		return TransactionResult{}, errors.New("некорректный UUID")
	}

	if req.AmountCents <= 0 {
		return TransactionResult{}, errors.New(
			"сумма должна быть положительной",
		)
	}

	if req.Type != "income" && req.Type != "expense" {
		return TransactionResult{}, errors.New(
			"некорректный тип операции",
		)
	}

	req.Category = strings.TrimSpace(req.Category)
	req.Description = strings.TrimSpace(req.Description)

	if req.Category == "" {
		return TransactionResult{}, errors.New(
			"категория не указана",
		)
	}

	description := pgtype.Text{
		String: req.Description,
		Valid:  req.Description != "",
	}

	// 2. Проверяем принадлежность счёта пользователю.
	_, err := queries.GetAccountBalance(
		ctx,
		storage.GetAccountBalanceParams{
			ID:     req.AccountID,
			UserID: req.UserID,
		},
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return TransactionResult{}, ErrTransactionAccountNotFound
	}

	if err != nil {
		return TransactionResult{}, fmt.Errorf(
			"проверить счёт: %w", err,
		)
	}

	// 3. Пытаемся создать финансовую операцию.
	transactionID, err := queries.CreateTransaction(
		ctx,
		storage.CreateTransactionParams{
			OperationID: req.OperationID,
			AccountID:   req.AccountID,
			Type:        req.Type,
			AmountCents: req.AmountCents,
			Category:    req.Category,
			Description: description,
		},
	)

	// 4. Если UUID уже существует, проверяем старую операцию.
	if errors.Is(err, pgx.ErrNoRows) {
		existing, err := queries.GetTransactionByOperationID(
			ctx,
			storage.GetTransactionByOperationIDParams{
				OperationID: req.OperationID,
				UserID:      req.UserID,
			},
		)

		if errors.Is(err, pgx.ErrNoRows) {
			return TransactionResult{}, ErrTransactionConflict
		}

		if err != nil {
			return TransactionResult{}, fmt.Errorf(
				"получить существующую операцию: %w", err,
			)
		}

		if existing.AccountID != req.AccountID ||
			existing.Type != req.Type ||
			existing.AmountCents != req.AmountCents ||
			existing.Category != req.Category ||
			existing.Description != description {

			return TransactionResult{}, ErrTransactionConflict
		}

		return TransactionResult{
			TransactionID:  existing.ID,
			AlreadyApplied: true,
		}, nil
	}

	if err != nil {
		return TransactionResult{}, fmt.Errorf(
			"создать финансовую операцию: %w", err,
		)
	}

	// 5. Изменяем баланс.
	var balanceAfter int64

	switch req.Type {

	case "income":
		balanceAfter, err = queries.CreditAccount(
			ctx,
			storage.CreditAccountParams{
				ID:           req.AccountID,
				UserID:       req.UserID,
				BalanceCents: req.AmountCents,
			},
		)

	case "expense":
		balanceAfter, err = queries.DebitAccount(
			ctx,
			storage.DebitAccountParams{
				ID:           req.AccountID,
				UserID:       req.UserID,
				BalanceCents: req.AmountCents,
			},
		)

		if errors.Is(err, pgx.ErrNoRows) {
			return TransactionResult{}, ErrTransactionInsufficientFunds
		}
	}

	if err != nil {
		return TransactionResult{}, fmt.Errorf(
			"изменить баланс: %w", err,
		)
	}

	// Восстанавливаем баланс непосредственно перед UPDATE.
	balanceBefore := balanceAfter

	if req.Type == "income" {
		balanceBefore -= req.AmountCents
	} else {
		balanceBefore += req.AmountCents
	}

	return TransactionResult{
		TransactionID:  transactionID,
		AlreadyApplied: false,

		AccountID:   req.AccountID,
		Type:        req.Type,
		AmountCents: req.AmountCents,

		BalanceBefore:    balanceBefore,
		BalanceAfter:     balanceAfter,
		HasBalanceChange: true,

		Title: req.Category,
	}, nil
}

// Инвалидируем кэш после успешного изменения баланса.
func invalidateTransactionCache(
	ctx context.Context,
	rdb *redis.Client,
	userID int64,
) {
	if err := InvalidateUserStatus(ctx, rdb, userID); err != nil {
		log.Printf("InvalidateUserStatus: %v", err)
	}
}
