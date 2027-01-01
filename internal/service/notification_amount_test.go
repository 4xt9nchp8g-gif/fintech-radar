package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fintech-radar/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// The opt-in integration test exercises the real transaction service and schema,
// including actual amounts, recurrence, stale snapshots and retries.
func TestNotificationActualAmountsPostgres(t *testing.T) {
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
	schema := fmt.Sprintf("notification_amounts_%d", time.Now().UnixNano())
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
	// Never touch the actual application's Redis cache from the isolated test.
	// Invalidation errors are logged by the service, not part of SQL commit.
	rdb := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 100 * time.Millisecond})
	defer rdb.Close()
	paths, err := filepath.Glob("../../migrations/*.sql")
	if err != nil || len(paths) == 0 {
		t.Fatal("migrations missing", err)
	}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = pool.Exec(ctx, strings.Split(string(raw), "-- +goose Down")[0]); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	id, err := RegisterUser(ctx, pool, 12345)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE accounts SET balance_cents=100000 WHERE user_id=$1", id)
	var sourceID, obID int64
	err = pool.QueryRow(ctx, `INSERT INTO income_sources(user_id,title,amount_cents,next_income_date,frequency,anchor_day,category_id)
         VALUES($1,'Salary',50000,'2026-12-30','monthly',30,'salary') RETURNING id`, id).Scan(&sourceID)
	if err != nil {
		t.Fatal(err)
	}
	err = pool.QueryRow(ctx, `INSERT INTO obligations(user_id,title,amount_cents,due_date,is_recurring,anchor_day,category_id)
         VALUES($1,'Rent',30000,'2026-12-30',true,30,'subscriptions') RETURNING id`, id).Scan(&obID)
	if err != nil {
		t.Fatal(err)
	}
	q := storage.New(pool)
	src, err := q.GetIncomeSourceByID(ctx, storage.GetIncomeSourceByIDParams{ID: sourceID, UserID: id})
	if err != nil {
		t.Fatal(err)
	}
	ob, err := q.GetObligationByID(ctx, storage.GetObligationByIDParams{ID: obID, UserID: id})
	if err != nil {
		t.Fatal(err)
	}
	uuid := func(n byte) pgtype.UUID { var b [16]byte; b[15] = n; return pgtype.UUID{Bytes: b, Valid: true} }
	actualIncome, err := ReceiveIncomeActual(ctx, pool, rdb, id, sourceID, src.NextIncomeDate.Time, uuid(1), src, 47000)
	if err != nil || actualIncome.AmountCents != 47000 || actualIncome.BalanceAfter != 147000 {
		t.Fatalf("actual income: %+v %v", actualIncome, err)
	}
	retry, err := ReceiveIncomeActual(ctx, pool, rdb, id, sourceID, src.NextIncomeDate.Time, uuid(2), src, 47000)
	if err != nil || !retry.AlreadyApplied {
		t.Fatalf("income replay: %+v %v", retry, err)
	}
	stale := ob
	stale.AmountCents++
	if _, err := PayObligationActual(ctx, pool, rdb, id, obID, uuid(3), stale, 25000); err != ErrObligationStale {
		t.Fatalf("stale snapshot: %v", err)
	}
	actualExpense, err := PayObligationActual(ctx, pool, rdb, id, obID, uuid(4), ob, 25000)
	if err != nil || actualExpense.AmountCents != 25000 || actualExpense.BalanceAfter != 122000 {
		t.Fatalf("actual payment: %+v %v", actualExpense, err)
	}
	retry, err = PayObligationActual(ctx, pool, rdb, id, obID, uuid(5), ob, 25000)
	if err != nil || !retry.AlreadyApplied {
		t.Fatalf("payment replay: %+v %v", retry, err)
	}
	src, err = q.GetIncomeSourceByID(ctx, storage.GetIncomeSourceByIDParams{ID: sourceID, UserID: id})
	if err != nil || src.AmountCents != 50000 || src.NextIncomeDate.Time.Format(time.DateOnly) != "2027-01-30" {
		t.Fatalf("next income: %+v %v", src, err)
	}
	var nextAmount int64
	err = pool.QueryRow(ctx, "SELECT amount_cents FROM obligations WHERE user_id=$1 AND id<>$2 AND paid_at IS NULL", id, obID).Scan(&nextAmount)
	if err != nil || nextAmount != 30000 {
		t.Fatalf("next obligation: %d %v", nextAmount, err)
	}
	var count, balance int64
	if err = pool.QueryRow(ctx, "SELECT count(*) FROM transactions").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, "SELECT balance_cents FROM accounts WHERE user_id=$1", id).Scan(&balance); err != nil {
		t.Fatal(err)
	}
	if count != 2 || balance != 122000 {
		t.Fatalf("transactions=%d balance=%d", count, balance)
	}
}
