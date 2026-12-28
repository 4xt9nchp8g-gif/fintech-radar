-- +goose Up

-- Добавляем настройки ожидаемого дохода.
ALTER TABLE users
ADD COLUMN next_income_date DATE,
ADD COLUMN next_income_cents BIGINT CHECK (next_income_cents > 0);

-- Дата и сумма дохода должны быть заполнены одновременно.
ALTER TABLE users
ADD CONSTRAINT chk_income_settings
CHECK (
    (next_income_date IS NULL AND next_income_cents IS NULL)
    OR
    (next_income_date IS NOT NULL AND next_income_cents IS NOT NULL)
);

-- +goose Down

ALTER TABLE users
DROP CONSTRAINT chk_income_settings;

ALTER TABLE users
DROP COLUMN next_income_date,
DROP COLUMN next_income_cents;