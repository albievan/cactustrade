-- +goose Up
-- R67 (owner, 2026-12-01: one e-mail summary per interval, as HTML): the HTML part of a mail
-- ('' = plain text only). One DDL statement (TestMigrationOneStatement).
ALTER TABLE outbox ADD COLUMN html MEDIUMTEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE outbox DROP COLUMN html;
