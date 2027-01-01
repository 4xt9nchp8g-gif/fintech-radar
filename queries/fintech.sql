--сохраняем пользователя
-- name: CreateUser :one
INSERT INTO users(telegram_id)
VALUES ($1)
RETURNING id;


--получаем конкртеный счет конкретного владельца
-- name: GetAccountBalance :one
SELECT balance_cents
FROM accounts
WHERE id = $1 AND user_id = $2;


--записать обязатальный будущий платеж пользователя
-- name: CreateObligation :one
INSERT INTO obligations(user_id,title,amount_cents,due_date)
VALUES ($1,$2,$3,$4)
RETURNING id;


--выбрать запланированные траты пользователя по дату включительно
-- name: ListSpendingIntentsUntil :many
SELECT id, category, amount_cents, planned_date
FROM spending_intents
WHERE user_id = $1 AND planned_date <= $2;


--списание средств с счета пользователя
-- name: DebitAccount :one
UPDATE accounts
SET balance_cents = balance_cents - $3, updated_at = now()
WHERE id = $1 AND user_id = $2 AND balance_cents >= $3 AND $3 > 0
RETURNING balance_cents;


--зачисление средств на счет пользователя
-- name: CreditAccount :one
UPDATE accounts
SET balance_cents = balance_cents + $3, updated_at = now()
WHERE id = $1 AND user_id = $2 AND $3 > 0
RETURNING balance_cents;


--выбрать аккануты для блокировки
-- name: LockAccountForUpdate :one
SELECT * FROM accounts
WHERE id = $1 AND user_id = $2
FOR UPDATE;


--берем общий баланс пользователя
-- name: GetUserTotalBalance :one
SELECT COALESCE(SUM(balance_cents), 0)::BIGINT
FROM accounts
WHERE user_id = $1;


--считаем обязательные расходы пользователя до зарплаты
-- учитываем и просроченные неоплаченные платежи.
-- name: GetUpcomingBillsSum :one
SELECT COALESCE(SUM(amount_cents),0)::BIGINT
FROM obligations
WHERE user_id = sqlc.arg(user_id)
  AND paid_at IS NULL
  AND due_date < sqlc.arg(to_date);


-- Получение списка обязательных платежей пользователя
-- за указанный период для расчёта финансового прогноза.
-- Включаем неоплаченные просроченные платежи.
-- name: ListUpcomingObligations :many
SELECT due_date,amount_cents
FROM obligations
WHERE user_id = sqlc.arg(user_id)
  AND paid_at IS NULL
  AND due_date < sqlc.arg(to_date)
ORDER BY due_date;


-- Создаём пользователя при первой регистрации.
-- name: CreateUserIfNotExists :exec
INSERT INTO users(telegram_id)
VALUES ($1)
ON CONFLICT (telegram_id) DO NOTHING;


-- Получение юзера по айди в телеграмме
-- name: GetUserIDByTelegramID :one
SELECT id
FROM users
WHERE telegram_id = $1;


--создаем основной счет юзера
-- name: CreateDefaultAccount :exec
INSERT INTO accounts(user_id,name,is_default)
VALUES ($1,'Основной', TRUE)
ON CONFLICT (user_id)
WHERE is_default = TRUE
DO NOTHING;


--обновляем дату и сумму зарплаты конкретного пользователя
-- name: SetIncomeSettings :exec
UPDATE users
SET next_income_date = $2,
    next_income_cents = $3
WHERE id = $1;


--Получаем настройки ожидаеомго дохода пользователя
-- name: GetIncomeSettings :one
SELECT next_income_date,next_income_cents
FROM users
WHERE id = $1;


-- Сохраняем домашнюю геопозицию пользователя.
-- name: SetHomeLocation :exec
UPDATE users
SET home_latitude = $2,
    home_longitude = $3
WHERE id = $1;


-- Получаем домашнюю геопозицию пользователя.
-- name: GetHomeLocation :one
SELECT home_latitude, home_longitude
FROM users
WHERE id = $1;


-- Удаляем сохранённую домашнюю геопозицию.
-- name: DeleteHomeLocation :exec
UPDATE users
SET home_latitude = NULL,
    home_longitude = NULL
WHERE id = $1;


-- Получить основной счёт пользователя
-- name: GetDefaultAccount :one
SELECT id, name, balance_cents
FROM accounts
WHERE user_id = $1 AND is_default = TRUE;


-- Записать финансовую операцию
-- name: CreateTransaction :one
INSERT INTO transactions(operation_id,account_id,type,amount_cents,category,description)
VALUES ($1,$2,$3,$4,$5,$6)
ON CONFLICT (operation_id) DO NOTHING
RETURNING id;


-- Получить историю операций пользователя
-- name: ListUserTransactions :many
SELECT t.id,
       t.type,
       t.amount_cents,
       t.category,
       t.description,
       t.created_at
FROM transactions AS t
JOIN accounts AS a ON t.account_id = a.id
WHERE a.user_id = $1
ORDER BY t.created_at DESC, t.id DESC
LIMIT 20;


-- Получить ранее выполненную операцию пользователя
-- name: GetTransactionByOperationID :one
SELECT t.*
FROM transactions AS t
JOIN accounts AS a ON t.account_id = a.id
WHERE t.operation_id = $1 AND a.user_id = $2;


-- Создать разовый или ежемесячный платёж
-- name: CreateScheduledObligation :one
INSERT INTO obligations(
    user_id,
    title,
    amount_cents,
    due_date,
    is_recurring, anchor_day, category_id ) VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id;


-- Получить список неоплаченных обязательств пользователя
-- name: ListUnpaidObligations :many
SELECT *
FROM obligations
WHERE user_id = $1 AND paid_at IS NULL
ORDER BY due_date ASC, id ASC;


-- Получить конкретное обязательство пользователя
-- name: GetObligationByID :one
SELECT *
FROM obligations
WHERE id = $1 AND user_id = $2;


-- Заблокировать обязательство перед оплатой
-- name: LockObligationForUpdate :one
SELECT *
FROM obligations
WHERE id = $1 AND user_id = $2
FOR UPDATE;


-- Отметить обязательство оплаченным
-- name: MarkObligationPaid :one
UPDATE obligations
SET paid_at = now(),
    paid_transaction_id = $3
WHERE id = $1
  AND user_id = $2
  AND paid_at IS NULL
RETURNING id;


-- Удалить неоплаченное обязательство
-- name: DeleteUnpaidObligation :one
DELETE FROM obligations
WHERE id = $1
  AND user_id = $2
  AND paid_at IS NULL
RETURNING id;

-- name: CountUserTransactions :one
SELECT COUNT(*)::BIGINT
FROM transactions AS t
JOIN accounts AS a ON t.account_id = a.id
WHERE a.user_id = $1
  AND t.reverses_transaction_id IS NULL;


-- name: ListUserTransactionsPage :many
SELECT
    t.id,
    t.account_id,
    t.type,
    t.amount_cents,
    t.category, t.description, t.created_at, t.reverses_transaction_id, t.category_id,

    (r.id IS NOT NULL)::BOOLEAN AS is_reversed,

    (
        EXISTS (
            SELECT 1
            FROM obligations AS o
            WHERE o.paid_transaction_id = t.id
        )
        OR EXISTS (
            SELECT 1
            FROM income_receipts AS ir
            WHERE ir.transaction_id = t.id
        )
    )::BOOLEAN AS is_linked,

    COALESCE(r.amount_cents, 0)::BIGINT AS reversal_amount_cents,
    COALESCE(r.type, '')::TEXT AS reversal_type

FROM transactions AS t

JOIN accounts AS a
    ON t.account_id = a.id

LEFT JOIN transactions AS r
    ON r.reverses_transaction_id = t.id

WHERE a.user_id = sqlc.arg(user_id)
  AND t.reverses_transaction_id IS NULL

ORDER BY t.created_at DESC, t.id DESC

LIMIT sqlc.arg(page_size)::INTEGER
OFFSET sqlc.arg(page_offset)::INTEGER;

-- Заблокировать исходную операцию перед отменой.
-- name: LockTransactionForReversal :one
SELECT t.*
FROM transactions AS t
JOIN accounts AS a ON t.account_id = a.id
WHERE t.id = sqlc.arg(transaction_id)
  AND a.user_id = sqlc.arg(user_id)
FOR UPDATE OF t;


-- Проверить, отменялась ли операция ранее.
-- name: GetTransactionReversal :one
SELECT r.id
FROM transactions AS r
JOIN transactions AS original
    ON r.reverses_transaction_id = original.id
WHERE original.id = $1;


-- Проверить связь с обязательством или источником дохода.
-- name: IsLinkedFinancialTransaction :one
SELECT (
    EXISTS (
        SELECT 1
        FROM obligations AS o
        WHERE o.paid_transaction_id = t.id
    )
    OR EXISTS (
        SELECT 1
        FROM income_receipts AS ir
        WHERE ir.transaction_id = t.id
    )
)::BOOLEAN AS is_linked
FROM transactions AS t
WHERE t.id = $1;


-- Связать компенсирующую операцию с исходной.
-- name: LinkTransactionReversal :one
UPDATE transactions AS r
SET reverses_transaction_id = original.id
FROM transactions AS original
WHERE r.id = sqlc.arg(reversal_id)
  AND original.id = sqlc.arg(original_id)
  AND r.reverses_transaction_id IS NULL
RETURNING r.id;


-- name: GetPaidObligationForReversal :one
SELECT o.*
FROM obligations AS o
JOIN transactions AS t ON t.id = o.paid_transaction_id
WHERE t.id = sqlc.arg(transaction_id)
  AND o.user_id = sqlc.arg(user_id)
  AND o.paid_at IS NOT NULL
FOR UPDATE OF o;


-- name: ReopenPaidObligation :one
UPDATE obligations
SET paid_at = NULL,
    paid_transaction_id = NULL,
    is_recurring = FALSE,
    anchor_day = NULL
WHERE id = sqlc.arg(id)
  AND user_id = sqlc.arg(user_id)
  AND paid_at IS NOT NULL
RETURNING id;

-- name: SetTransactionCategoryID :exec
UPDATE transactions SET category_id = sqlc.arg(category_id)
WHERE id = sqlc.arg(id);

-- name: UpdateUnpaidObligationCategory :one
UPDATE obligations SET category_id = sqlc.arg(category_id)
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND paid_at IS NULL
RETURNING id;
