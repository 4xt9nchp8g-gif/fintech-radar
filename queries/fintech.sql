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
-- name: GetUpcomingBillsSum :one
SELECT COALESCE(SUM(amount_cents),0)::BIGINT
FROM obligations
WHERE user_id = $1 AND due_date >= $2 AND due_date < $3;


-- Получение списка обязательных платежей пользователя
-- за указанный период для расчёта финансового прогноза.
-- name: ListUpcomingObligations :many
SELECT due_date,amount_cents
FROM obligations
WHERE user_id = sqlc.arg(user_id)
  AND due_date >= sqlc.arg(from_date)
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