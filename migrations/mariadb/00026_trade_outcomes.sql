-- +goose Up
-- R85 (D76-D83, one DDL statement per migration): learning after the close. Each of
-- cactusTrade's closed trades joined with the decision that opened it (on
-- decisions.order_request_id = trades.open_request_id): one row per account and position id,
-- replaced when learnt again; it goes with its account and a data reset wipes it. Money in
-- cents, rates in micros, the R-multiple and slippage in basis points, times in Unix
-- microseconds (0 = not set). The unique key (account, close time, position) doubles as the
-- index that lists an account's outcomes by close time.
CREATE TABLE trade_outcomes (
    account_id      VARCHAR(64)  NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    position_id     BIGINT       NOT NULL,
    open_request_id VARCHAR(64)  NOT NULL DEFAULT '',
    decision_id     VARCHAR(64)  NOT NULL DEFAULT '',
    instrument_id   BIGINT       NOT NULL DEFAULT 0,
    symbol          VARCHAR(32)  NOT NULL DEFAULT '',
    market          VARCHAR(16)  NOT NULL DEFAULT '',
    direction       VARCHAR(8)   NOT NULL,
    playbook        VARCHAR(64)  NOT NULL DEFAULT '',
    regime          VARCHAR(32)  NOT NULL DEFAULT '',
    verdict         VARCHAR(16)  NOT NULL DEFAULT '',
    entry_micros    BIGINT       NOT NULL DEFAULT 0,
    stop_micros     BIGINT       NOT NULL DEFAULT 0,
    open_micros     BIGINT       NOT NULL DEFAULT 0,
    close_micros    BIGINT       NOT NULL DEFAULT 0,
    opened_at       BIGINT       NOT NULL DEFAULT 0,
    closed_at       BIGINT       NOT NULL,
    hold_seconds    BIGINT       NOT NULL DEFAULT 0,
    net_cents       BIGINT       NOT NULL DEFAULT 0,
    invested_cents  BIGINT       NOT NULL DEFAULT 0,
    risk_cents      BIGINT       NOT NULL DEFAULT 0,
    r_bp            BIGINT       NOT NULL DEFAULT 0,
    slippage_bp     BIGINT       NOT NULL DEFAULT 0,
    learned_at      BIGINT       NOT NULL DEFAULT 0,
    PRIMARY KEY (account_id, position_id),
    UNIQUE (account_id, closed_at, position_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE trade_outcomes;
