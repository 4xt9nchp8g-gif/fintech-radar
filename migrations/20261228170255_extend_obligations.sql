-- +goose Up
ALTER TABLE obligations
    ADD COLUMN is_recurring BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN anchor_day SMALLINT,
    ADD COLUMN paid_at TIMESTAMPTZ,
    ADD COLUMN paid_transaction_id BIGINT UNIQUE
        REFERENCES transactions(id) ON DELETE RESTRICT,

    ADD CONSTRAINT obligations_recurring_check CHECK (
        (
            is_recurring = TRUE
            AND anchor_day IS NOT NULL
            AND anchor_day BETWEEN 1 AND 31
        )
        OR
        (
            is_recurring = FALSE
            AND anchor_day IS NULL
        )
    ),

    ADD CONSTRAINT obligations_payment_check CHECK (
        (paid_at IS NULL AND paid_transaction_id IS NULL)
        OR
        (paid_at IS NOT NULL AND paid_transaction_id IS NOT NULL)
    );

-- +goose Down
ALTER TABLE obligations
    DROP CONSTRAINT obligations_payment_check,
    DROP CONSTRAINT obligations_recurring_check,
    DROP COLUMN paid_transaction_id,
    DROP COLUMN paid_at,
    DROP COLUMN anchor_day,
    DROP COLUMN is_recurring;