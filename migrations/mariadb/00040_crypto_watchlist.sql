-- +goose Up
-- R96 (96.6, D87-D94): crypto. Split into 00033-00040 because every migration from 00017 on
-- holds one statement (MariaDB commits each DDL statement implicitly; TestMigrationOneStatement).
-- D91: a crypto watchlist per account, separate from the share watchlist so no share code path
-- can ever see a coin. Wiped with the share watchlist by a data reset that asks for it.
CREATE TABLE crypto_watchlist (
    account_id    VARCHAR(64) NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    instrument_id BIGINT      NOT NULL REFERENCES instruments(id) ON DELETE CASCADE,
    added_by      VARCHAR(64) NOT NULL,
    added_at      BIGINT      NOT NULL,
    PRIMARY KEY (account_id, instrument_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE crypto_watchlist;
