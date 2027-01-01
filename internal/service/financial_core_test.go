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

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

func TestProjectIncomeSourcesErrors(t *testing.T) {
	today := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	end := today.AddDate(0, 0, 30)

	valid := storage.IncomeSource{
		ID:          1,
		IsActive:    true,
		AmountCents: 5000000,
		Frequency:   "weekly",
		NextIncomeDate: pgtype.Date{
			Time:  today.AddDate(0, 0, 1),
			Valid: true,
		},
	}

	tests := []struct {
		name   string
		change func(*storage.IncomeSource)
	}{
		{
			"Отсутствует дата",
			func(s *storage.IncomeSource) {
				s.NextIncomeDate.Valid = false
			},
		},
		{
			"Нулевая сумма",
			func(s *storage.IncomeSource) {
				s.AmountCents = 0
			},
		},
		{
			"Отрицательная сумма",
			func(s *storage.IncomeSource) {
				s.AmountCents = -100
			},
		},
		{
			"Неизвестная периодичность",
			func(s *storage.IncomeSource) {
				s.Frequency = "daily"
			},
		},
		{
			"Некорректный AnchorDay",
			func(s *storage.IncomeSource) {
				s.Frequency = "monthly"
				s.AnchorDay = pgtype.Int2{
					Int16: 32,
					Valid: true,
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := valid
			tt.change(&item)

			_, err := projectIncomeSources(
				[]storage.IncomeSource{item}, today, end,
			)

			if err == nil {
				t.Fatal("ожидалась ошибка")
			}
		})
	}
}

func TestProjectForecastObligationsErrors(t *testing.T) {
	today := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	end := today.AddDate(0, 0, 30)

	valid := storage.Obligation{
		ID:          1,
		AmountCents: 100000,
		DueDate: pgtype.Date{
			Time:  today.AddDate(0, 0, 9),
			Valid: true,
		},
		IsRecurring: true,
		AnchorDay: pgtype.Int2{
			Int16: 10,
			Valid: true,
		},
	}

	tests := []struct {
		name   string
		change func(*storage.Obligation)
	}{
		{
			"Отсутствует дата",
			func(o *storage.Obligation) {
				o.DueDate.Valid = false
			},
		},
		{
			"Отрицательная сумма",
			func(o *storage.Obligation) {
				o.AmountCents = -100
			},
		},
		{
			"Нулевая сумма",
			func(o *storage.Obligation) {
				o.AmountCents = 0
			},
		},
		{
			"Отсутствует AnchorDay",
			func(o *storage.Obligation) {
				o.AnchorDay.Valid = false
			},
		},
		{
			"Нулевой AnchorDay",
			func(o *storage.Obligation) {
				o.AnchorDay.Int16 = 0
			},
		},
		{
			"AnchorDay больше 31",
			func(o *storage.Obligation) {
				o.AnchorDay.Int16 = 32
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := valid
			tt.change(&item)

			_, err := projectForecastObligations(
				[]storage.Obligation{item}, today, end,
			)

			if err == nil {
				t.Fatal("ожидалась ошибка")
			}
		})
	}
}

func TestSumProjectedObligationsBoundaries(t *testing.T) {
	today := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	end := today.AddDate(0, 0, 30)

	makeItem := func(day int, amount int64) storage.Obligation {
		return storage.Obligation{
			AmountCents: amount,
			DueDate: pgtype.Date{
				Time:  today.AddDate(0, 0, day),
				Valid: true,
			},
		}
	}

	paid := makeItem(3, 900000)
	paid.PaidAt.Valid = true

	items := []storage.Obligation{
		makeItem(-5, 10000),
		makeItem(0, 20000),
		makeItem(29, 30000),
		makeItem(30, 900000),
		paid,
	}

	got, err := SumProjectedObligations(items, today, end)
	if err != nil {
		t.Fatal(err)
	}

	if got != 60000 {
		t.Fatalf("ожидали 60000, получили %d", got)
	}

	got, err = SumProjectedObligations(items, today, today)
	if err != nil || got != 0 {
		t.Fatalf("пустой период: %d, %v", got, err)
	}

	const maxCents = int64(1<<63 - 1)

	_, err = SumProjectedObligations(
		[]storage.Obligation{
			makeItem(1, maxCents),
			makeItem(2, 1),
		},
		today,
		end,
	)

	if err == nil || !strings.Contains(err.Error(), "переполнение") {
		t.Fatalf("ожидалась ошибка переполнения: %v", err)
	}
}

func TestFinancialCoreIntegration(t *testing.T) {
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

	userID, err := RegisterUser(ctx, pool, time.Now().UnixNano())
	if err != nil {
		t.Fatal(err)
	}

	key := fmt.Sprintf("user:status:%d", userID)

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

		if err := rdb.Del(cleanupCtx, key).Err(); err != nil {
			t.Error(err)
		}
	})

	queries := storage.New(pool)

	today := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	salaryDate := today.AddDate(0, 0, 5)

	date := func(day int) pgtype.Date {
		return pgtype.Date{
			Time:  today.AddDate(0, 0, day),
			Valid: true,
		}
	}

	setBalance := func(amount int64) {
		t.Helper()

		tag, err := pool.Exec(
			ctx,
			`UPDATE accounts
			 SET balance_cents = $1
			 WHERE user_id = $2 AND is_default = TRUE`,
			amount, userID,
		)

		if err != nil {
			t.Fatal(err)
		}

		if tag.RowsAffected() != 1 {
			t.Fatal("основной счёт пользователя не найден")
		}
	}

	addIncome := func(title string, day int, amount int64) {
		t.Helper()

		_, err := queries.CreateIncomeSource(
			ctx,
			storage.CreateIncomeSourceParams{
				UserID:         userID,
				Title:          title,
				AmountCents:    amount,
				NextIncomeDate: date(day),
				Frequency:      "once",
			},
		)

		if err != nil {
			t.Fatal(err)
		}
	}

	addObligation := func(title string, day int, amount int64) {
		t.Helper()

		_, err := queries.CreateScheduledObligation(
			ctx,
			storage.CreateScheduledObligationParams{
				UserID:      userID,
				Title:       title,
				AmountCents: amount,
				DueDate:     date(day),
			},
		)

		if err != nil {
			t.Fatal(err)
		}
	}

	// 1. Новый пользователь без финансовых данных.
	_, err = GetNextIncome(ctx, queries, userID, today)

	if !errors.Is(err, ErrIncomeNotConfigured) {
		t.Fatalf("ожидали ErrIncomeNotConfigured: %v", err)
	}

	forecast, err := GetForecastFromSources(
		ctx, queries, userID, today,
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(forecast.Days) != 30 ||
		!forecast.FirstGapDate.IsZero() {
		t.Fatal("некорректный пустой прогноз")
	}

	for _, day := range forecast.Days {
		if day.BalanceCents != 0 {
			t.Fatal("пустой прогноз содержит деньги")
		}
	}

	t.Log("Пустой финансовый профиль: OK")

	// 2. Доход сегодня и просроченный доход.
	addIncome("Просроченный доход", -1, 900000)
	addIncome("Сегодняшний доход", 0, 900000)

	next, err := GetNextIncome(ctx, queries, userID, today)

	if !errors.Is(err, ErrIncomeDue) || next.DueCount != 2 {
		t.Fatalf("неверный статус ожидаемых доходов: %+v, %v", next, err)
	}

	t.Log("Доходы, требующие подтверждения: OK")

	// 3. Несколько поступлений в ближайшую дату.
	addIncome("Зарплата", 5, 60000)
	addIncome("Аванс", 5, 40000)
	addIncome("Подработка", 10, 50000)

	next, err = GetNextIncome(ctx, queries, userID, today)
	if err != nil {
		t.Fatal(err)
	}

	if !next.Date.Equal(salaryDate) ||
		next.AmountCents != 100000 ||
		next.DueCount != 2 {
		t.Fatalf("неверный ближайший доход: %+v", next)
	}

	t.Log("Суммирование ближайших доходов: OK")

	// 4. Баланс и просроченный обязательный платёж.
	setBalance(100000)
	addObligation("Просроченный платёж", -2, 20000)

	limit, err := calculateUserLimit(
		ctx, queries, userID, today, salaryDate,
	)

	if err != nil || limit != 16000 {
		t.Fatalf("ожидали лимит 16000, получили %d: %v", limit, err)
	}

	limit, err = calculateUserLimit(
		ctx, queries, userID, today, today,
	)

	if err != nil || limit != 0 {
		t.Fatalf("нулевой период: %d, %v", limit, err)
	}

	t.Log("Дневной лимит: OK")

	// 5. Cache Miss и Cache Hit.
	limit, err = GetUserStatus(
		ctx, rdb, queries, userID, today, salaryDate,
	)

	if err != nil || limit != 16000 {
		t.Fatalf("Cache Miss: %d, %v", limit, err)
	}

	ttl, err := rdb.TTL(ctx, key).Result()

	if err != nil || ttl <= 0 || ttl > time.Hour {
		t.Fatalf("некорректный TTL: %v, %v", ttl, err)
	}

	// Меняем БД напрямую, намеренно обходя инвалидацию.
	setBalance(120000)

	limit, err = GetUserStatus(
		ctx, rdb, queries, userID, today, salaryDate,
	)

	if err != nil || limit != 16000 {
		t.Fatalf("Cache Hit: %d, %v", limit, err)
	}

	if err := InvalidateUserStatus(ctx, rdb, userID); err != nil {
		t.Fatal(err)
	}

	limit, err = GetUserStatus(
		ctx, rdb, queries, userID, today, salaryDate,
	)

	if err != nil || limit != 20000 {
		t.Fatalf("после инвалидации: %d, %v", limit, err)
	}

	t.Log("Cache Hit, Cache Miss и TTL: OK")

	// 6. Повреждённый JSON в Redis.
	if err := rdb.Set(
		ctx, key, "invalid-json", time.Minute,
	).Err(); err != nil {
		t.Fatal(err)
	}

	limit, err = GetUserStatus(
		ctx, rdb, queries, userID, today, salaryDate,
	)

	if err != nil || limit != 20000 {
		t.Fatalf("восстановление кэша: %d, %v", limit, err)
	}

	// Новая дата дохода требует перерасчёта.
	limit, err = GetUserStatus(
		ctx, rdb, queries, userID,
		today, today.AddDate(0, 0, 4),
	)

	if err != nil || limit != 25000 {
		t.Fatalf("изменение даты дохода: %d, %v", limit, err)
	}

	t.Log("Восстановление кэша и перерасчёт даты: OK")

	// 7. Финансовый прогноз с кассовым разрывом.
	setBalance(100000)

	addObligation("Крупный платёж", 2, 100000)
	addObligation("Платёж в день дохода", 5, 30000)

	if err := InvalidateUserStatus(ctx, rdb, userID); err != nil {
		t.Fatal(err)
	}

	forecast, err = GetForecastFromSources(
		ctx, queries, userID, today,
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(forecast.Days) != 30 {
		t.Fatal("прогноз должен содержать 30 дней")
	}

	if !forecast.FirstGapDate.Equal(today.AddDate(0, 0, 2)) ||
		forecast.ShortfallCents != 20000 {
		t.Fatalf(
			"неверный кассовый разрыв: %v, %d",
			forecast.FirstGapDate,
			forecast.ShortfallCents,
		)
	}

	wantBalances := map[int]int64{
		0:  80000,
		2:  -20000,
		5:  50000,
		10: 100000,
		29: 100000,
	}

	for day, want := range wantBalances {
		if forecast.Days[day].BalanceCents != want {
			t.Errorf(
				"день %d: ожидали %d, получили %d",
				day, want,
				forecast.Days[day].BalanceCents,
			)
		}
	}

	t.Log("Прогноз и первый кассовый разрыв: OK")

	// 8. При дефиците дневной лимит равен нулю.
	limit, err = GetUserStatus(
		ctx, rdb, queries, userID, today, salaryDate,
	)

	if err != nil || limit != 0 {
		t.Fatalf("при дефиците ожидался нулевой лимит: %d, %v", limit, err)
	}

	t.Log("Защита дневного лимита: OK")

	// 9. Совместимость со старым прогнозом.
	legacy, err := GetForecast(
		ctx, queries, userID,
		today, salaryDate, 100000,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !legacy.FirstGapDate.Equal(today.AddDate(0, 0, 2)) ||
		legacy.ShortfallCents != 20000 ||
		legacy.Days[5].BalanceCents != 50000 {
		t.Fatal("некорректный legacy-прогноз")
	}

	t.Log("Совместимость старого прогноза: OK")

	// 10. Прогноз не должен изменять реальные деньги.
	balance, err := queries.GetUserTotalBalance(ctx, userID)

	if err != nil || balance != 100000 {
		t.Fatalf("изменился фактический баланс: %d, %v", balance, err)
	}

	history, err := queries.ListUserTransactions(ctx, userID)

	if err != nil || len(history) != 0 {
		t.Fatal("прогноз создал реальные транзакции")
	}

	t.Log("Отсутствие побочных финансовых эффектов: OK")

	// 11. Защита от переполнения int64.
	addIncome("Проверка переполнения", 5, int64(1<<63-1))

	_, err = GetNextIncome(ctx, queries, userID, today)

	if err == nil || !strings.Contains(err.Error(), "переполнение") {
		t.Fatalf("ожидалась ошибка переполнения доходов: %v", err)
	}

	_, err = GetForecastFromSources(ctx, queries, userID, today)

	if err == nil || !strings.Contains(err.Error(), "слишком большая") {
		t.Fatalf("ожидалась ошибка переполнения прогноза: %v", err)
	}

	t.Log("Защита от переполнения int64: OK")
}
