-- +goose Up

ALTER TABLE transactions
ADD COLUMN reverses_transaction_id BIGINT
REFERENCES transactions(id) ON DELETE RESTRICT;

ALTER TABLE transactions
ADD CONSTRAINT transactions_reversal_unique
UNIQUE (reverses_transaction_id);

ALTER TABLE transactions
ADD CONSTRAINT transactions_reversal_self_check
CHECK (reverses_transaction_id <> id);


-- +goose Down

ALTER TABLE transactions
DROP COLUMN reverses_transaction_id;
