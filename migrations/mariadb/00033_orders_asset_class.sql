-- +goose Up
-- R96 (96.6, D87-D94): crypto. Split into 00033-00040 because every migration from 00017 on
-- holds one statement (MariaDB commits each DDL statement implicitly; TestMigrationOneStatement).
-- The asset class of an order ('share' or 'crypto'), stored with the order before it is sent;
-- every order stored before crypto is a share.
ALTER TABLE orders ADD COLUMN asset_class VARCHAR(8) NOT NULL DEFAULT 'share';

-- +goose Down
ALTER TABLE orders DROP COLUMN asset_class;
