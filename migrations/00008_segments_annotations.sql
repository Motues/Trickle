-- +goose Up
-- saved_segment stores a named, reusable filter set. A NULL website_id makes
-- the segment global (available on every website); a non-NULL website_id
-- scopes it to one site. Filters are a JSON array of canonical
-- field:op:value strings, the same grammar share links use.
CREATE TABLE saved_segment (
    id         TEXT PRIMARY KEY,
    website_id TEXT REFERENCES website (id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    filters    TEXT NOT NULL DEFAULT '[]',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);

CREATE INDEX idx_saved_segment_website ON saved_segment (website_id, created_at);
CREATE UNIQUE INDEX idx_saved_segment_name_site
    ON saved_segment (website_id, lower(name)) WHERE website_id IS NOT NULL;
CREATE UNIQUE INDEX idx_saved_segment_name_global
    ON saved_segment (lower(name)) WHERE website_id IS NULL;

-- annotation marks a deployment, release or campaign at a point in time. It
-- is always scoped to one website and only shown on public shares that have
-- explicitly enabled annotations.
CREATE TABLE annotation (
    id          TEXT PRIMARY KEY,
    website_id  TEXT NOT NULL REFERENCES website (id) ON DELETE CASCADE,
    title       TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    category    TEXT NOT NULL DEFAULT 'other',
    at          INTEGER NOT NULL,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE INDEX idx_annotation_site_time ON annotation (website_id, at);

-- Public shares hide annotations unless the owner explicitly opts in.
ALTER TABLE share_link ADD COLUMN include_annotations INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE share_link DROP COLUMN include_annotations;
DROP INDEX IF EXISTS idx_annotation_site_time;
DROP TABLE IF EXISTS annotation;
DROP INDEX IF EXISTS idx_saved_segment_name_global;
DROP INDEX IF EXISTS idx_saved_segment_name_site;
DROP INDEX IF EXISTS idx_saved_segment_website;
DROP TABLE IF EXISTS saved_segment;
