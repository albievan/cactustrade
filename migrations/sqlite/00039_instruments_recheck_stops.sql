-- +goose Up
-- R96 (96.6, D87-D94): crypto. Split into 00033-00040 because every migration from 00017 on
-- holds one statement (MariaDB commits each DDL statement implicitly; TestMigrationOneStatement).
-- Every cached eligibility check is marked unchecked (as 00014 did) so the next scan asks eToro
-- again and stores the stop bounds of 00035-00038 (a crypto entry without them is refused).
UPDATE instruments SET eligibility_checked_at = 0;

-- +goose Down
-- nothing to undo: the next scan checks every instrument again either way
