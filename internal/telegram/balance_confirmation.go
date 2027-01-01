package telegram

import (
	"context"
	"fintech-radar/internal/storage"
	"fmt"
	"time"
)

type balancePreviewData struct {
	Before, After int64
	Valid         bool
	Insufficient  bool
	Warning       string
}

func (p balancePreviewData) text() string {
	if !p.Valid {
		return p.Warning
	}
	return fmt.Sprintf(
		"\n\nТекущий баланс: %s\nПредварительный баланс после операции: %s",
		formatMoney(p.Before), formatMoney(p.After),
	)
}

func calculateBalancePreview(balance int64, kind string, amount int64) balancePreviewData {
	if amount <= 0 {
		return balancePreviewData{Warning: "\n\nНекорректная сумма операции."}
	}
	var after int64
	switch kind {
	case "expense":
		if amount > balance {
			return balancePreviewData{Before: balance, Insufficient: true, Warning: fmt.Sprintf(
				"\n\nТекущий баланс: %s\n⚠️ Недостаточно средств.", formatMoney(balance))}
		}
		after = balance - amount
	case "income":
		const maxBalance int64 = 1<<63 - 1
		if balance > maxBalance-amount {
			return balancePreviewData{Warning: "\n\nСумма превышает допустимый баланс."}
		}
		after = balance + amount
	default:
		return balancePreviewData{}
	}
	return balancePreviewData{Before: balance, After: after, Valid: true}
}

func loadBalancePreview(ctx context.Context, queries *storage.Queries,
	userID, accountID int64, kind string, amount int64) balancePreviewData {
	dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var balance int64
	var err error
	if accountID > 0 {
		balance, err = queries.GetAccountBalance(dbCtx,
			storage.GetAccountBalanceParams{ID: accountID, UserID: userID})
	} else {
		account, accountErr := queries.GetDefaultAccount(dbCtx, userID)
		balance, err = account.BalanceCents, accountErr
	}
	if err != nil {
		return balancePreviewData{Warning: "\n\nНе удалось получить предварительный баланс."}
	}
	return calculateBalancePreview(balance, kind, amount)
}

// Retains the old text-based helper for any existing callers.
func balancePreview(ctx context.Context, queries *storage.Queries,
	userID, accountID int64, kind string, amount int64) string {
	return loadBalancePreview(ctx, queries, userID, accountID, kind, amount).text()
}
