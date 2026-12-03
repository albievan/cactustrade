-- +goose Up
-- R85 (D83, one DDL statement per migration): each stored result of learning, or of a
-- learning reset (an empty version; the history is kept for the audit), numbered per account
-- from 1 (unique: a second writer taking the same number fails). It goes with its account;
-- a data reset wipes it. Times in Unix microseconds.
CREATE TABLE knowledge_versions (
    id         VARCHAR(64)  NOT NULL PRIMARY KEY,
    account_id VARCHAR(64)  NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    seq        BIGINT       NOT NULL,
    created_at BIGINT       NOT NULL,
    outcomes   BIGINT       NOT NULL DEFAULT 0,
    is_reset   TINYINT(1)   NOT NULL DEFAULT 0,
    created_by VARCHAR(64)  NOT NULL DEFAULT '',
    note       VARCHAR(500) NOT NULL DEFAULT '',
    UNIQUE (account_id, seq)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE knowledge_versions;
