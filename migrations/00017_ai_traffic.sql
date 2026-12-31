-- +goose Up
-- AI traffic attribution. visit_source is the authoritative per-visit entry
-- record: entry UTM parameters and the derived AI provider/channel/detection
-- markers. The event columns are a denormalized copy so overview filters and
-- channel queries avoid joining visit_source on every pageview. Only derived
-- markers are stored; no raw query string is added.
ALTER TABLE visit_source ADD COLUMN utm_source TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN utm_medium TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN utm_campaign TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN utm_content TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN utm_term TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN ai_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN ai_channel TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN ai_detection TEXT NOT NULL DEFAULT '';

ALTER TABLE event ADD COLUMN entry_utm_source TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN entry_utm_medium TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN entry_utm_campaign TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN entry_utm_content TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN entry_utm_term TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN ai_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN ai_channel TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN ai_detection TEXT NOT NULL DEFAULT '';

-- One marker row makes the Go backfill idempotent. The backfill only derives
-- markers from fields still present in the database; stripped historical
-- queries are not reconstructed.
CREATE TABLE attribution_backfill (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    done_at INTEGER NOT NULL
);

CREATE INDEX idx_event_site_ai ON event (website_id, created_at)
    WHERE ai_provider <> '';

-- +goose Down
DROP INDEX IF EXISTS idx_event_site_ai;
DROP TABLE IF EXISTS attribution_backfill;
ALTER TABLE event DROP COLUMN ai_detection;
ALTER TABLE event DROP COLUMN ai_channel;
ALTER TABLE event DROP COLUMN ai_provider;
ALTER TABLE event DROP COLUMN entry_utm_term;
ALTER TABLE event DROP COLUMN entry_utm_content;
ALTER TABLE event DROP COLUMN entry_utm_campaign;
ALTER TABLE event DROP COLUMN entry_utm_medium;
ALTER TABLE event DROP COLUMN entry_utm_source;
ALTER TABLE visit_source DROP COLUMN ai_detection;
ALTER TABLE visit_source DROP COLUMN ai_channel;
ALTER TABLE visit_source DROP COLUMN ai_provider;
ALTER TABLE visit_source DROP COLUMN utm_term;
ALTER TABLE visit_source DROP COLUMN utm_content;
ALTER TABLE visit_source DROP COLUMN utm_campaign;
ALTER TABLE visit_source DROP COLUMN utm_medium;
ALTER TABLE visit_source DROP COLUMN utm_source;
