-- +goose Up
ALTER TABLE users ADD COLUMN notifications_enabled BOOLEAN NOT NULL DEFAULT TRUE;

CREATE TABLE schedule_notifications (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('income','expense')),
    object_id BIGINT NOT NULL,
    scheduled_date DATE NOT NULL,
    next_at TIMESTAMPTZ NOT NULL,
    lease_until TIMESTAMPTZ NOT NULL DEFAULT '-infinity',
    token TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    amount_cents BIGINT NOT NULL DEFAULT 0,
    category_id TEXT NOT NULL DEFAULT '',
    attempts INTEGER NOT NULL DEFAULT 0,
    UNIQUE (user_id, kind, object_id, scheduled_date)
);
CREATE INDEX schedule_notifications_ready_idx ON schedule_notifications(next_at, id);

-- Only live schedules are candidates; paid/deactivated/changed dates disappear.
CREATE VIEW notification_schedules AS
SELECT user_id, 'income'::TEXT AS kind, id AS object_id,
       next_income_date AS scheduled_date, title, amount_cents, category_id
FROM income_sources WHERE is_active
UNION ALL
SELECT user_id, 'expense'::TEXT, id, due_date, title, amount_cents, category_id
FROM obligations WHERE paid_at IS NULL;

-- +goose Down
DROP VIEW notification_schedules;
DROP TABLE schedule_notifications;
ALTER TABLE users DROP COLUMN notifications_enabled;
