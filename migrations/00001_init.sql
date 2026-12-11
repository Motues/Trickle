-- +goose Up
-- Core schema for Trickle. Timestamps are unix seconds in UTC.
-- See docs/plan.md §6 for the rationale behind the shape of this schema.

CREATE TABLE app_user (
    id            TEXT PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'admin',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);

CREATE TABLE website (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    domain     TEXT NOT NULL DEFAULT '',
    timezone   TEXT NOT NULL DEFAULT 'UTC',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    deleted_at INTEGER
);

CREATE TABLE session (
    id          TEXT PRIMARY KEY,
    website_id  TEXT NOT NULL REFERENCES website (id) ON DELETE CASCADE,
    browser     TEXT NOT NULL DEFAULT '',
    os          TEXT NOT NULL DEFAULT '',
    device      TEXT NOT NULL DEFAULT '',
    screen      TEXT NOT NULL DEFAULT '',
    language    TEXT NOT NULL DEFAULT '',
    country     TEXT NOT NULL DEFAULT '',
    region      TEXT NOT NULL DEFAULT '',
    city        TEXT NOT NULL DEFAULT '',
    distinct_id TEXT NOT NULL DEFAULT '',
    props       TEXT NOT NULL DEFAULT '{}',
    created_at  INTEGER NOT NULL
);

CREATE INDEX idx_session_site_time ON session (website_id, created_at);

CREATE TABLE event (
    id              INTEGER PRIMARY KEY,
    website_id      TEXT NOT NULL REFERENCES website (id) ON DELETE CASCADE,
    session_id      TEXT NOT NULL,
    visit_id        TEXT NOT NULL,
    created_at      INTEGER NOT NULL,
    event_type      INTEGER NOT NULL DEFAULT 1 CHECK (event_type BETWEEN 1 AND 5),
    url_path        TEXT NOT NULL DEFAULT '',
    url_query       TEXT NOT NULL DEFAULT '',
    page_title      TEXT NOT NULL DEFAULT '',
    hostname        TEXT NOT NULL DEFAULT '',
    referrer_path   TEXT NOT NULL DEFAULT '',
    referrer_domain TEXT NOT NULL DEFAULT '',
    utm_source      TEXT NOT NULL DEFAULT '',
    utm_medium      TEXT NOT NULL DEFAULT '',
    utm_campaign    TEXT NOT NULL DEFAULT '',
    utm_content     TEXT NOT NULL DEFAULT '',
    utm_term        TEXT NOT NULL DEFAULT '',
    event_name      TEXT NOT NULL DEFAULT '',
    tag             TEXT NOT NULL DEFAULT '',
    props           TEXT NOT NULL DEFAULT '{}',
    lcp             REAL,
    inp             REAL,
    cls             REAL,
    fcp             REAL,
    ttfb            REAL
);

CREATE INDEX idx_event_site_time      ON event (website_id, created_at);
CREATE INDEX idx_event_site_path_time ON event (website_id, url_path, created_at);
CREATE INDEX idx_event_site_session   ON event (website_id, session_id, created_at);
CREATE INDEX idx_event_site_visit     ON event (website_id, visit_id, created_at);
CREATE INDEX idx_event_site_name_time ON event (website_id, event_name, created_at)
    WHERE event_name <> '';

-- +goose Down
DROP INDEX IF EXISTS idx_event_site_name_time;
DROP INDEX IF EXISTS idx_event_site_visit;
DROP INDEX IF EXISTS idx_event_site_session;
DROP INDEX IF EXISTS idx_event_site_path_time;
DROP INDEX IF EXISTS idx_event_site_time;
DROP TABLE IF EXISTS event;
DROP INDEX IF EXISTS idx_session_site_time;
DROP TABLE IF EXISTS session;
DROP TABLE IF EXISTS website;
DROP TABLE IF EXISTS app_user;
