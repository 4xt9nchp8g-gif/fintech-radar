-- Создать источник дохода
-- name: CreateIncomeSource :one
INSERT INTO income_sources (
    user_id,
    title,
    amount_cents,
    next_income_date,
    frequency, anchor_day, category_id ) VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id;


-- Получить активные источники дохода пользователя
-- name: ListIncomeSources :many
SELECT *
FROM income_sources
WHERE user_id = $1
  AND is_active = TRUE
ORDER BY next_income_date ASC, id ASC;


-- Получить конкретный источник дохода пользователя
-- name: GetIncomeSourceByID :one
SELECT *
FROM income_sources
WHERE id = $1
  AND user_id = $2;


-- Заблокировать источник перед подтверждением дохода
-- name: LockIncomeSourceForUpdate :one
SELECT *
FROM income_sources
WHERE id = $1
  AND user_id = $2
FOR UPDATE;


-- Обновить настройки источника дохода
-- name: UpdateIncomeSource :one
UPDATE income_sources AS s
SET title = sqlc.arg(title),
    amount_cents = sqlc.arg(amount_cents),
    next_income_date = sqlc.arg(next_income_date),
    frequency = sqlc.arg(frequency),
    anchor_day = sqlc.narg(anchor_day)
WHERE s.id = sqlc.arg(source_id)
  AND s.user_id = sqlc.arg(user_id)
  AND s.is_active = TRUE
  AND NOT EXISTS (
      SELECT 1
      FROM income_receipts AS r
      WHERE r.source_id = s.id
        AND r.reversed_at IS NULL
        AND r.scheduled_date >= sqlc.arg(next_income_date)
  )
RETURNING s.id;


-- Деактивировать источник, сохранив историю поступлений
-- name: DeactivateIncomeSource :one
UPDATE income_sources
SET is_active = FALSE
WHERE id = $1
  AND user_id = $2
  AND is_active = TRUE
RETURNING id;


-- Записать факт получения ожидаемого дохода
-- name: CreateIncomeReceipt :one
INSERT INTO income_receipts (
    source_id,
    scheduled_date,
    transaction_id
)
VALUES ($1, $2, $3)
RETURNING id;


-- Проверить, был ли конкретный доход уже получен
-- name: GetIncomeReceipt :one
SELECT r.*
FROM income_receipts AS r
JOIN income_sources AS s
    ON r.source_id = s.id
WHERE r.source_id = $1
  AND r.scheduled_date = $2
  AND s.user_id = $3
  AND r.reversed_at IS NULL;


-- Перенести дату следующего регулярного дохода
-- name: AdvanceIncomeSource :one
UPDATE income_sources
SET next_income_date = sqlc.arg(next_date)
WHERE id = sqlc.arg(id)
  AND user_id = sqlc.arg(user_id)
  AND next_income_date = sqlc.arg(previous_date)
  AND sqlc.arg(next_date) > next_income_date
  AND is_active = TRUE
RETURNING id;

-- name: GetIncomeReceiptForReversal :one
SELECT r.*
FROM income_receipts AS r
JOIN income_sources AS s ON s.id = r.source_id
JOIN transactions AS t ON t.id = r.transaction_id
WHERE t.id = sqlc.arg(transaction_id)
  AND s.user_id = sqlc.arg(user_id)
  AND r.reversed_at IS NULL;


-- name: HasLaterActiveIncomeReceipt :one
SELECT (EXISTS (
    SELECT 1
    FROM income_receipts AS r
    WHERE r.source_id = sqlc.arg(source_id)
      AND r.scheduled_date > sqlc.arg(scheduled_date)
      AND r.reversed_at IS NULL
))::BOOLEAN;


-- name: MarkIncomeReceiptReversed :one
UPDATE income_receipts
SET reversed_at = now()
WHERE id = $1
  AND reversed_at IS NULL
RETURNING id;


-- name: RestoreIncomeSourceDate :one
UPDATE income_sources
SET next_income_date = sqlc.arg(restored_date),
    is_active = TRUE
WHERE id = sqlc.arg(source_id)
  AND user_id = sqlc.arg(user_id)
RETURNING id;

-- name: UpdateActiveIncomeCategory :one
UPDATE income_sources SET category_id = sqlc.arg(category_id)
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND is_active = TRUE
RETURNING id;
