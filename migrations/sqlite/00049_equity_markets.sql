-- +goose Up
-- R115: what the open positions were worth per exchange at each snapshot ("NYSE=4500;CRYPTO=120",
-- minor units), so the live graph can show and filter each exchange (owner, 2026-12-09).
-- '' = not recorded (snapshots before R115).
ALTER TABLE equity_snapshots ADD COLUMN markets VARCHAR(255) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE equity_snapshots DROP COLUMN markets;
