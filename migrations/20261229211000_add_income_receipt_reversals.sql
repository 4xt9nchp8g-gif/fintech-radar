-- +goose Up

ALTER TABLE income_receipts
ADD COLUMN reversed_at TIMESTAMPTZ;

ALTER TABLE income_receipts
DROP CONSTRAINT income_receipts_source_id_scheduled_date_key;

CREATE UNIQUE INDEX idx_income_receipts_active_unique
ON income_receipts (source_id, scheduled_date)
WHERE reversed_at IS NULL;


-- +goose Down

DROP INDEX idx_income_receipts_active_unique;

ALTER TABLE income_receipts
ADD CONSTRAINT income_receipts_source_id_scheduled_date_key
UNIQUE (source_id, scheduled_date);

ALTER TABLE income_receipts
DROP COLUMN reversed_at;
