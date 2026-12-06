-- +goose Up
-- R97 (97.1, D96): ownership holds. A position (eToro) or a ticker (Trading 212) cactusTrade
-- cannot prove it opened is never adopted, closed or changed: it is held here for a person,
-- and an open hold stops new entries. One row per subject: an eToro hold names the position
-- (ticker ''), a Trading 212 hold the ticker (position_id 0). resolution '' = open, 'ours' or
-- 'holder' (permanent). Kept by a data reset (which is refused while a hold is open).
CREATE TABLE ownership_holds (
    account_id    VARCHAR(64)   NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    position_id   BIGINT        NOT NULL,
    ticker        VARCHAR(64)   NOT NULL,
    platform      VARCHAR(16)   NOT NULL,
    instrument_id BIGINT        NOT NULL,
    direction     VARCHAR(8)    NOT NULL,
    amount_cents  BIGINT        NOT NULL,
    opened_at     BIGINT        NOT NULL,
    reason        VARCHAR(2000) NOT NULL,
    created_at    BIGINT        NOT NULL,
    resolution    VARCHAR(8)    NOT NULL,
    resolved_by   VARCHAR(64)   NOT NULL,
    resolved_at   BIGINT        NOT NULL,
    PRIMARY KEY (account_id, position_id, ticker)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE ownership_holds;
