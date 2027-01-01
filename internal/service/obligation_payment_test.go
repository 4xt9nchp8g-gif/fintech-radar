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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

func TestPayObligationIntegration(t *testing.T) {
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

	// Защита основной базы данных.
	var databaseName string

	err = pool.QueryRow(ctx, "SELECT current_database()").
		Scan(&databaseName)

	if err != nil {
		t.Fatal(err)
	}

	if databaseName != "fintech_radar_test" {
		t.Fatal("Тест необходимо запускать на тестовой базе")
	}

	// Подключаем тестовую БД Redis.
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

	// Удаляем тестовые данные после завершения теста.
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(
			context.Background(),
			5*time.Second,
		)
		defer cancel()

		// Сначала obligations из-за внешнего ключа
		// paid_transaction_id с ON DELETE RESTRICT.
		if _, err := pool.Exec(cleanupCtx,
			"DELETE FROM obligations WHERE user_id = $1",
			userID,
		); err != nil {
			t.Error(err)
			return
		}

		if _, err := pool.Exec(cleanupCtx, `
			DELETE FROM transactions
			WHERE account_id IN (
				SELECT id FROM accounts
				WHERE user_id = $1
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

	// Устанавливаем начальный тестовый баланс 10 000 ₽.
	_, err = queries.CreditAccount(
		ctx,
		storage.CreditAccountParams{
			ID:           account.ID,
			UserID:       userID,
			BalanceCents: 1000000,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	// Генерация UUID для тестовых операций.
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

		current, err := queries.GetDefaultAccount(ctx, userID)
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

	// Вспомогательная функция создания обязательств.
	createObligation := func(
		title string,
		amount int64,
		date string,
		recurring bool,
		anchorDay int16,
	) int64 {
		t.Helper()

		dueDate, err := time.Parse(time.DateOnly, date)
		if err != nil {
			t.Fatal(err)
		}

		id, err := queries.CreateScheduledObligation(
			ctx,
			storage.CreateScheduledObligationParams{
				UserID:      userID,
				Title:       title,
				AmountCents: amount,
				DueDate: pgtype.Date{
					Time:  dueDate,
					Valid: true,
				},
				IsRecurring: recurring,
				AnchorDay: pgtype.Int2{
					Int16: anchorDay,
					Valid: recurring,
				},
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	// 1. Создаём разовый платёж на 1 000 ₽.
	oneTimeID := createObligation(
		"Разовый платёж",
		100000,
		"2027-01-15",
		false,
		0,
	)

	if err := rdb.Set(
		ctx, cacheKey, "test", time.Minute,
	).Err(); err != nil {
		t.Fatal(err)
	}

	result, err := PayObligation(
		ctx, pool, rdb, userID, oneTimeID, newUUID(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.AlreadyApplied || result.TransactionID <= 0 {
		t.Fatal("Некорректный результат первой оплаты")
	}

	checkBalance(900000)

	paid, err := queries.GetObligationByID(
		ctx,
		storage.GetObligationByIDParams{
			ID:     oneTimeID,
			UserID: userID,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if !paid.PaidAt.Valid ||
		!paid.PaidTransactionID.Valid ||
		paid.PaidTransactionID.Int64 != result.TransactionID {
		t.Fatal("Обязательство не отмечено оплаченным")
	}

	t.Log("Разовый платёж: OK")

	// Проверяем инвалидацию кеша.
	exists, err := rdb.Exists(ctx, cacheKey).Result()

	if err != nil {
		t.Fatal(err)
	}

	if exists != 0 {
		t.Fatal("Кэш не был инвалидирован")
	}

	t.Log("Инвалидация Redis: OK")

	// 2. Повторяем оплату с другим UUID.
	repeated, err := PayObligation(
		ctx, pool, rdb, userID, oneTimeID, newUUID(),
	)

	if err != nil {
		t.Fatal(err)
	}

	if !repeated.AlreadyApplied ||
		repeated.TransactionID != result.TransactionID {
		t.Fatal("Повторная оплата обработана неправильно")
	}

	checkBalance(900000)

	t.Log("Идемпотентность обязательства: OK")

	// 3. Создаём платёж, превышающий баланс.
	expensiveID := createObligation(
		"Дорогой платёж",
		2000000,
		"2027-01-20",
		false,
		0,
	)

	failedUUID := newUUID()

	_, err = PayObligation(
		ctx, pool, rdb, userID, expensiveID, failedUUID,
	)

	if !errors.Is(err, ErrTransactionInsufficientFunds) {
		t.Fatalf("Ожидали недостаточный баланс: %v", err)
	}

	checkBalance(900000)

	unpaid, err := queries.GetObligationByID(
		ctx,
		storage.GetObligationByIDParams{
			ID:     expensiveID,
			UserID: userID,
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if unpaid.PaidAt.Valid || unpaid.PaidTransactionID.Valid {
		t.Fatal("Неуспешный платёж был отмечен оплаченным")
	}

	// Проверяем, что запись расхода тоже откатилась.
	_, err = queries.GetTransactionByOperationID(
		ctx,
		storage.GetTransactionByOperationIDParams{
			UserID:      userID,
			OperationID: failedUUID,
		},
	)

	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("Ожидали отсутствие операции: %v", err)
	}

	t.Log("Недостаточно средств и Rollback: OK")

	// 4. Проверяем защиту чужого обязательства.
	_, err = PayObligation(
		ctx, pool, rdb, userID+1, expensiveID, newUUID(),
	)

	if !errors.Is(err, ErrObligationNotFound) {
		t.Fatalf("Ожидали отказ в доступе: %v", err)
	}

	t.Log("Проверка владельца: OK")

	// 5. Создаём ежемесячный платёж на 800 ₽.
	monthlyID := createObligation(
		"Интернет",
		80000,
		"2027-01-31",
		true,
		31,
	)

	// 6. Запускаем две конкурентные попытки оплаты.
	type paymentOutcome struct {
		result TransactionResult
		err    error
	}

	results := make(chan paymentOutcome, 2)
	start := make(chan struct{})

	for i := 0; i < 2; i++ {

		operationID := newUUID()

		go func(id pgtype.UUID) {
			<-start

			result, err := PayObligation(
				ctx,
				pool,
				rdb,
				userID,
				monthlyID,
				id,
			)

			results <- paymentOutcome{
				result: result,
				err:    err,
			}
		}(operationID)
	}

	// Одновременно разрешаем обеим горутинам начать работу.
	close(start)

	first := <-results
	second := <-results

	if first.err != nil || second.err != nil {
		t.Fatalf(
			"Ошибка конкурентной оплаты: %v, %v",
			first.err,
			second.err,
		)
	}

	if first.result.AlreadyApplied ==
		second.result.AlreadyApplied {
		t.Fatal("Ожидали одну новую и одну повторную оплату")
	}

	if first.result.TransactionID !=
		second.result.TransactionID {
		t.Fatal("Созданы разные финансовые операции")
	}

	checkBalance(820000)

	t.Log("Конкурентная оплата: OK")

	// 7. Проверяем создание следующего платежа.
	obligations, err := queries.ListUnpaidObligations(
		ctx, userID,
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(obligations) != 2 {
		t.Fatalf(
			"Ожидали два неоплаченных обязательства, получили: %d",
			len(obligations),
		)
	}

	found := false

	for _, obligation := range obligations {
		if obligation.Title == "Интернет" {

			if obligation.DueDate.Time.Format(time.DateOnly) !=
				"2027-02-28" {
				t.Fatal("Некорректная дата следующего платежа")
			}

			if !obligation.IsRecurring ||
				!obligation.AnchorDay.Valid ||
				obligation.AnchorDay.Int16 != 31 ||
				obligation.AmountCents != 80000 {
				t.Fatal("Не сохранены параметры повторения")
			}

			found = true
		}
	}

	if !found {
		t.Fatal("Следующее обязательство не создано")
	}

	// Проверяем, что прогноз исключает оплаченные обязательства.
	sum, err := queries.GetUpcomingBillsSum(
		ctx,
		storage.GetUpcomingBillsSumParams{
			UserID: userID,
			ToDate: pgtype.Date{
				Time:  time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC),
				Valid: true,
			},
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	if sum != 2000000 {
		t.Fatalf("Некорректная сумма обязательств: %d", sum)
	}

	// Проверяем, что в истории ровно две оплаты.
	history, err := queries.ListUserTransactions(ctx, userID)

	if err != nil {
		t.Fatal(err)
	}

	if len(history) != 2 {
		t.Fatalf(
			"Ожидали две операции, получили: %d",
			len(history),
		)
	}

	t.Log("Ежемесячное повторение: OK")
	t.Log("Финансовый прогноз: OK")
	t.Log("История операций: OK")
}
