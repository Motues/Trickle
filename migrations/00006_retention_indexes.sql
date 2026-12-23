-- +goose Up
-- Retention cleanup deletes rows by age across every website. Without these
-- indexes each batch scans the whole table, so add them with the retention
-- feature that relies on them.
CREATE INDEX idx_event_time ON event (created_at);
CREATE INDEX idx_session_time ON session (created_at);

-- +goose Down
DROP INDEX IF EXISTS idx_session_time;
DROP INDEX IF EXISTS idx_event_time;