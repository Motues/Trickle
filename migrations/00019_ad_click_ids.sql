-- +goose Up
-- Ad click ID attribution. The six click identifiers are derived from the
-- original page URL (never reconstructed from a stripped query): event holds
-- the raw values parsed for that event, visit_source keeps the visit's entry
-- values, and event.entry_* is a denormalized copy of the visit entry so
-- reports and filters can attribute later pageviews of the same visit.
ALTER TABLE visit_source ADD COLUMN gclid TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN fbclid TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN msclkid TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN ttclid TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN li_fat_id TEXT NOT NULL DEFAULT '';
ALTER TABLE visit_source ADD COLUMN twclid TEXT NOT NULL DEFAULT '';

ALTER TABLE event ADD COLUMN gclid TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN fbclid TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN msclkid TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN ttclid TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN li_fat_id TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN twclid TEXT NOT NULL DEFAULT '';

ALTER TABLE event ADD COLUMN entry_gclid TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN entry_fbclid TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN entry_msclkid TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN entry_ttclid TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN entry_li_fat_id TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN entry_twclid TEXT NOT NULL DEFAULT '';

-- One marker row makes the Go backfill idempotent. The backfill only derives
-- click IDs from query strings still retained in event.url_query; stripped or
-- allowlist-dropped historical queries are not reconstructed.
CREATE TABLE click_id_backfill (
    id      INTEGER PRIMARY KEY CHECK (id = 1),
    done_at INTEGER NOT NULL
);

-- +goose Down
DROP TABLE IF EXISTS click_id_backfill;
ALTER TABLE event DROP COLUMN entry_twclid;
ALTER TABLE event DROP COLUMN entry_li_fat_id;
ALTER TABLE event DROP COLUMN entry_ttclid;
ALTER TABLE event DROP COLUMN entry_msclkid;
ALTER TABLE event DROP COLUMN entry_fbclid;
ALTER TABLE event DROP COLUMN entry_gclid;
ALTER TABLE event DROP COLUMN twclid;
ALTER TABLE event DROP COLUMN li_fat_id;
ALTER TABLE event DROP COLUMN ttclid;
ALTER TABLE event DROP COLUMN msclkid;
ALTER TABLE event DROP COLUMN fbclid;
ALTER TABLE event DROP COLUMN gclid;
ALTER TABLE visit_source DROP COLUMN twclid;
ALTER TABLE visit_source DROP COLUMN li_fat_id;
ALTER TABLE visit_source DROP COLUMN ttclid;
ALTER TABLE visit_source DROP COLUMN msclkid;
ALTER TABLE visit_source DROP COLUMN fbclid;
ALTER TABLE visit_source DROP COLUMN gclid;
