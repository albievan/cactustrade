-- +goose Up
-- R114: the asset class of the order or position an event is about, so the dashboard's
-- activity log can show crypto entries only (owner, 2026-12-09). '' = a share or none.
ALTER TABLE events ADD COLUMN asset VARCHAR(16) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE events DROP COLUMN asset;
