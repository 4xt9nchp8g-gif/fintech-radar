-- +goose Up
ALTER TABLE users ADD COLUMN timezone TEXT NOT NULL DEFAULT 'Europe/Moscow';
ALTER TABLE schedule_notifications ADD COLUMN next_mode TEXT NOT NULL DEFAULT 'daily'
    CHECK (next_mode IN ('daily','absolute'));
-- Preserve existing hour snoozes and delivery retries.
UPDATE schedule_notifications SET next_mode='absolute'
WHERE (next_at AT TIME ZONE 'Europe/Moscow')::time <> TIME '09:00';

-- +goose Down
ALTER TABLE schedule_notifications DROP COLUMN next_mode;
ALTER TABLE users DROP COLUMN timezone;
