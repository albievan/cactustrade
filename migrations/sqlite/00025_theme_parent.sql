-- +goose Up
-- R68 (owner, 2026-12-01: up to 5 levels of sub-themes): the theme this one sits under
-- ('' = a top-level theme). The app checks it (same account, no loop, at most 5 levels) and
-- moves sub-themes up when their parent is deleted. One DDL statement.
ALTER TABLE themes ADD COLUMN parent_id VARCHAR(64) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE themes DROP COLUMN parent_id;
