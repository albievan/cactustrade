-- +goose Up
-- R54 (D46, OD41-OD49): split from one planned 00019 into 00019-00023, one DDL statement per
-- migration (TestMigrationOneStatement: MariaDB commits each DDL statement implicitly).
-- A user's last name (OD48): required for new users, '' on older ones.
ALTER TABLE users ADD COLUMN last_name VARCHAR(64) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE users DROP COLUMN last_name;
