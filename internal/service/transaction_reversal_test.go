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

func TestReverseTransactionIntegration(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL не задан")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(),
		45*time.Second,
	)
	defer cancel()

	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	var databaseName string
	err = pool.QueryRow(ctx, "SELECT current_database()").
		Scan(&databaseName)

	if err != nil {
		t.Fatal(err)
	}

	if databaseName != "fintech_radar_test" {
		t.Fatal("Тест необходимо запускать на тестовой базе")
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

	register := func(telegramID int64) int64 {
		t.Helper()

		userID, err := RegisterUser(ctx, pool, telegramID)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			cleanupCtx, cancel := context.WithTimeout(
				context.Background(), 5*time.Second,
			)
			defer cancel()

			commands := []string{
				`DELETE FROM income_receipts
         WHERE source_id IN (
             SELECT id FROM income_sources WHERE user_id = $1
         )`,
				`DELETE FROM obligations WHERE user_id = $1`,
				`DELETE FROM transactions
				 WHERE reverses_transaction_id IS NOT NULL
				 AND account_id IN (
				     SELECT id FROM accounts WHERE user_id = $1
				 )`,
				`DELETE FROM transactions
				 WHERE account_id IN (
				     SELECT id FROM accounts WHERE user_id = $1
				 )`,
				`DELETE FROM users WHERE id = $1`,
			}

			for _, command := range commands {
				if _, err := pool.Exec(
					cleanupCtx, command, userID,
				); err != nil {
					t.Error(err)
					break
				}
			}

			rdb.Del(
				cleanupCtx,
				fmt.Sprintf("user:status:%d", userID),
			)
		})

		return userID
	}

	telegramID := time.Now().UnixNano()
	userID := register(telegramID)
	otherUserID := register(telegramID + 1)

	account, err := queries.GetDefaultAccount(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}

	cacheKey := fmt.Sprintf("user:status:%d", userID)

	checkBalance := func(expected int64) {
		t.Helper()

		current, err := queries.GetDefaultAccount(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}

		if current.BalanceCents != expected {
			t.Fatalf(
				"Баланс: %d, ожидали: %d",
				current.BalanceCents, expected,
			)
		}
	}

	apply := func(kind string, amount int64) TransactionResult {
		t.Helper()

		result, err := ApplyTransaction(
			ctx, pool, rdb,
			TransactionRequest{
				OperationID: newUUID(),
				UserID:      userID,
				AccountID:   account.ID,
				Type:        kind,
				AmountCents: amount,
				Category:    "test",
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		return result
	}

	reverse := func(id int64) TransactionResult {
		t.Helper()

		result, err := ReverseTransaction(
			ctx, pool, rdb, userID, id, newUUID(),
		)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}

	apply("income", 1000000)
	checkBalance(1000000)

	// 1. Отмена расхода.
	expense := apply("expense", 80000)
	checkBalance(920000)

	_, err = ReverseTransaction(
		ctx, pool, rdb,
		otherUserID, expense.TransactionID, newUUID(),
	)

	if !errors.Is(err, ErrTransactionNotFound) {
		t.Fatalf("Отмена чужой операции: %v", err)
	}

	checkBalance(920000)
	t.Log("Защита чужих операций: OK")

	if err := rdb.Set(
		ctx, cacheKey, "test", time.Minute,
	).Err(); err != nil {
		t.Fatal(err)
	}

	reversal := reverse(expense.TransactionID)
	checkBalance(1000000)

	t.Log("Отмена расхода: OK")

	exists, err := rdb.Exists(ctx, cacheKey).Result()
	if err != nil || exists != 0 {
		t.Fatalf("Кэш не инвалидирован: %d, %v", exists, err)
	}

	t.Log("Инвалидация Redis: OK")

	// 2. Повторная отмена.
	again := reverse(expense.TransactionID)

	if !again.AlreadyApplied ||
		again.TransactionID != reversal.TransactionID {
		t.Fatal("Повторная отмена не идемпотентна")
	}

	checkBalance(1000000)
	t.Log("Повторная отмена: OK")

	// 3. Запрещаем отменять саму отмену.
	_, err = ReverseTransaction(
		ctx, pool, rdb,
		userID, reversal.TransactionID, newUUID(),
	)

	if !errors.Is(err, ErrTransactionReversalNotAllowed) {
		t.Fatalf("Ожидался запрет отмены компенсации: %v", err)
	}

	checkBalance(1000000)
	t.Log("Запрет отмены компенсирующей операции: OK")

	// 4. Отмена пополнения.
	income := apply("income", 25000)
	checkBalance(1025000)

	reverse(income.TransactionID)
	checkBalance(1000000)

	t.Log("Отмена пополнения: OK")

	// 5. Конкурентная отмена.
	concurrentExpense := apply("expense", 15000)
	checkBalance(985000)

	const workers = 10

	type outcome struct {
		result TransactionResult
		err    error
	}

	start := make(chan struct{})
	results := make(chan outcome, workers)

	for i := 0; i < workers; i++ {
		uuid := newUUID()

		go func(operationID pgtype.UUID) {
			<-start

			result, err := ReverseTransaction(
				ctx,
				pool,
				rdb,
				userID,
				concurrentExpense.TransactionID,
				operationID,
			)

			results <- outcome{result, err}
		}(uuid)
	}

	close(start)

	applied := 0
	repeated := 0
	var compensationID int64

	for i := 0; i < workers; i++ {
		res := <-results

		if res.err != nil {
			t.Errorf("Конкурентная отмена: %v", res.err)
			continue
		}

		if compensationID == 0 {
			compensationID = res.result.TransactionID
		}

		if res.result.TransactionID != compensationID {
			t.Error("Созданы разные компенсации")
		}

		if res.result.AlreadyApplied {
			repeated++
		} else {
			applied++
		}
	}

	if applied != 1 || repeated != 9 {
		t.Fatalf(
			"Выполнено: %d, повторов: %d",
			applied, repeated,
		)
	}

	checkBalance(1000000)
	t.Log("10 конкурентных отмен: OK")

	// 6. Проверяем сохранение исходной записи.
	var originalCount int

	err = pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM transactions WHERE id = $1",
		expense.TransactionID,
	).Scan(&originalCount)

	if err != nil || originalCount != 1 {
		t.Fatalf("Исходная операция потеряна: %v", err)
	}

	var reversalCount int

	err = pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM transactions
		 WHERE reverses_transaction_id = $1`,
		concurrentExpense.TransactionID,
	).Scan(&reversalCount)

	if err != nil || reversalCount != 1 {
		t.Fatalf("Некорректное количество компенсаций: %v", err)
	}

	t.Log("Сохранение истории операций: OK")

	// 7. Недостаточно средств для отмены пополнения.
	largeIncome := apply("income", 2000000)
	apply("expense", 2500000)
	checkBalance(500000)

	failedUUID := newUUID()

	_, err = ReverseTransaction(
		ctx, pool, rdb,
		userID, largeIncome.TransactionID, failedUUID,
	)

	if !errors.Is(err, ErrTransactionInsufficientFunds) {
		t.Fatalf("Ожидалась ошибка недостатка средств: %v", err)
	}

	checkBalance(500000)

	var failedCount int

	err = pool.QueryRow(ctx,
		"SELECT COUNT(*) FROM transactions WHERE operation_id = $1",
		failedUUID,
	).Scan(&failedCount)

	if err != nil || failedCount != 0 {
		t.Fatalf("Rollback не выполнен: %v", err)
	}

	t.Log("Недостаточно средств и Rollback: OK")

	// 8. Запрет обычной отмены оплаты обязательства.
	obligationID, err := queries.CreateScheduledObligation(
		ctx,
		storage.CreateScheduledObligationParams{
			UserID:      userID,
			Title:       "Тестовое обязательство",
			AmountCents: 10000,
			DueDate: pgtype.Date{
				Time:  time.Now().UTC(),
				Valid: true,
			},
		},
	)

	if err != nil {
		t.Fatal(err)
	}

	payment, err := PayObligation(
		ctx, pool, rdb, userID, obligationID, newUUID(),
	)
	if err != nil {
		t.Fatal(err)
	}

	_, err = ReverseTransaction(
		ctx, pool, rdb,
		userID, payment.TransactionID, newUUID(),
	)

	if err != nil {
		t.Fatalf("Не удалось отменить оплату обязательства: %v", err)
	}

	checkBalance(500000)

	restored, err := queries.GetObligationByID(
		ctx,
		storage.GetObligationByIDParams{
			ID:     obligationID,
			UserID: userID,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if restored.PaidAt.Valid || restored.PaidTransactionID.Valid {
		t.Fatal("Обязательство не восстановлено")
	}

	t.Log("Отмена оплаты обязательства: OK")

	// 9. Отмена ежемесячного обязательства.
	recurringID, err := queries.CreateScheduledObligation(
		ctx,
		storage.CreateScheduledObligationParams{
			UserID:      userID,
			Title:       "Ежемесячный тест",
			AmountCents: 10000,
			IsRecurring: true,
			AnchorDay: pgtype.Int2{
				Int16: 10,
				Valid: true,
			},
			DueDate: pgtype.Date{
				Time:  time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC),
				Valid: true,
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	recurringPayment, err := PayObligation(
		ctx, pool, rdb, userID, recurringID, newUUID(),
	)
	if err != nil {
		t.Fatal(err)
	}

	checkBalance(490000)
	reverse(recurringPayment.TransactionID)
	checkBalance(500000)

	var recurringCount int
	var unpaidCount int

	err = pool.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE is_recurring),
			COUNT(*) FILTER (WHERE paid_at IS NULL)
		FROM obligations
		WHERE user_id = $1 AND title = $2
	`, userID, "Ежемесячный тест").
		Scan(&recurringCount, &unpaidCount)

	if err != nil {
		t.Fatal(err)
	}

	if recurringCount != 1 || unpaidCount != 2 {
		t.Fatalf(
			"Повторения: %d, неоплаченные: %d",
			recurringCount, unpaidCount,
		)
	}

	t.Log("Отмена ежемесячного платежа без дублирования: OK")

	// 10. Повторная оплата восстановленного обязательства.
	_, err = PayObligation(
		ctx, pool, rdb, userID, recurringID, newUUID(),
	)
	if err != nil {
		t.Fatal(err)
	}

	checkBalance(490000)

	err = pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM obligations
		WHERE user_id = $1 AND title = $2
	`, userID, "Ежемесячный тест").Scan(&unpaidCount)

	if err != nil || unpaidCount != 2 {
		t.Fatalf("Создалось лишнее обязательство: %v", err)
	}

	t.Log("Повторная оплата обязательства: OK")

	// 11. Создаём регулярный источник дохода.
	january := time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)
	february := time.Date(2027, 2, 28, 0, 0, 0, 0, time.UTC)

	sourceID, err := queries.CreateIncomeSource(
		ctx,
		storage.CreateIncomeSourceParams{
			UserID:      userID,
			Title:       "Тестовая зарплата",
			AmountCents: 30000,
			NextIncomeDate: pgtype.Date{
				Time:  january,
				Valid: true,
			},
			Frequency: "monthly",
			AnchorDay: pgtype.Int2{
				Int16: 31,
				Valid: true,
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	checkIncomeDate := func(expected time.Time) {
		t.Helper()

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

		if !source.IsActive ||
			!source.NextIncomeDate.Time.Equal(expected) {
			t.Fatalf("Некорректная дата дохода: %v", source.NextIncomeDate)
		}
	}

	receipt, err := ReceiveIncome(
		ctx, pool, rdb,
		userID, sourceID, january, newUUID(),
	)
	if err != nil {
		t.Fatal(err)
	}

	checkBalance(520000)
	checkIncomeDate(february)

	reverse(receipt.TransactionID)

	checkBalance(490000)
	checkIncomeDate(january)

	t.Log("Отмена дохода и восстановление даты: OK")

	// 12. Повторное получение отменённого дохода.
	secondReceipt, err := ReceiveIncome(
		ctx, pool, rdb,
		userID, sourceID, january, newUUID(),
	)
	if err != nil {
		t.Fatal(err)
	}

	if secondReceipt.AlreadyApplied ||
		secondReceipt.TransactionID == receipt.TransactionID {
		t.Fatal("Повторное подтверждение не создало новую операцию")
	}

	checkBalance(520000)
	checkIncomeDate(february)

	var totalReceipts int
	var activeReceipts int

	err = pool.QueryRow(ctx, `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE reversed_at IS NULL)
		FROM income_receipts
		WHERE source_id = $1
	`, sourceID).Scan(&totalReceipts, &activeReceipts)

	if err != nil || totalReceipts != 2 || activeReceipts != 1 {
		t.Fatalf(
			"Всего: %d, активных: %d, ошибка: %v",
			totalReceipts, activeReceipts, err,
		)
	}

	t.Log("Повторное подтверждение дохода: OK")

	// 13. Защита расписания с более поздними поступлениями.
	laterReceipt, err := ReceiveIncome(
		ctx, pool, rdb,
		userID, sourceID, february, newUUID(),
	)
	if err != nil {
		t.Fatal(err)
	}

	checkBalance(550000)

	_, err = ReverseTransaction(
		ctx, pool, rdb,
		userID, secondReceipt.TransactionID, newUUID(),
	)

	if !errors.Is(err, ErrTransactionLinked) {
		t.Fatalf("Ожидался запрет небезопасной отмены: %v", err)
	}

	checkBalance(550000)
	t.Log("Защита более поздних поступлений: OK")

	reverse(laterReceipt.TransactionID)
	checkIncomeDate(february)

	reverse(secondReceipt.TransactionID)
	checkIncomeDate(january)
	checkBalance(490000)

	t.Log("Последовательная отмена регулярных доходов: OK")
}
