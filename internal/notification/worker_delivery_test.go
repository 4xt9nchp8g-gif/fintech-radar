package notification

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestNotificationWorkerDelivery(t *testing.T) {
	dsn := os.Getenv("NOTIFICATION_TEST_DATABASE_URL")

	if dsn == "" {
		t.Skip("NOTIFICATION_TEST_DATABASE_URL не задан")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 30*time.Second,
	)
	defer cancel()

	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()

	var dbName string

	if err := admin.QueryRow(
		ctx, "SELECT current_database()",
	).Scan(&dbName); err != nil {
		t.Fatal(err)
	}

	if dbName != "fintech_radar_test" {
		t.Fatal("разрешена только тестовая база")
	}

	schema := fmt.Sprintf(
		"notification_delivery_%d", time.Now().UnixNano(),
	)

	quoted := pgx.Identifier{schema}.Sanitize()

	if _, err := admin.Exec(
		ctx, "CREATE SCHEMA "+quoted,
	); err != nil {
		t.Fatal(err)
	}

	defer func() {
		c, cancel := context.WithTimeout(
			context.Background(), 5*time.Second,
		)
		defer cancel()

		if _, err := admin.Exec(
			c, "DROP SCHEMA "+quoted+" CASCADE",
		); err != nil {
			t.Error(err)
		}
	}()

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}

	cfg.ConnConfig.RuntimeParams["search_path"] = schema

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	exec := func(sql string, args ...any) {
		t.Helper()

		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	exec(`
		CREATE TABLE users (
			id BIGINT PRIMARY KEY,
			telegram_id BIGINT UNIQUE NOT NULL
		);

		CREATE TABLE income_sources (
			id BIGINT PRIMARY KEY,
			user_id BIGINT NOT NULL,
			title TEXT,
			amount_cents BIGINT,
			category_id TEXT,
			next_income_date DATE,
			is_active BOOLEAN
		);

		CREATE TABLE obligations (
			id BIGINT PRIMARY KEY,
			user_id BIGINT NOT NULL,
			title TEXT,
			amount_cents BIGINT,
			category_id TEXT,
			due_date DATE,
			paid_at TIMESTAMPTZ
		);
	`)

	migrations := []string{
		"../../migrations/20261230204500_notifications.sql",
		"../../migrations/20261231004500_user_timezones.sql",
	}

	for _, path := range migrations {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}

		exec(strings.Split(string(raw), "-- +goose Down")[0])
	}

	exec(`
		INSERT INTO users(id, telegram_id)
		VALUES (1, 111), (2, 222)
	`)

	s := Store{Pool: pool}

	// 1. Уведомления включены по умолчанию.
	enabled, err := s.Enabled(ctx, 111)

	if err != nil || !enabled {
		t.Fatalf("неверное значение по умолчанию: %v, %v", enabled, err)
	}

	if _, err := s.Enabled(ctx, 999); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("несуществующий пользователь: %v", err)
	}

	if err := s.SetEnabled(ctx, 999, false); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("несуществующий пользователь: %v", err)
	}

	if err := s.SetEnabled(ctx, 222, false); err != nil {
		t.Fatal(err)
	}

	enabled, err = s.Enabled(ctx, 222)
	if err != nil || enabled {
		t.Fatal("уведомления не отключились")
	}

	t.Log("Настройки уведомлений: OK")

	// 2. Настройки часового пояса.
	if err := s.SetTimezone(ctx, 111, "UTC"); err != nil {
		t.Fatal(err)
	}

	if err := s.SetTimezone(ctx, 111, "Invalid/Timezone"); err == nil {
		t.Fatal("принят некорректный часовой пояс")
	}

	zone, err := s.Timezone(ctx, 111)

	if err != nil || zone != "UTC" {
		t.Fatalf("неверный часовой пояс: %s, %v", zone, err)
	}

	if err := s.SetTimezone(ctx, 111, "UTC"); err != nil {
		t.Fatal(err)
	}

	t.Log("Проверка часового пояса: OK")

	// 3. Создаём просроченные тестовые доходы.
	dueDate := time.Now().UTC().
		AddDate(0, 0, -1).
		Format(time.DateOnly)

	exec(`
		INSERT INTO income_sources
		VALUES
		(1, 1, 'Тестовый доход', 50000, 'salary', $1::date, true),
		(2, 2, 'Отключённый доход', 10000, 'salary', $1::date, true)
	`, dueDate)

	if err := s.Discover(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}

	// Повторное обнаружение не создаёт дубликаты.
	if err := s.Discover(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}

	var count int

	if err := pool.QueryRow(
		ctx, "SELECT count(*) FROM schedule_notifications",
	).Scan(&count); err != nil {
		t.Fatal(err)
	}

	if count != 1 {
		t.Fatalf("ожидали одно напоминание, получили %d", count)
	}

	t.Log("Discover без дублирования: OK")

	// Делаем тестовое напоминание готовым к отправке
	// независимо от текущего времени суток.
	makeDue := func() {
		t.Helper()

		exec(`
			UPDATE schedule_notifications
			SET next_at = now() - interval '1 minute',
			    next_mode = 'absolute',
			    lease_until = '-infinity'
			WHERE user_id = 1
		`)
	}

	makeDue()

	// 4. Восемь worker пытаются забрать одно напоминание.
	type outcome struct {
		reminder Reminder
		err      error
	}

	start := make(chan struct{})
	results := make(chan outcome, 8)
	now := time.Now()

	for i := 0; i < 8; i++ {
		go func() {
			<-start

			r, err := s.Claim(ctx, now)

			results <- outcome{
				reminder: r,
				err:      err,
			}
		}()
	}

	close(start)

	successes := 0
	rejected := 0
	var claimed Reminder

	for i := 0; i < 8; i++ {
		result := <-results

		switch {
		case result.err == nil:
			successes++
			claimed = result.reminder

		case errors.Is(result.err, pgx.ErrNoRows):
			rejected++

		default:
			t.Fatal(result.err)
		}
	}

	if successes != 1 || rejected != 7 {
		t.Fatalf(
			"успешных=%d, отклонённых=%d",
			successes, rejected,
		)
	}

	if claimed.ChatID != 111 || claimed.Token == "" {
		t.Fatal("некорректное напоминание")
	}

	t.Log("Конкуренция восьми worker: OK")

	// Освобождаем захваченную запись для тестирования доставки.
	if err := s.Snooze(
		ctx, claimed, time.Now().Add(-time.Minute),
	); err != nil {
		t.Fatal(err)
	}

	deliveryError := errors.New("Telegram unavailable")

	calls := 0

	failedSend := func(_ context.Context, r Reminder) error {
		calls++

		if r.ChatID != 111 {
			t.Errorf("напоминание чужому пользователю: %d", r.ChatID)
		}

		return deliveryError
	}

	readState := func() (int, string, time.Time) {
		t.Helper()

		var attempts int
		var mode string
		var next time.Time

		err := pool.QueryRow(
			ctx,
			`SELECT attempts, next_mode, next_at
			 FROM schedule_notifications
			 WHERE user_id = 1`,
		).Scan(&attempts, &mode, &next)

		if err != nil {
			t.Fatal(err)
		}

		return attempts, mode, next
	}

	// 5. Первые две ошибки: повтор через 15 минут.
	for attempt := 1; attempt <= 2; attempt++ {
		makeDue()

		before := time.Now()

		if err := tick(ctx, s, failedSend); err != nil {
			t.Fatal(err)
		}

		attempts, mode, next := readState()

		if attempts != attempt || mode != "absolute" {
			t.Fatalf(
				"попытка %d: attempts=%d, mode=%s",
				attempt, attempts, mode,
			)
		}

		if next.Before(before.Add(14*time.Minute)) ||
			next.After(time.Now().Add(16*time.Minute)) {
			t.Fatalf("неверное время повтора: %v", next)
		}

		// Без принудительного наступления срока
		// уведомление не должно отправляться ещё раз.
		if err := tick(ctx, s, failedSend); err != nil {
			t.Fatal(err)
		}

		if calls != attempt {
			t.Fatal("преждевременная повторная отправка")
		}
	}

	t.Log("Повторные попытки через 15 минут: OK")

	// 6. Третья ошибка: перенос на следующий день.
	makeDue()

	if err := tick(ctx, s, failedSend); err != nil {
		t.Fatal(err)
	}

	attempts, mode, next := readState()

	if calls != 3 || attempts != 0 || mode != "daily" {
		t.Fatal("неверная обработка третьей ошибки")
	}

	if next.UTC().Hour() != 9 || !next.After(time.Now()) {
		t.Fatalf("неверное следующее напоминание: %v", next)
	}

	t.Log("Ограничение повторных попыток: OK")

	// 7. Успешная отправка через настоящий Run.
	makeDue()

	runCtx, stop := context.WithCancel(ctx)

	delivered := make(chan Reminder, 1)
	done := make(chan struct{})

	go func() {
		defer close(done)

		Run(runCtx, s, func(_ context.Context, r Reminder) error {
			select {
			case delivered <- r:
			default:
			}

			return nil
		})
	}()

	defer func() {
		stop()
		<-done
	}()

	var sent Reminder

	select {
	case sent = <-delivered:
	case <-time.After(5 * time.Second):
		t.Fatal("Run не отправил напоминание")
	}

	if sent.ChatID != 111 || sent.Amount != 50000 {
		t.Fatalf("неверное отправленное напоминание: %+v", sent)
	}

	// Ждём завершения записи результата в PostgreSQL.
	deadline := time.Now().Add(5 * time.Second)

	for {
		attempts, mode, next = readState()

		if attempts == 0 &&
			mode == "daily" &&
			next.UTC().Hour() == 9 &&
			next.After(time.Now()) {
			break
		}

		if time.Now().After(deadline) {
			t.Fatal("результат отправки не сохранён")
		}

		time.Sleep(10 * time.Millisecond)
	}

	stop()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("worker не завершился после отмены context")
	}

	t.Log("Успешная доставка: OK")
	t.Log("Graceful Shutdown worker: OK")

	// 8. Повторный запуск не отправляет доставленное напоминание.
	repeated := false

	err = tick(ctx, Store{Pool: pool},
		func(_ context.Context, _ Reminder) error {
			repeated = true
			return nil
		},
	)

	if err != nil || repeated {
		t.Fatal("повторная отправка раньше срока")
	}

	t.Log("Сохранение расписания между запусками: OK")

	// 9. Подтверждение фактического дохода.
	exec("UPDATE income_sources SET is_active = false WHERE id = 1")

	if err := s.Complete(ctx, sent); err != nil {
		t.Fatal(err)
	}

	if err := s.Discover(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}

	if err := pool.QueryRow(
		ctx, "SELECT count(*) FROM schedule_notifications",
	).Scan(&count); err != nil {
		t.Fatal(err)
	}

	if count != 0 {
		t.Fatal("подтверждённое напоминание осталось активным")
	}

	t.Log("Остановка напоминаний после подтверждения: OK")
}

func TestNotificationRunCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	Run(ctx, Store{}, func(context.Context, Reminder) error {
		t.Error("отправка после отмены context")
		return nil
	})
}
