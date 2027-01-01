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

func TestNotificationMorning(t *testing.T) {
	now := time.Date(2026, 12, 31, 22, 10, 0, 0, time.UTC)
	if got := Morning(now).Format(time.RFC3339); got != "2027-01-01T09:00:00+03:00" {
		t.Fatal(got)
	}
	if got := Tomorrow(now).Format(time.RFC3339); got != "2027-01-02T09:00:00+03:00" {
		t.Fatal(got)
	}
}

// Explicit opt-in; creates only a temporary isolated schema, never touches live
// users or transactions. Uses the real migration and real PostgreSQL locking.
func TestNotificationStorePostgres(t *testing.T) {
	dsn := os.Getenv("NOTIFICATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set NOTIFICATION_TEST_DATABASE_URL for PostgreSQL integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := fmt.Sprintf("notification_test_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	defer func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.Exec(c, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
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
	exec(`CREATE TABLE users(id BIGINT PRIMARY KEY,telegram_id BIGINT UNIQUE NOT NULL);
    CREATE TABLE income_sources(id BIGINT PRIMARY KEY,user_id BIGINT NOT NULL,title TEXT,amount_cents BIGINT,category_id TEXT,next_income_date DATE,is_active BOOLEAN);
    CREATE TABLE obligations(id BIGINT PRIMARY KEY,user_id BIGINT NOT NULL,title TEXT,amount_cents BIGINT,category_id TEXT,due_date DATE,paid_at TIMESTAMPTZ);`)
	raw, err := os.ReadFile("../../migrations/20261230204500_notifications.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(strings.Split(string(raw), "-- +goose Down")[0])
	raw, err = os.ReadFile("../../migrations/20261231004500_user_timezones.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(strings.Split(string(raw), "-- +goose Down")[0])
	exec(`INSERT INTO users(id,telegram_id) VALUES(1,111),(2,222);
          UPDATE users SET notifications_enabled=false WHERE id=2;
          INSERT INTO income_sources VALUES(1,1,'Доход',50000,'salary','2026-12-31',true),(2,2,'Другой',100,'salary','2026-12-31',true);
          INSERT INTO obligations VALUES(1,1,'Подписка',1000,'subscriptions','2026-12-30',NULL);`)
	s := Store{Pool: pool}
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, Moscow)
	if err := s.Discover(ctx, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ctx, now.Add(-time.Minute)); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("before 09:00: %v", err)
	}
	if err := s.Discover(ctx, now); err != nil {
		t.Fatal(err)
	}
	r, err := s.Claim(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Claim(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID == other.ID || r.ChatID != 111 || other.ChatID != 111 {
		t.Fatal("duplicate/disabled user claimed")
	}
	if _, err := s.Claim(ctx, now); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("duplicate claim: %v", err)
	}
	if _, err := s.Current(ctx, r.ID, 222, r.Token); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("foreign user accepted")
	}
	if _, err := s.Current(ctx, r.ID, 111, r.Token); err != nil {
		t.Fatal(err)
	}
	if err := s.Snooze(ctx, r, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(ctx, r, Tomorrow(now), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Current(ctx, r.ID, 111, r.Token); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("snoozed token accepted")
	}
	if err := s.Finish(ctx, other, Tomorrow(now), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ctx, now.Add(59*time.Minute)); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("too early")
	}
	again, err := s.Claim(ctx, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != r.ID || again.Token == r.Token {
		t.Fatal("retry not rotated")
	}
	// Lease recovers after crash.
	recovered, err := s.Claim(ctx, now.Add(time.Hour+6*time.Minute))
	if err != nil || recovered.ID != r.ID {
		t.Fatalf("lease recovery: %v", err)
	}
	if err := s.Finish(ctx, recovered, Tomorrow(now), true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ctx, now.Add(2*time.Hour)); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("same-day duplicate")
	}
	// Mark one schedule paid/received without going through the notification.
	if r.Kind == "income" {
		exec("UPDATE income_sources SET is_active=false WHERE id=1")
	} else {
		exec("UPDATE obligations SET paid_at=now() WHERE id=1")
	}
	if _, err := s.Current(ctx, recovered.ID, 111, recovered.Token); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("manual confirmation not recognized")
	}
	if err := s.Discover(ctx, Tomorrow(now)); err != nil {
		t.Fatal(err)
	}
	remaining, err := s.Claim(ctx, Tomorrow(now))
	if err != nil || remaining.ID != other.ID {
		t.Fatalf("daily repeat: %v", err)
	}
	if err := s.SetEnabled(ctx, 111, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Current(ctx, remaining.ID, 111, remaining.Token); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("disabled user accepted")
	}
	// An explicitly chosen zone changes the time, not the scheduled DATE.
	exec("INSERT INTO users(id,telegram_id) VALUES(3,333)")
	if err := s.SetTimezone(ctx, 333, "Asia/Yekaterinburg"); err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO income_sources VALUES(3,3,'Timezone test',100,'salary','2027-01-03',true)")
	t0 := time.Date(2027, 1, 2, 4, 0, 0, 0, time.UTC)
	if err := s.Discover(ctx, t0.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ctx, t0.Add(-time.Minute)); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("before local 09:00: %v", err)
	}
	if err := s.SetTimezone(ctx, 333, "Europe/Moscow"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Claim(ctx, t0); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("before new 09:00: %v", err)
	}
	r3, err := s.Claim(ctx, t0.Add(2*time.Hour))
	if err != nil || r3.ChatID != 333 || r3.Timezone != "Europe/Moscow" || r3.Date.Format(time.DateOnly) != "2027-01-03" {
		t.Fatalf("timezone claim: %+v %v", r3, err)
	}
	snooze := t0.Add(3 * time.Hour)
	if err := s.Snooze(ctx, r3, snooze); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTimezone(ctx, 333, "Asia/Yekaterinburg"); err != nil {
		t.Fatal(err)
	}
	var next time.Time
	if err := pool.QueryRow(ctx, "SELECT next_at FROM schedule_notifications WHERE id=$1", r3.ID).Scan(&next); err != nil || !next.Equal(snooze) {
		t.Fatalf("absolute snooze moved: %v %v", next, err)
	}

}
