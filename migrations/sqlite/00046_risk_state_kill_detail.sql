-- +goose Up
-- R102: the kill switch's explanation in plain English with the figures it saw (kill_reason
-- stays the one-line reason). Empty for a kill without one (a manual kill, or before R102).
ALTER TABLE risk_state ADD COLUMN kill_detail VARCHAR(2000) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE risk_state DROP COLUMN kill_detail;
