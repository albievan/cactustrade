-- +goose Up
-- R102: the available cash in the account value at the high-water mark (cents; see 00043).
ALTER TABLE risk_state ADD COLUMN high_water_cash BIGINT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE risk_state DROP COLUMN high_water_cash;
