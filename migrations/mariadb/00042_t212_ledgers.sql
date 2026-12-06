-- +goose Up
-- R97 (97.7, D96): the Trading 212 holder ledger. Trading 212 pools a ticker's shares into one
-- position, so per account and ticker cactusTrade counts the account holder's shares
-- (holder_micros, never sold by cactusTrade) and the shares of its own that the holder's hand
-- sales took (taken_micros, Q1: a hand sale counts against cactusTrade's shares first).
-- seen_micros is Trading 212's quantity at the last decided observation; version guards a
-- compare-and-set save. Kept by a data reset (with the ownership holds).
CREATE TABLE t212_ledgers (
    account_id    VARCHAR(64) NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    ticker        VARCHAR(64) NOT NULL,
    holder_micros BIGINT      NOT NULL,
    taken_micros  BIGINT      NOT NULL,
    seen_micros   BIGINT      NOT NULL,
    updated_at    BIGINT      NOT NULL,
    version       BIGINT      NOT NULL,
    PRIMARY KEY (account_id, ticker)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE t212_ledgers;
