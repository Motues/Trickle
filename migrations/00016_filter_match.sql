-- +goose Up
-- Saved segments and public share links persist the filter combination mode
-- used when they were created. Existing rows default to AND (all), which is
-- the only mode those rows could have used before this migration.
ALTER TABLE saved_segment ADD COLUMN match TEXT NOT NULL DEFAULT 'all';
ALTER TABLE share_link ADD COLUMN match TEXT NOT NULL DEFAULT 'all';

-- +goose Down
ALTER TABLE share_link DROP COLUMN match;
ALTER TABLE saved_segment DROP COLUMN match;
