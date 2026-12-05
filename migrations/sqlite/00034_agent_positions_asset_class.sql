-- +goose Up
-- R96 (96.6, D87-D94): crypto. Split into 00033-00040 because every migration from 00017 on
-- holds one statement (MariaDB commits each DDL statement implicitly; TestMigrationOneStatement).
-- The asset class of a position cactusTrade opened: the crypto agent closes only crypto, the
-- share agent only shares. Every position stored before crypto is a share.
ALTER TABLE agent_positions ADD COLUMN asset_class VARCHAR(8) NOT NULL DEFAULT 'share';

-- +goose Down
ALTER TABLE agent_positions DROP COLUMN asset_class;
