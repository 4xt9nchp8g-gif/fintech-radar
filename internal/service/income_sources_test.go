package service

import (
	"context"
	"errors"
	"fintech-radar/internal/storage"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

func TestValidateIncomeSourceErrors(t *testing.T) {
	today := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	valid := IncomeSourceRequest{
		UserID:         1,
		Title:          "Зарплата",
		AmountCents:    5000000,
		NextIncomeDate: today.AddDate(0, 0, 14),
		Frequency:      "monthly",
		AnchorDay:      15,
	}

	tests := []struct {
		name   string
		change func(*IncomeSourceRequest)
	}{
		{
			"Несуществующая категория",
			func(r *IncomeSourceRequest) {
				r.CategoryID = "__invalid__"
			},
		},
		{
			"Нулевой ID пользователя",
			func(r *IncomeSourceRequest) {
				r.UserID = 0
			},
		},
		{
			"Отрицательный ID пользователя",
			func(r *IncomeSourceRequest) {
				r.UserID = -1
			},
		},
		{
			"Пустое название",
			func(r *IncomeSourceRequest) {
				r.Title = ""
			},
		},
		{
			"Название из пробелов",
			func(r *IncomeSourceRequest) {
				r.Title = "   "
			},
		},
		{
			"Слишком длинное название",
			func(r *IncomeSourceRequest) {
				r.Title = strings.Repeat("Я", 61)
			},
		},
		{
			"Перенос строки в названии",
			func(r *IncomeSourceRequest) {
				r.Title = "Основная\nзарплата"
			},
		},
		{
			"Нулевая сумма",
			func(r *IncomeSourceRequest) {
				r.AmountCents = 0
			},
		},
		{
			"Отрицательная сумма",
			func(r *IncomeSourceRequest) {
				r.AmountCents = -100
			},
		},
		{
			"Нулевая дата",
			func(r *IncomeSourceRequest) {
				r.NextIncomeDate = time.Time{}
			},
		},
		{
			"Прошедшая дата",
			func(r *IncomeSourceRequest) {
				r.NextIncomeDate = today.AddDate(0, 0, -1)
			},
		},
		{
			"Неизвестная периодичность",
			func(r *IncomeSourceRequest) {
				r.Frequency = "daily"
			},
		},
		{
			"Пустая периодичность",
			func(r *IncomeSourceRequest) {
				r.Frequency = ""
			},
		},
		{
			"AnchorDay для разового дохода",
			func(r *IncomeSourceRequest) {
				r.Frequency = "once"
			},
		},
		{
			"AnchorDay для еженедельного дохода",
			func(r *IncomeSourceRequest) {
				r.Frequency = "weekly"
			},
		},
		{
			"Нулевой AnchorDay",
			func(r *IncomeSourceRequest) {
				r.AnchorDay = 0
			},
		},
		{
			"AnchorDay больше 31",
			func(r *IncomeSourceRequest) {
				r.AnchorDay = 32
			},
		},
		{
			"Дата не соответствует AnchorDay",
			func(r *IncomeSourceRequest) {
				r.AnchorDay = 20
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := valid
			tt.change(&req)

			_, _, err := validateIncomeSource(req, today)

			if err == nil {
				t.Fatal("ожидалась ошибка валидации")
			}
		})
	}
}

func TestValidateIncomeSourceSuccess(t *testing.T) {
	today := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		date      string
		frequency string
		anchorDay int
		wantValid bool
	}{
		{"Разовый доход", "2027-01-01", "once", 0, false},
		{"Еженедельный доход", "2027-01-08", "weekly", 0, false},
		{"Доход раз в две недели", "2027-01-15", "biweekly", 0, false},
		{"Ежемесячный доход", "2027-01-15", "monthly", 15, true},
		{"Короткий февраль", "2027-02-28", "monthly", 31, true},
		{"Високосный февраль", "2028-02-29", "monthly", 31, true},
		{"Последний день апреля", "2027-04-30", "monthly", 31, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			date, err := time.Parse(time.DateOnly, tt.date)
			if err != nil {
				t.Fatal(err)
			}

			req := IncomeSourceRequest{
				UserID:         1,
				Title:          "  Зарплата  ",
				AmountCents:    5000000,
				NextIncomeDate: date.Add(15 * time.Hour),
				Frequency:      tt.frequency,
				AnchorDay:      tt.anchorDay,
			}

			got, anchor, err := validateIncomeSource(req, today)
			if err != nil {
				t.Fatal(err)
			}

			if got.Title != "Зарплата" {
				t.Errorf("название не нормализовано: %q", got.Title)
			}

			if got.NextIncomeDate != date {
				t.Errorf(
					"получили дату %v, ожидали %v",
					got.NextIncomeDate,
					date,
				)
			}

			if anchor.Valid != tt.wantValid {
				t.Fatalf("неверное значение anchor.Valid")
			}

			if anchor.Valid && int(anchor.Int16) != tt.anchorDay {
				t.Errorf("неверный AnchorDay: %d", anchor.Int16)
			}

			if got.AmountCents != req.AmountCents {
				t.Fatal("сумма дохода изменилась")
			}
		})
	}
}

func TestIncomeSourcesLifecycleIntegration(t *testing.T) {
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

	createUser := func() int64 {
		t.Helper()

		userID, err := RegisterUser(ctx, pool, time.Now().UnixNano())
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() {
			cleanupCtx, cancel := context.WithTimeout(
				context.Background(), 5*time.Second,
			)
			defer cancel()

			if _, err := pool.Exec(
				cleanupCtx,
				"DELETE FROM users WHERE id = $1",
				userID,
			); err != nil {
				t.Error(err)
			}

			key := fmt.Sprintf("user:status:%d", userID)

			if err := rdb.Del(cleanupCtx, key).Err(); err != nil {
				t.Error(err)
			}
		})

		return userID
	}

	userID := createUser()
	otherUserID := createUser()

	queries := storage.New(pool)

	cacheKey := fmt.Sprintf("user:status:%d", userID)

	seedCache := func() {
		t.Helper()

		if err := rdb.Set(
			ctx, cacheKey, "test", time.Minute,
		).Err(); err != nil {
			t.Fatal(err)
		}
	}

	checkCacheInvalidated := func() {
		t.Helper()

		exists, err := rdb.Exists(ctx, cacheKey).Result()
		if err != nil {
			t.Fatal(err)
		}

		if exists != 0 {
			t.Fatal("кэш не был инвалидирован")
		}
	}

	checkBalance := func() {
		t.Helper()

		account, err := queries.GetDefaultAccount(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}

		if account.BalanceCents != 0 {
			t.Fatal("управление источником изменило баланс")
		}
	}

	dueDate := incomeCalendarDate(
		time.Now().UTC(),
	).AddDate(0, 0, 7)

	req := IncomeSourceRequest{
		UserID:         userID,
		Title:          "Тестовая зарплата",
		AmountCents:    5000000,
		NextIncomeDate: dueDate,
		Frequency:      "weekly",
	}

	// 1. Некорректный доход не создаётся.
	invalid := req
	invalid.AmountCents = -100

	if _, err := CreateIncomeSource(
		ctx, rdb, queries, invalid,
	); err == nil {
		t.Fatal("создан доход с отрицательной суммой")
	}

	// 2. Создание источника дохода.
	seedCache()

	sourceID, err := CreateIncomeSource(
		ctx, rdb, queries, req,
	)

	if err != nil {
		t.Fatal(err)
	}

	if sourceID <= 0 {
		t.Fatal("некорректный ID источника")
	}

	checkCacheInvalidated()
	checkBalance()

	t.Log("Создание источника дохода: OK")

	// 3. Изменение источника дохода.
	updated := req
	updated.Title = "Новая зарплата"
	updated.AmountCents = 8000000
	updated.NextIncomeDate = dueDate.AddDate(0, 0, 7)

	seedCache()

	err = UpdateIncomeSource(
		ctx, rdb, queries, sourceID, updated,
	)

	if err != nil {
		t.Fatal(err)
	}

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

	if source.Title != updated.Title ||
		source.AmountCents != updated.AmountCents {
		t.Fatal("изменения источника не сохранились")
	}

	if !source.NextIncomeDate.Valid ||
		!source.NextIncomeDate.Time.Equal(updated.NextIncomeDate) {
		t.Fatal("дата источника не обновилась")
	}

	checkCacheInvalidated()
	checkBalance()

	t.Log("Изменение источника дохода: OK")

	// 4. Защита источника от другого пользователя.
	foreign := updated
	foreign.UserID = otherUserID
	foreign.AmountCents = 1

	err = UpdateIncomeSource(
		ctx, rdb, queries, sourceID, foreign,
	)

	if !errors.Is(err, ErrIncomeSourceNotEditable) {
		t.Fatalf("чужое изменение: неожиданная ошибка %v", err)
	}

	err = DeactivateIncomeSource(
		ctx, rdb, queries, otherUserID, sourceID,
	)

	if !errors.Is(err, ErrIncomeSourceNotFound) {
		t.Fatalf("чужое удаление: неожиданная ошибка %v", err)
	}

	t.Log("Изоляция пользователей: OK")

	// 5. Некорректный ID источника.
	err = UpdateIncomeSource(
		ctx, rdb, queries, 0, updated,
	)

	if !errors.Is(err, ErrIncomeSourceNotFound) {
		t.Fatalf("неожиданная ошибка: %v", err)
	}

	err = DeactivateIncomeSource(
		ctx, rdb, queries, userID, 0,
	)

	if err == nil {
		t.Fatal("ожидалась ошибка ID")
	}

	// 6. Деактивация источника.
	seedCache()

	err = DeactivateIncomeSource(
		ctx, rdb, queries, userID, sourceID,
	)

	if err != nil {
		t.Fatal(err)
	}

	var active bool

	err = pool.QueryRow(
		ctx,
		`SELECT is_active
		 FROM income_sources
		 WHERE id = $1 AND user_id = $2`,
		sourceID,
		userID,
	).Scan(&active)

	if err != nil {
		t.Fatal(err)
	}

	if active {
		t.Fatal("источник остался активным")
	}

	checkCacheInvalidated()
	checkBalance()

	t.Log("Деактивация источника дохода: OK")

	// 7. Управление плановыми доходами не создаёт транзакций.
	history, err := queries.ListUserTransactions(ctx, userID)

	if err != nil {
		t.Fatal(err)
	}

	if len(history) != 0 {
		t.Fatal("созданы незапланированные транзакции")
	}

	t.Log("Баланс и история не изменились: OK")
}
