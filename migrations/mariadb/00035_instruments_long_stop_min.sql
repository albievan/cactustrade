-- +goose Up
-- R96 (96.6, D87-D94): crypto. Split into 00033-00040 because every migration from 00017 on
-- holds one statement (MariaDB commits each DDL statement implicitly; TestMigrationOneStatement).
-- eToro's stop-loss bounds (CU6) in basis points of the entry, from the config chosen: the
-- minimum for a long (real x1; crypto 1000 = 10 %, shares 0). 0 = no bound.
ALTER TABLE instruments ADD COLUMN long_stop_min_bp BIGINT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE instruments DROP COLUMN long_stop_min_bp;
