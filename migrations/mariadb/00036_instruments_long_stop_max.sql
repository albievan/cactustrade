-- +goose Up
-- R96 (96.6, D87-D94): crypto. Split into 00033-00040 because every migration from 00017 on
-- holds one statement (MariaDB commits each DDL statement implicitly; TestMigrationOneStatement).
-- The maximum stop distance for a long (real x1; 10000 = 100 %). 0 = no bound.
ALTER TABLE instruments ADD COLUMN long_stop_max_bp BIGINT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE instruments DROP COLUMN long_stop_max_bp;
