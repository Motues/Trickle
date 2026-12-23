-- +goose Up
-- error_event stores browser exceptions captured by the tracker when
-- TRICKLE_ERRORS_ENABLED=true. Sensitive text is scrubbed before insertion and
-- event_key deduplicates tracker retries. Error retention is configured
-- separately from pageview/event retention.
CREATE TABLE error_event (
    id          INTEGER PRIMARY KEY,
    website_id  TEXT NOT NULL REFERENCES website (id) ON DELETE CASCADE,
    session_id  TEXT NOT NULL,
    visit_id    TEXT NOT NULL,
    created_at  INTEGER NOT NULL,
    fingerprint TEXT NOT NULL,
    name        TEXT NOT NULL DEFAULT '',
    message     TEXT NOT NULL DEFAULT '',
    stack       TEXT NOT NULL DEFAULT '',
    page_path   TEXT NOT NULL DEFAULT '',
    release     TEXT NOT NULL DEFAULT '',
    environment TEXT NOT NULL DEFAULT '',
    browser     TEXT NOT NULL DEFAULT '',
    os          TEXT NOT NULL DEFAULT '',
    device      TEXT NOT NULL DEFAULT '',
    country     TEXT NOT NULL DEFAULT '',
    handled     INTEGER NOT NULL DEFAULT 1,
    tags        TEXT NOT NULL DEFAULT '{}',
    event_key   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_error_site_time ON error_event (website_id, created_at);
CREATE INDEX idx_error_site_fingerprint_time ON error_event (website_id, fingerprint, created_at);
CREATE UNIQUE INDEX idx_error_site_event_key ON error_event (website_id, event_key)
    WHERE event_key <> '';

-- +goose Down
DROP INDEX IF EXISTS idx_error_site_event_key;
DROP INDEX IF EXISTS idx_error_site_fingerprint_time;
DROP INDEX IF EXISTS idx_error_site_time;
DROP TABLE IF EXISTS error_event;

