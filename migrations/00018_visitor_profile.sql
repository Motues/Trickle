-- +goose Up
-- Distinct ID lookups join sessions to events and aggregate activity in a time
-- range. A partial index keeps empty (unidentified) sessions out of the index.
CREATE INDEX idx_session_site_distinct_time
    ON session (website_id, distinct_id, created_at)
    WHERE distinct_id <> '';

-- +goose Down
DROP INDEX IF EXISTS idx_session_site_distinct_time;
