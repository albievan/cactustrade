-- +goose Up
-- R85 (85.11, D80, one DDL statement per migration): the company IR feeds (https RSS or
-- Atom) an admin added per share, with each feed's last fetch and error. Not of any account;
-- a data reset keeps them. One address per share (checked in Go: the address is too long for
-- a unique key in MariaDB). Times in Unix microseconds (0 = never fetched).
CREATE TABLE knowledge_feeds (
    id            VARCHAR(64)   NOT NULL PRIMARY KEY,
    instrument_id BIGINT        NOT NULL,
    url           VARCHAR(2048) NOT NULL,
    added_by      VARCHAR(64)   NOT NULL DEFAULT '',
    added_at      BIGINT        NOT NULL,
    enabled       TINYINT(1)    NOT NULL DEFAULT 1,
    last_fetch    BIGINT        NOT NULL DEFAULT 0,
    last_error    VARCHAR(300)  NOT NULL DEFAULT ''
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE knowledge_feeds;
