-- +goose Up
-- R54 (D46, OD41-OD49): split from one planned 00019 into 00019-00023, one DDL statement per
-- migration (TestMigrationOneStatement: MariaDB commits each DDL statement implicitly).
-- What a one-time link is for: 'reset' (30 min) or 'invite' (72 h) (OD47).
ALTER TABLE password_resets ADD COLUMN purpose VARCHAR(16) NOT NULL DEFAULT 'reset';

-- +goose Down
ALTER TABLE password_resets DROP COLUMN purpose;
