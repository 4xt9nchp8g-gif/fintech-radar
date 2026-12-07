-- +goose Up
CREATE TABLE users(
    id BIGSERIAL PRIMARY KEY,
    telegram_id BIGINT UNIQUE NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE accounts(
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE, --при удалении юзера из users все его счета автоматически сотрутся.
    name TEXT NOT NULL,
    balance_cents BIGINT NOT NULL DEFAULT 0 CHECK (balance_cents >= 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

--«Обязательства» (жёсткие долги/платежи)
CREATE TABLE obligations(
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title TEXT NOT NULL,
    amount_cents BIGINT NOT NULL CHECK (amount_cents > 0),
    due_date DATE NOT NULL
);

--«Намерения потратить» (хотелки / симуляции)
CREATE TABLE spending_intents(
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    category TEXT NOT NULL,
    amount_cents BIGINT NOT NULL CHECK (amount_cents > 0),
    planned_date DATE NOT NULL
);

CREATE INDEX idx_accounts_user_id ON accounts(user_id);
CREATE INDEX idx_obligations_user_due_date ON obligations(user_id,due_date);
CREATE INDEX idx_spending_intents_user_planned_date ON spending_intents(user_id,planned_date);

-- +goose Down
DROP TABLE IF EXISTS spending_intents;
DROP TABLE IF EXISTS obligations;
DROP TABLE IF EXISTS accounts;
DROP TABLE IF EXISTS users;
