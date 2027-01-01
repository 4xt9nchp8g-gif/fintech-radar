package service

import (
	"context"
	"crypto/rand"
	"fintech-radar/internal/storage"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

func TestReceiveIncomeIntegration(t *testing.T) {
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

	// Защита основной базы.
	var databaseName string

	err = pool.QueryRow(
		ctx, "SELECT current_database()",
	).Scan(&databaseName)

	if err != nil {
		t.Fatal(err)
	}

	if databaseName != "fintech_radar_test" {
		t.Fatal("разрешена только тестовая база")
	}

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
	userID, err := RegisterUser(ctx, pool, time.Now().UnixNano())
	if err != nil {
		t.Fatal(err)
	}

	cacheKey := fmt.Sprintf("user:status:%d", userID)

	// Очищаем тестовые данные после завершения.
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(), 5*time.Second,
		)
		defer cancel()

		statements := []string{
			`DELETE FROM income_receipts
			 WHERE source_id IN (
			    SELECT id FROM income_sources WHERE user_id = $1
			 )`,

			`DELETE FROM transactions
			 WHERE account_id IN (
			    SELECT id FROM accounts WHERE user_id = $1
			 )`,

			`DELETE FROM users WHERE id = $1`,
		}

		for _, query := range statements {
			if _, err := pool.Exec(
				cleanupCtx, query, userID,
			); err != nil {
				t.Error(err)
				break
			}
		}

		if err := rdb.Del(cleanupCtx, cacheKey).Err(); err != nil {
			t.Error(err)
		}
	})

	queries := storage.New(pool)

	newUUID := func() pgtype.UUID {
		t.Helper()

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

	checkBalance := func(expected int64) {
		t.Helper()

		account, err := queries.GetDefaultAccount(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}

		if account.BalanceCents != expected {
			t.Fatalf(
				"баланс %d, ожидали %d",
				account.BalanceCents,
				expected,
			)
		}
	}

	dueDate := incomeCalendarDate(
		time.Now().UTC(),
	).AddDate(0, 0, 7)

	// 1. Создаём еженедельный доход на 20 000 ₽.
	sourceID, err := CreateIncomeSource(
		ctx,
		rdb,
		queries,
		IncomeSourceRequest{
			UserID:         userID,
			Title:          "Еженедельная зарплата",
			AmountCents:    2000000,
			NextIncomeDate: dueDate,
			Frequency:      "weekly",
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	checkBalance(0)

	t.Log("Создание источника без изменения баланса: OK")

	// Проверяем последующую инвалидацию кэша.
	if err := rdb.Set(
		ctx, cacheKey, "test", time.Minute,
	).Err(); err != nil {
		t.Fatal(err)
	}

	// 2. Два конкурентных подтверждения
	// с разными UUID, но одной плановой датой.
	type response struct {
		result TransactionResult
		err    error
	}

	start := make(chan struct{})
	results := make(chan response, 2)

	for i := 0; i < 2; i++ {

		operationID := newUUID()

		go func(id pgtype.UUID) {
			<-start

			result, err := ReceiveIncome(
				ctx,
				pool,
				rdb,
				userID,
				sourceID,
				dueDate,
				id,
			)

			results <- response{result, err}
		}(operationID)
	}

	close(start)

	first := <-results
	second := <-results

	if first.err != nil || second.err != nil {
		t.Fatalf(
			"ошибки подтверждения: %v, %v",
			first.err,
			second.err,
		)
	}

	if first.result.AlreadyApplied == second.result.AlreadyApplied {
		t.Fatal("ровно один запрос должен быть повторным")
	}

	if first.result.TransactionID != second.result.TransactionID {
		t.Fatal("созданы разные финансовые операции")
	}

	checkBalance(2000000)

	t.Log("Конкурентное подтверждение и идемпотентность: OK")

	// 3. Проверяем перенос даты.
	source, err := queries.GetIncomeSourceByID(
		ctx,
		storage.GetIncomeSourceByIDParams{
			ID:     sourceID,
			UserID: userID,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	expectedDate := dueDate.AddDate(0, 0, 7)

	if !source.NextIncomeDate.Valid ||
		!source.NextIncomeDate.Time.Equal(expectedDate) {
		t.Fatal("неверная следующая дата дохода")
	}

	t.Log("Перенос еженедельного дохода: OK")

	// 4. Проверяем Redis.
	exists, err := rdb.Exists(ctx, cacheKey).Result()

	if err != nil {
		t.Fatal(err)
	}

	if exists != 0 {
		t.Fatal("кэш не был инвалидирован")
	}

	t.Log("Инвалидация Redis: OK")

	// 5. Повторяем старое подтверждение.
	repeated, err := ReceiveIncome(
		ctx,
		pool,
		rdb,
		userID,
		sourceID,
		dueDate,
		newUUID(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if !repeated.AlreadyApplied {
		t.Fatal("старое поступление не распознано")
	}

	checkBalance(2000000)

	// 6. Проверяем историю финансовых операций.
	history, err := queries.ListUserTransactions(ctx, userID)

	if err != nil {
		t.Fatal(err)
	}

	if len(history) != 1 {
		t.Fatalf("ожидали одну операцию, получили %d", len(history))
	}

	t.Log("Повторное подтверждение старой даты: OK")
	t.Log("История операций: OK")
}
