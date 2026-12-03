-- +goose Up
-- R85 (85.11, D80-D83, one DDL statement per migration): notes read from public sources
-- (SEC EDGAR filings, the Federal Reserve's monetary-policy releases, BLS's release schedule,
-- company IR feeds), built from structured fields only. Public data, not of any account:
-- instrument_id 0 = market-wide; a data reset keeps them; purged 400 days after publication.
-- codes: the form type and 8-K items of a filing, or the release's name, comma-separated.
-- content_hash identifies a note (source, kind, instrument, link, title): the same item is
-- stored once (checked in Go, the unique key catches a race). summary/summary_model are for
-- the AI summaries (85.12), NULL until then. Times in Unix microseconds. The two unique keys
-- double as the indexes that list notes by share and by publication time. Ids compare
-- exactly (utf8mb4_bin), as in SQLite (the keyset of the next page).
CREATE TABLE knowledge_notes (
    id            VARCHAR(64)   CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL PRIMARY KEY,
    source        VARCHAR(16)   NOT NULL,
    url           VARCHAR(2048) NOT NULL,
    title         VARCHAR(300)  NOT NULL,
    kind          VARCHAR(16)   NOT NULL,
    codes         VARCHAR(300)  NOT NULL DEFAULT '',
    instrument_id BIGINT        NOT NULL DEFAULT 0,
    published_at  BIGINT        NOT NULL,
    fetched_at    BIGINT        NOT NULL,
    content_hash  VARCHAR(64)   NOT NULL,
    summary       TEXT          NULL,
    summary_model VARCHAR(128)  NULL,
    UNIQUE (content_hash),
    UNIQUE (instrument_id, published_at, id),
    UNIQUE (published_at, id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE knowledge_notes;
