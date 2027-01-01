// Package notification manages durable reminders, never account balances.
package notification

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fintech-radar/internal/userclock"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var Moscow = userclock.Default

type Reminder struct {
	ID, UserID, ChatID, ObjectID   int64
	Kind, Token, Title, CategoryID string
	Amount                         int64
	Attempts                       int
	Date                           time.Time
	Timezone                       string
}

type Store struct{ Pool *pgxpool.Pool }

const reminderColumns = `n.id,n.user_id,u.telegram_id,n.object_id,n.kind,n.token,n.title,n.category_id,n.amount_cents,n.scheduled_date,n.attempts,u.timezone`

func scanReminder(row pgx.Row) (Reminder, error) {
	var r Reminder
	var date pgtype.Date
	err := row.Scan(&r.ID, &r.UserID, &r.ChatID, &r.ObjectID, &r.Kind, &r.Token, &r.Title, &r.CategoryID, &r.Amount, &date, &r.Attempts, &r.Timezone)
	r.Date = date.Time
	return r, err
}

func (r Reminder) Location() *time.Location {
	loc, _ := userclock.Load(r.Timezone)
	return userclock.OrDefault(loc)
}
func Morning(now time.Time) time.Time  { return userclock.Morning(now, Moscow) }
func Tomorrow(now time.Time) time.Time { return Morning(now).AddDate(0, 0, 1) }

func (s Store) Discover(ctx context.Context, now time.Time) error {
	// Drop stale occurrences, including manually confirmed and deleted ones.
	if _, err := s.Pool.Exec(ctx, `DELETE FROM schedule_notifications n WHERE NOT EXISTS (
        SELECT 1 FROM notification_schedules d WHERE d.user_id=n.user_id AND d.kind=n.kind
        AND d.object_id=n.object_id AND d.scheduled_date=n.scheduled_date)`); err != nil {
		return err
	}
	// An occurrence is first eligible at 09:00 the previous day.
	// Backlogged occurrences are eligible now (one reminder per occurrence/day).
	_, err := s.Pool.Exec(ctx, `INSERT INTO schedule_notifications(user_id,kind,object_id,scheduled_date,next_at)
        SELECT d.user_id,d.kind,d.object_id,d.scheduled_date,
               GREATEST(((d.scheduled_date - 1) + TIME '09:00') AT TIME ZONE u.timezone, ((($1::timestamptz AT TIME ZONE u.timezone)::date + TIME '09:00') AT TIME ZONE u.timezone))
        FROM notification_schedules d JOIN users u ON u.id=d.user_id
        WHERE u.notifications_enabled AND u.telegram_id>0
        AND d.scheduled_date <= ($1::timestamptz AT TIME ZONE u.timezone)::date + 1
        ON CONFLICT (user_id,kind,object_id,scheduled_date) DO NOTHING`, now)
	return err
}

func (s Store) Claim(ctx context.Context, now time.Time) (Reminder, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return Reminder{}, err
	}
	// One atomic claim, even with multiple workers. The lease expires after a
	// crash; no database lock is kept during Telegram network I/O.
	return scanReminder(s.Pool.QueryRow(ctx, `WITH picked AS (
        SELECT n.id,d.title,d.amount_cents,d.category_id
        FROM schedule_notifications n JOIN notification_schedules d
        ON d.user_id=n.user_id AND d.kind=n.kind AND d.object_id=n.object_id AND d.scheduled_date=n.scheduled_date
        JOIN users u ON u.id=n.user_id
        WHERE u.notifications_enabled AND n.next_at <= $1 AND n.lease_until <= $1
        AND (n.next_mode='absolute' OR ($1::timestamptz AT TIME ZONE u.timezone)::time >= TIME '09:00' OR (n.next_at AT TIME ZONE u.timezone)::date >= ($1::timestamptz AT TIME ZONE u.timezone)::date)
        ORDER BY n.next_at,n.id LIMIT 1 FOR UPDATE OF n SKIP LOCKED
    ), claimed AS (
        UPDATE schedule_notifications n SET token=$2,lease_until=$1::timestamptz + interval '5 minutes',
            title=p.title,amount_cents=p.amount_cents,category_id=p.category_id,attempts=n.attempts+1
        FROM picked p WHERE n.id=p.id RETURNING n.*
    ) SELECT `+reminderColumns+` FROM claimed n JOIN users u ON u.id=n.user_id`, now, hex.EncodeToString(b[:])))
}

func (s Store) Current(ctx context.Context, id, chatID int64, token string) (Reminder, error) {
	return scanReminder(s.Pool.QueryRow(ctx, `SELECT `+reminderColumns+`
        FROM schedule_notifications n JOIN users u ON u.id=n.user_id
        JOIN notification_schedules d ON d.user_id=n.user_id AND d.kind=n.kind AND d.object_id=n.object_id
        AND d.scheduled_date=n.scheduled_date AND d.title=n.title AND d.amount_cents=n.amount_cents AND d.category_id=n.category_id
        WHERE n.id=$1 AND u.telegram_id=$2 AND n.token=$3 AND u.notifications_enabled`, id, chatID, token))
}

func (s Store) Finish(ctx context.Context, r Reminder, next time.Time, success bool) error {
	// Token compare-and-set: do not overwrite a snooze that arrived during Send.
	_, err := s.Pool.Exec(ctx, `UPDATE schedule_notifications n SET
        next_at=CASE WHEN $4 THEN (($5::text::date+TIME '09:00') AT TIME ZONE u.timezone) ELSE $3::timestamptz END,
        next_mode=CASE WHEN $4 THEN 'daily' ELSE 'absolute' END, lease_until='-infinity',
        attempts=CASE WHEN $4 THEN 0 ELSE attempts END FROM users u
        WHERE u.id=n.user_id AND n.id=$1 AND n.token=$2 AND n.lease_until <> '-infinity'`, r.ID, r.Token, next, success, next.In(r.Location()).Format(time.DateOnly))
	return err
}

func (s Store) Snooze(ctx context.Context, r Reminder, next time.Time, daily ...bool) error {
	isDaily := len(daily) > 0 && daily[0]
	tag, err := s.Pool.Exec(ctx, `UPDATE schedule_notifications n SET
        next_at=CASE WHEN $4 THEN (($5::text::date+TIME '09:00') AT TIME ZONE u.timezone) ELSE $3::timestamptz END,
        next_mode=CASE WHEN $4 THEN 'daily' ELSE 'absolute' END, lease_until='-infinity',token='',attempts=0
        FROM users u WHERE u.id=n.user_id AND n.id=$1 AND n.token=$2`, r.ID, r.Token, next, isDaily, next.In(r.Location()).Format(time.DateOnly))
	if err == nil && tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return err
}

// Best effort cleanup after a committed transaction; the live schedule join
// also blocks stale callbacks even if this delete fails.
func (s Store) Complete(ctx context.Context, r Reminder) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM schedule_notifications WHERE id=$1 AND token=$2`, r.ID, r.Token)
	return err
}

func (s Store) Enabled(ctx context.Context, chatID int64) (bool, error) {
	var enabled bool
	err := s.Pool.QueryRow(ctx, `SELECT notifications_enabled FROM users WHERE telegram_id=$1`, chatID).Scan(&enabled)
	return enabled, err
}
func (s Store) SetEnabled(ctx context.Context, chatID int64, enabled bool) error {
	tag, err := s.Pool.Exec(ctx, `UPDATE users SET notifications_enabled=$2 WHERE telegram_id=$1`, chatID, enabled)
	if err == nil && tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return err
}

// Run executes immediately and then once per minute, with bounded work per tick.
// send must return an error unless Telegram acknowledged delivery.
func Run(ctx context.Context, s Store, send func(context.Context, Reminder) error) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if err := tick(ctx, s, send); err != nil && ctx.Err() == nil {
			log.Printf("notifications: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func tick(ctx context.Context, s Store, send func(context.Context, Reminder) error) error {
	dbCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	err := s.Discover(dbCtx, time.Now())
	cancel()
	if err != nil {
		return fmt.Errorf("discover: %w", err)
	}
	for i := 0; i < 30 && ctx.Err() == nil; i++ {
		dbCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		r, err := s.Claim(dbCtx, time.Now())
		cancel()
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("claim: %w", err)
		}
		// Recheck immediately before sending, to minimize the manual-payment race.
		dbCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
		_, err = s.Current(dbCtx, r.ID, r.ChatID, r.Token)
		cancel()
		if err == nil {
			err = send(ctx, r)
		}
		next := userclock.Tomorrow(time.Now(), r.Location())
		if err != nil {
			if r.Attempts < 3 {
				next = time.Now().Add(15 * time.Minute)
			}
			log.Printf("notification %d: delivery not confirmed", r.ID)
		}
		dbCtx, cancel = context.WithTimeout(ctx, 5*time.Second)
		finishErr := s.Finish(dbCtx, r, next, err == nil || r.Attempts >= 3)
		cancel()
		if finishErr != nil {
			return fmt.Errorf("finish: %w", finishErr)
		}
	}
	return nil
}
