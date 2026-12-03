-- +goose Up
-- R85 (D76, one DDL statement per migration): each account's learning mode (off, observe,
-- apply); an account with no row observes. It goes with its account; a data reset keeps it.
CREATE TABLE knowledge_settings (
    account_id VARCHAR(64) NOT NULL PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    mode       VARCHAR(16) NOT NULL,
    updated_at BIGINT      NOT NULL,
    updated_by VARCHAR(64) NOT NULL DEFAULT ''
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE knowledge_settings;
