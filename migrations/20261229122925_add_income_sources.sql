-- +goose Up

CREATE TABLE income_sources (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL
        REFERENCES users(id) ON DELETE CASCADE,

    title TEXT NOT NULL,

    amount_cents BIGINT NOT NULL
        CHECK (amount_cents > 0),

    next_income_date DATE NOT NULL,

    frequency TEXT NOT NULL
        CHECK (frequency IN (
            'once',
            'weekly',
            'biweekly',
            'monthly'
        )),

    anchor_day SMALLINT,

    is_active BOOLEAN NOT NULL DEFAULT TRUE,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT income_sources_anchor_check CHECK (
        (
            frequency = 'monthly'
            AND anchor_day IS NOT NULL
            AND anchor_day BETWEEN 1 AND 31
        )
        OR (
            frequency <> 'monthly'
            AND anchor_day IS NULL
        )
    )
);

CREATE INDEX idx_income_sources_user_date
ON income_sources(user_id, next_income_date)
WHERE is_active = TRUE;


CREATE TABLE income_receipts (
    id BIGSERIAL PRIMARY KEY,

    source_id BIGINT NOT NULL
        REFERENCES income_sources(id) ON DELETE CASCADE,

    scheduled_date DATE NOT NULL,

    transaction_id BIGINT NOT NULL UNIQUE
        REFERENCES transactions(id) ON DELETE RESTRICT,

    received_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (source_id, scheduled_date)
);


-- Переносим существующие настройки дохода.
INSERT INTO income_sources (
    user_id,
    title,
    amount_cents,
    next_income_date,
    frequency
)
SELECT
    id,
    'Основной доход',
    next_income_cents,
    next_income_date,
    'once'
FROM users
WHERE next_income_date IS NOT NULL
  AND next_income_cents > 0;


-- +goose Down

DROP TABLE income_receipts;
DROP TABLE income_sources;