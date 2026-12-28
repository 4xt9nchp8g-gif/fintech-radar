-- +goose Up
-- Добавляем признак основного счёта.
ALTER TABLE accounts
ADD COLUMN is_default BOOLEAN NOT NULL DEFAULT FALSE;


-- Назначаем первый существующий счёт каждого
-- пользователя основным.
UPDATE accounts
SET is_default = TRUE
WHERE id IN (
    SELECT MIN(id)
    FROM accounts
    GROUP BY user_id
);
 -- Разрешаем только один основной счёт на пользователя.
CREATE UNIQUE INDEX idx_accounts_default_user
ON accounts(user_id)
WHERE is_default = TRUE;

-- +goose Down
DROP INDEX idx_accounts_default_user;

ALTER TABLE accounts
DROP COLUMN is_default;