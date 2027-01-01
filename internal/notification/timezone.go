package notification

import (
	"context"
	"errors"
	"fintech-radar/internal/userclock"
)

func (s Store) Timezone(ctx context.Context, chatID int64) (string, error) {
	var name string
	err := s.Pool.QueryRow(ctx, "SELECT timezone FROM users WHERE telegram_id=$1", chatID).Scan(&name)
	return name, err
}

// SetTimezone changes only notification timing. DATE labels and amounts stay put.
func (s Store) SetTimezone(ctx context.Context, chatID int64, name string) error {
	if _, err := userclock.Load(name); err != nil {
		return err
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id int64
	var old string
	if err = tx.QueryRow(ctx, "SELECT id,timezone FROM users WHERE telegram_id=$1 FOR UPDATE", chatID).Scan(&id, &old); err != nil {
		return err
	}
	var known bool
	if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM pg_timezone_names WHERE name=$1)", name).Scan(&known); err != nil {
		return err
	}
	if !known {
		return errors.New("unknown PostgreSQL timezone")
	}
	if old != name {
		if _, err = tx.Exec(ctx, "UPDATE users SET timezone=$2 WHERE id=$1", id, name); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE schedule_notifications
            SET next_at=(((next_at AT TIME ZONE $2::text)::date + TIME '09:00') AT TIME ZONE $3::text)
            WHERE user_id=$1 AND next_mode='daily'`, id, old, name); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
