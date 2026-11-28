-- +goose Up
-- R54 (D46, OD41-OD49): split from one planned 00019 into 00019-00023, one DDL statement per
-- migration (TestMigrationOneStatement: MariaDB commits each DDL statement implicitly).
-- 1 = invited, no password chosen yet: cannot sign in, not an enabled admin (OD41, OD49).
ALTER TABLE users ADD COLUMN pending_activation INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE users DROP COLUMN pending_activation;
