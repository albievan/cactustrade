-- +goose Up
-- R85 (85.11, D80, one DDL statement per migration): the public sources' settings (admin),
-- one row per name: "contact" (the User-Agent contact, never a secret), "on.<source>" ("1" =
-- switched on) and "fetch.<source>" (updated_at = the last fetch, value = its error, '' =
-- it worked). Nothing stored = every source off. A data reset keeps them. Times in Unix
-- microseconds.
CREATE TABLE knowledge_source_settings (
    name       VARCHAR(32)  NOT NULL PRIMARY KEY,
    value      VARCHAR(300) NOT NULL DEFAULT '',
    updated_at BIGINT       NOT NULL,
    updated_by VARCHAR(64)  NOT NULL DEFAULT ''
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE knowledge_source_settings;
