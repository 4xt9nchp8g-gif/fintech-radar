-- +goose Up
CREATE TABLE transactions (
    id BIGSERIAL PRIMARY KEY,
    operation_id UUID UNIQUE NOT NULL,

    account_id BIGINT NOT NULL
        REFERENCES accounts(id) ON DELETE RESTRICT,

    type TEXT NOT NULL
        CHECK (type IN ('income', 'expense')),

    amount_cents BIGINT NOT NULL
        CHECK (amount_cents > 0),

    category TEXT NOT NULL,
    description TEXT,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_transactions_account_created_at
ON transactions(account_id, created_at);

-- +goose Down
DROP TABLE transactions;