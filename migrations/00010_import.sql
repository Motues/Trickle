-- +goose Up
-- source_key identifies events created by an external import so re-running
-- the same export is idempotent. Normal collector events leave it empty.
ALTER TABLE event ADD COLUMN source_key TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX idx_event_site_source
    ON event (website_id, source_key) WHERE source_key <> '';

-- import_checkpoint records how far a streaming import of one source file has
-- progressed, so an interrupted import resumes after the last committed batch.
CREATE TABLE import_checkpoint (
    source_key   TEXT PRIMARY KEY,
    source_hash  TEXT NOT NULL,
    record_index INTEGER NOT NULL DEFAULT 0,
    updated_at   INTEGER NOT NULL
);

-- +goose Down
DROP TABLE IF EXISTS import_checkpoint;
DROP INDEX IF EXISTS idx_event_site_source;
ALTER TABLE event DROP COLUMN source_key;

