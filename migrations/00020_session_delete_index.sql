-- +goose Up
-- Session deletion removes a visitor's error events by website and session.
-- The index keeps that cascade from scanning every error for the website.
CREATE INDEX idx_error_site_session ON error_event (website_id, session_id);

-- +goose Down
DROP INDEX IF EXISTS idx_error_site_session;
