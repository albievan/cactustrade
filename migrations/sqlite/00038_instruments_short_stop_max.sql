-- +goose Up
-- R96 (96.6, D87-D94): crypto. Split into 00033-00040 because every migration from 00017 on
-- holds one statement (MariaDB commits each DDL statement implicitly; TestMigrationOneStatement).
-- The maximum stop distance for a short (cfd x1; shares 5000 = 50 %). 0 = no bound.
ALTER TABLE instruments ADD COLUMN short_stop_max_bp BIGINT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE instruments DROP COLUMN short_stop_max_bp;
