-- +goose Up
-- R54 (D46, OD41-OD49): split from one planned 00019 into 00019-00023, one DDL statement per
-- migration (TestMigrationOneStatement: MariaDB commits each DDL statement implicitly).
-- 1 = the body carries a one-time link: blanked once sent or given up (OD47).
ALTER TABLE outbox ADD COLUMN scrub INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE outbox DROP COLUMN scrub;
