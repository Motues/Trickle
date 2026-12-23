-- +goose Up
-- First-run accounts created from a generated password must change it before
-- using administrative APIs. Existing accounts default to false.
ALTER TABLE app_user ADD COLUMN must_change_password INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE app_user DROP COLUMN must_change_password;
