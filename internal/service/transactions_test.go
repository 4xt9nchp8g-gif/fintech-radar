package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fintech-radar/internal/storage"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

func TestApplyTransactionIntegration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL не задан")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)
	defer cancel()

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	// Защита от случайного запуска на основной базе.
	var databaseName string

	err = pool.QueryRow(
		ctx,
		"SELECT current_database()",
	).Scan(&databaseName)

	if err != nil {
		t.Fatal(err)
	}

	if databaseName != "fintech_radar_test" {
		t.Fatal("Тест необходимо запускать на тестовой базе")
	}

	// Используем отдельную логическую БД Redis.
	rdb := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:6379",
		DB:   15,
	})

	t.Cleanup(func() {
		rdb.Close()
	})

	if err := rdb.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}

	// Создаём тестового пользователя.
	telegramID := time.Now().UnixNano()

	userID, err := RegisterUser(ctx, pool, telegramID)
	if err != nil {
		t.Fatal(err)
	}

	cacheKey := fmt.Sprintf("user:status:%d", userID)

	// Удаляем тестовые данные после завершения теста.
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer cancel()

		if _, err := pool.Exec(cleanupCtx, `
			DELETE FROM transactions
			WHERE account_id IN (
				SELECT id FROM accounts WHERE user_id = $1
			)
		`, userID); err != nil {
			t.Error(err)
			return
		}

		if _, err := pool.Exec(cleanupCtx,
			"DELETE FROM users WHERE id = $1",
			userID,
		); err != nil {
			t.Error(err)
		}

		if err := rdb.Del(cleanupCtx, cacheKey).Err(); err != nil {
			t.Error(err)
		}
	})

	queries := storage.New(pool)

	account, err := queries.GetDefaultAccount(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}

	// Генерация случайного UUID v4.
	newUUID := func() pgtype.UUID {
		var id [16]byte

		if _, err := rand.Read(id[:]); err != nil {
			t.Fatal(err)
		}

		id[6] = (id[6] & 0x0f) | 0x40
		id[8] = (id[8] & 0x3f) | 0x80

		return pgtype.UUID{
			Bytes: id,
			Valid: true,
		}
	}

	// Вспомогательная проверка баланса.
	checkBalance := func(expected int64) {
		t.Helper()

		current, err := queries.GetDefaultAccount(
			ctx, userID,
		)
		if err != nil {
			t.Fatal(err)
		}

		if current.BalanceCents != expected {
			t.Fatalf(
				"Баланс: %d, ожидали: %d",
				current.BalanceCents,
				expected,
			)
		}
	}

	// 1. Пополнение на 10 000 рублей.
	income := TransactionRequest{
		OperationID: newUUID(),
		UserID:      userID,
		AccountID:   account.ID,
		Type:        "income",
		AmountCents: 1000000,
		Category:    "transfer",
	}

	// Создаём тестовый ключ для проверки инвалидации.
	if err := rdb.Set(
		ctx, cacheKey, "test", time.Minute,
	).Err(); err != nil {
		t.Fatal(err)
	}

	result, err := ApplyTransaction(ctx, pool, rdb, income)
	if err != nil {
		t.Fatal(err)
	}

	if result.AlreadyApplied {
		t.Fatal("Новая операция ошибочно распознана как повторная")
	}

	checkBalance(1000000)

	exists, err := rdb.Exists(ctx, cacheKey).Result()
	if err != nil {
		t.Fatal(err)
	}

	if exists != 0 {
		t.Fatal("Кэш не был инвалидирован")
	}

	t.Log("Пополнение и инвалидация Redis: OK")

	// 2. Повторяем то же пополнение.
	repeated, err := ApplyTransaction(ctx, pool, rdb, income)
	if err != nil {
		t.Fatal(err)
	}

	if !repeated.AlreadyApplied ||
		repeated.TransactionID != result.TransactionID {
		t.Fatal("Повторная операция обработана неправильно")
	}

	checkBalance(1000000)

	t.Log("Идемпотентность пополнения: OK")

	// 3. Списание 3 000 рублей.
	expense := TransactionRequest{
		OperationID: newUUID(),
		UserID:      userID,
		AccountID:   account.ID,
		Type:        "expense",
		AmountCents: 300000,
		Category:    "food",
	}

	_, err = ApplyTransaction(ctx, pool, rdb, expense)
	if err != nil {
		t.Fatal(err)
	}

	checkBalance(700000)

	t.Log("Списание: OK")

	// 4. Попытка списать больше доступного баланса.
	invalidExpense := expense
	invalidExpense.OperationID = newUUID()
	invalidExpense.AmountCents = 800000

	_, err = ApplyTransaction(
		ctx, pool, rdb, invalidExpense,
	)

	if !errors.Is(err, ErrTransactionInsufficientFunds) {
		t.Fatalf("Ожидали ошибку недостаточного баланса: %v", err)
	}

	checkBalance(700000)

	t.Log("Недостаточный баланс и Rollback: OK")

	// 5. Повторяем ранее успешное списание.
	repeated, err = ApplyTransaction(ctx, pool, rdb, expense)
	if err != nil {
		t.Fatal(err)
	}

	if !repeated.AlreadyApplied {
		t.Fatal("Повторное списание не распознано")
	}

	checkBalance(700000)

	t.Log("Идемпотентность списания: OK")

	// 6. Проверяем историю операций.
	history, err := queries.ListUserTransactions(
		ctx, userID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(history) != 2 {
		t.Fatalf(
			"Ожидали две операции, получили: %d",
			len(history),
		)
	}

	t.Log("История финансовых операций: OK")
}
