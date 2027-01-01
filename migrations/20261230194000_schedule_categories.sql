-- +goose Up
ALTER TABLE obligations ADD COLUMN category_id TEXT NOT NULL DEFAULT '';
ALTER TABLE income_sources ADD COLUMN category_id TEXT NOT NULL DEFAULT '';
ALTER TABLE transactions ADD COLUMN category_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE transactions DROP COLUMN category_id;
ALTER TABLE income_sources DROP COLUMN category_id;
ALTER TABLE obligations DROP COLUMN category_id;
