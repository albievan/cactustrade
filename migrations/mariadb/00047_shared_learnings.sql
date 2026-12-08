-- +goose Up
-- R109: the learning-hub files this system uploaded or imported (shared learnings). Shown
-- only: no order path reads them (D77). Kept by a data reset.
CREATE TABLE shared_learnings (
    id          VARCHAR(64)  NOT NULL PRIMARY KEY,
    path        VARCHAR(255) NOT NULL,
    system_id   VARCHAR(32)  NOT NULL,
    own         INTEGER      NOT NULL DEFAULT 0,
    account_id  VARCHAR(64)  NOT NULL DEFAULT '',
    uploaded_at BIGINT       NOT NULL,
    imported_at BIGINT       NOT NULL,
    records     INTEGER      NOT NULL DEFAULT 0,
    shares      INTEGER      NOT NULL DEFAULT 0,
    body        MEDIUMTEXT   NOT NULL,
    CONSTRAINT shared_learnings_path UNIQUE (path)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE shared_learnings;
