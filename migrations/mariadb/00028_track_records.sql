-- +goose Up
-- R85 (D79, one DDL statement per migration): the track records of a knowledge version,
-- one per scope (instrument, playbook_regime, direction_market) and key: trades, wins, the
-- sum of their R-multiples (basis points) and of their net (cents). Keyed by the account too,
-- so they go with it; a data reset wipes them.
-- Keys compare exactly (utf8mb4_bin), as in SQLite.
CREATE TABLE track_records (
    account_id    VARCHAR(64)  NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    version_id    VARCHAR(64)  NOT NULL,
    scope         VARCHAR(32)  NOT NULL,
    record_key    VARCHAR(128) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
    n             BIGINT       NOT NULL DEFAULT 0,
    wins          BIGINT       NOT NULL DEFAULT 0,
    sum_r_bp      BIGINT       NOT NULL DEFAULT 0,
    sum_net_cents BIGINT       NOT NULL DEFAULT 0,
    PRIMARY KEY (account_id, version_id, scope, record_key)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE track_records;
