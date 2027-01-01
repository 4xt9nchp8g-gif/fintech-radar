package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fintech-radar/internal/storage"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

func TestCreateObligationValidation(t *testing.T) {
	date := time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		userID    int64
		title     string
		amount    int64
		date      time.Time
		recurring bool
		anchor    int
		category  string
	}{
		{"Нулевой пользователь", 0, "Интернет", 80000, date, false, 0, ""},
		{"Пустое название", 1, "", 80000, date, false, 0, ""},
		{"Пробелы", 1, "   ", 80000, date, false, 0, ""},
		{"Длинное название", 1, strings.Repeat("Я", 61), 80000, date, false, 0, ""},
		{"Перенос строки", 1, "Платёж\nИнтернет", 80000, date, false, 0, ""},
		{"Нулевая сумма", 1, "Интернет", 0, date, false, 0, ""},
		{"Отрицательная сумма", 1, "Интернет", -100, date, false, 0, ""},
		{"Нулевая дата", 1, "Интернет", 80000, time.Time{}, false, 0, ""},
		{"Неверная категория", 1, "Интернет", 80000, date, false, 0, "__invalid__"},
		{"Нулевой AnchorDay", 1, "Интернет", 80000, date, true, 0, ""},
		{"AnchorDay больше 31", 1, "Интернет", 80000, date, true, 32, ""},
		{"Несовпадение даты", 1, "Интернет", 80000, date, true, 15, ""},
		{"AnchorDay разового платежа", 1, "Интернет", 80000, date, false, 31, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, err := CreateCategorizedObligation(
				context.Background(),
				nil,
				nil,
				tt.userID,
				tt.title,
				tt.amount,
				tt.date,
				tt.recurring,
				tt.anchor,
				tt.category,
			)

			if err == nil || id != 0 {
				t.Fatalf("ожидалась ошибка: id=%d, err=%v", id, err)
			}
		})
	}
}

func TestTransactionRequestValidation(t *testing.T) {
	valid := TransactionRequest{
		UserID:      1,
		AccountID:   1,
		OperationID: pgtype.UUID{Valid: true},
		Type:        "expense",
		AmountCents: 50000,
		Category:    "food",
	}

	tests := []struct {
		name   string
		change func(*TransactionRequest)
	}{
		{"Нулевой UserID", func(r *TransactionRequest) {
			r.UserID = 0
		}},
		{"Нулевой AccountID", func(r *TransactionRequest) {
			r.AccountID = 0
		}},
		{"Неверный UUID", func(r *TransactionRequest) {
			r.OperationID.Valid = false
		}},
		{"Нулевая сумма", func(r *TransactionRequest) {
			r.AmountCents = 0
		}},
		{"Отрицательная сумма", func(r *TransactionRequest) {
			r.AmountCents = -100
		}},
		{"Неверный тип операции", func(r *TransactionRequest) {
			r.Type = "unknown"
		}},
		{"Пустая категория", func(r *TransactionRequest) {
			r.Category = ""
		}},
		{"Категория из пробелов", func(r *TransactionRequest) {
			r.Category = "   "
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := valid
			tt.change(&req)

			_, err := applyTransactionWithQueries(
				context.Background(), nil, req,
			)

			if err == nil {
				t.Fatal("ожидалась ошибка валидации")
			}
		})
	}
}

func TestObligationLifecycleSafetyIntegration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL не задан")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 30*time.Second,
	)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	var dbName string

	if err := pool.QueryRow(
		ctx, "SELECT current_database()",
	).Scan(&dbName); err != nil {
		t.Fatal(err)
	}

	if dbName != "fintech_radar_test" {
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

	createUser := func() int64 {
		t.Helper()

		id, err := RegisterUser(ctx, pool, time.Now().UnixNano())
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			c, cancel := context.WithTimeout(
				context.Background(), 5*time.Second,
			)
			defer cancel()

			statements := []string{
				"DELETE FROM obligations WHERE user_id = $1",
				`DELETE FROM transactions WHERE account_id IN (
					SELECT id FROM accounts WHERE user_id = $1
				)`,
				"DELETE FROM users WHERE id = $1",
			}

			for _, sql := range statements {
				if _, err := pool.Exec(c, sql, id); err != nil {
					t.Error(err)
					break
				}
			}

			if err := rdb.Del(
				c, fmt.Sprintf("user:status:%d", id),
			).Err(); err != nil {
				t.Error(err)
			}
		})

		return id
	}

	userID := createUser()
	otherUserID := createUser()

	q := storage.New(pool)

	date := time.Date(2027, 1, 31, 0, 0, 0, 0, time.UTC)
	key := fmt.Sprintf("user:status:%d", userID)

	newUUID := func() pgtype.UUID {
		t.Helper()

		var id [16]byte

		if _, err := rand.Read(id[:]); err != nil {
			t.Fatal(err)
		}

		id[6] = (id[6] & 0x0f) | 0x40
		id[8] = (id[8] & 0x3f) | 0x80

		return pgtype.UUID{Bytes: id, Valid: true}
	}

	checkBalance := func(want int64) {
		t.Helper()

		got, err := q.GetUserTotalBalance(ctx, userID)

		if err != nil || got != want {
			t.Fatalf("баланс %d, ожидали %d, ошибка %v", got, want, err)
		}
	}

	seedCache := func() {
		t.Helper()

		if err := rdb.Set(ctx, key, "test", time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
	}

	checkCache := func(want int64) {
		t.Helper()

		got, err := rdb.Exists(ctx, key).Result()

		if err != nil || got != want {
			t.Fatalf("Redis exists=%d, ожидали %d: %v", got, want, err)
		}
	}

	create := func(title string, amount int64, recurring bool, anchor int) int64 {
		t.Helper()

		id, err := CreateScheduledObligation(
			ctx, rdb, q, userID,
			title, amount, date, recurring, anchor,
		)

		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	getObligation := func(id int64) storage.Obligation {
		t.Helper()

		ob, err := q.GetObligationByID(
			ctx,
			storage.GetObligationByIDParams{
				ID: id, UserID: userID,
			},
		)

		if err != nil {
			t.Fatal(err)
		}

		return ob
	}

	// 1. Создание обязательства не списывает деньги.
	seedCache()

	id := create("  Подписка  ", 80000, false, 0)

	checkBalance(0)
	checkCache(0)

	ob := getObligation(id)

	if ob.Title != "Подписка" || ob.AmountCents != 80000 {
		t.Fatal("неверные данные обязательства")
	}

	t.Log("Создание обязательства: OK")

	// 2. Изменение категории.
	err = UpdateScheduleCategory(
		ctx, q, userID, id, "subscriptions", false,
	)

	if err != nil {
		t.Fatal(err)
	}

	if getObligation(id).CategoryID != "subscriptions" {
		t.Fatal("категория не сохранилась")
	}

	err = UpdateScheduleCategory(
		ctx, q, userID, id, "__invalid__", false,
	)

	if err == nil {
		t.Fatal("принята неизвестная категория")
	}

	t.Log("Управление категориями: OK")

	// 3. Изоляция пользователей.
	err = UpdateScheduleCategory(
		ctx, q, otherUserID, id, "subscriptions", false,
	)

	if err == nil {
		t.Fatal("чужая категория изменена")
	}

	err = DeleteScheduledObligation(
		ctx, rdb, q, otherUserID, id,
	)

	if !errors.Is(err, ErrObligationNotFound) {
		t.Fatalf("чужое удаление: %v", err)
	}

	t.Log("Изоляция пользователей: OK")

	// 4. Удаление неоплаченного обязательства.
	seedCache()

	err = DeleteScheduledObligation(
		ctx, rdb, q, userID, id,
	)

	if err != nil {
		t.Fatal(err)
	}

	checkCache(0)

	_, err = q.GetObligationByID(
		ctx,
		storage.GetObligationByIDParams{
			ID: id, UserID: userID,
		},
	)

	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("обязательство не удалено: %v", err)
	}

	t.Log("Удаление обязательства: OK")

	// 5. Начальный баланс: 500 рублей.
	_, err = pool.Exec(
		ctx,
		`UPDATE accounts SET balance_cents = 50000
		 WHERE user_id = $1 AND is_default = TRUE`,
		userID,
	)

	if err != nil {
		t.Fatal(err)
	}

	checkBalance(50000)

	// 6. Недостаток средств при другой фактической сумме.
	monthlyID := create("Ежемесячный платёж", 30000, true, 31)
	monthly := getObligation(monthlyID)

	failedUUID := newUUID()

	seedCache()

	_, err = PayObligationActual(
		ctx, pool, rdb, userID, monthlyID,
		failedUUID, monthly, 60000,
	)

	if !errors.Is(err, ErrTransactionInsufficientFunds) {
		t.Fatalf("ожидалась нехватка средств: %v", err)
	}

	checkBalance(50000)
	checkCache(1)

	if getObligation(monthlyID).PaidAt.Valid {
		t.Fatal("неуспешная оплата отмечена оплаченной")
	}

	_, err = q.GetTransactionByOperationID(
		ctx,
		storage.GetTransactionByOperationIDParams{
			UserID: userID, OperationID: failedUUID,
		},
	)

	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("неуспешная финансовая операция сохранилась")
	}

	items, err := q.ListUnpaidObligations(ctx, userID)

	if err != nil || len(items) != 1 {
		t.Fatal("неуспешная оплата создала лишнее повторение")
	}

	t.Log("Нехватка средств при фактической сумме: OK")

	// 7. Два разных платежа конкурируют за один баланс.
	firstID := create("Первый платёж", 40000, false, 0)
	secondID := create("Второй платёж", 40000, false, 0)

	type outcome struct {
		id   int64
		uuid pgtype.UUID
		err  error
	}

	start := make(chan struct{})
	results := make(chan outcome, 2)

	for _, paymentID := range []int64{firstID, secondID} {
		uuid := newUUID()

		go func(id int64, op pgtype.UUID) {
			<-start

			_, err := PayObligation(
				ctx, pool, rdb, userID, id, op,
			)

			results <- outcome{id: id, uuid: op, err: err}
		}(paymentID, uuid)
	}

	close(start)

	successes := 0
	rejected := 0

	for i := 0; i < 2; i++ {
		result := <-results

		switch {
		case result.err == nil:
			successes++

			if !getObligation(result.id).PaidAt.Valid {
				t.Fatal("успешный платёж не отмечен оплаченным")
			}

		case errors.Is(result.err, ErrTransactionInsufficientFunds):
			rejected++

			if getObligation(result.id).PaidAt.Valid {
				t.Fatal("отклонённый платёж отмечен оплаченным")
			}

			_, err := q.GetTransactionByOperationID(
				ctx,
				storage.GetTransactionByOperationIDParams{
					UserID: userID, OperationID: result.uuid,
				},
			)

			if !errors.Is(err, pgx.ErrNoRows) {
				t.Fatal("отклонённая операция осталась в истории")
			}

		default:
			t.Fatalf("неожиданная ошибка: %v", result.err)
		}
	}

	if successes != 1 || rejected != 1 {
		t.Fatalf("успешных=%d, отклонённых=%d", successes, rejected)
	}

	checkBalance(10000)

	t.Log("Конкуренция двух разных платежей: OK")

	// 8. Списание ровно оставшегося баланса.
	result, err := PayObligationActual(
		ctx, pool, rdb, userID, monthlyID,
		newUUID(), getObligation(monthlyID), 10000,
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.BalanceAfter != 0 || result.AmountCents != 10000 {
		t.Fatalf("неверный результат: %+v", result)
	}

	checkBalance(0)

	t.Log("Списание всего остатка: OK")

	// 9. Следующий ежемесячный платёж сохраняет исходную сумму.
	var nextAmount int64
	var nextDate pgtype.Date

	err = pool.QueryRow(
		ctx,
		`SELECT amount_cents, due_date
		 FROM obligations
		 WHERE user_id = $1 AND title = $2
		   AND paid_at IS NULL`,
		userID, "Ежемесячный платёж",
	).Scan(&nextAmount, &nextDate)

	if err != nil {
		t.Fatal(err)
	}

	if nextAmount != 30000 ||
		!nextDate.Valid ||
		nextDate.Time.Format(time.DateOnly) != "2027-02-28" {
		t.Fatal("неверное повторение ежемесячного платежа")
	}

	t.Log("Сохранение плановой суммы: OK")

	// 10. Оплаченный платёж нельзя удалить обычным удалением.
	err = DeleteScheduledObligation(
		ctx, rdb, q, userID, monthlyID,
	)

	if !errors.Is(err, ErrObligationNotFound) {
		t.Fatalf("оплаченный платёж не защищён: %v", err)
	}

	history, err := q.ListUserTransactions(ctx, userID)

	if err != nil || len(history) != 2 {
		t.Fatalf("ожидали две операции, ошибка %v", err)
	}

	checkBalance(0)

	t.Log("Защита оплаченных обязательств и истории: OK")
}
