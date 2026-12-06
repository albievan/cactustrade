-- +goose Up
-- R102 (owner, 2026-12-06: "it needs to be on the dashboard in plain english with facts"): when
-- the high-water mark was last raised, and what the account value was made of then (cash and
-- pending orders; the open positions are the rest), so a drawdown kill can say why in facts.
-- One statement per migration (TestMigrationOneStatement). 0 = unknown (before R102).
ALTER TABLE risk_state ADD COLUMN high_water_at BIGINT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE risk_state DROP COLUMN high_water_at;
