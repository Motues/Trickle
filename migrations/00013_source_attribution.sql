-- +goose Up
-- Source attribution keeps one entry referrer per visit. Events that follow
-- the landing page (same-origin navigation) carry an empty referrer on
-- purpose, but analytics should attribute the whole visit to the external
-- source that started it. Raw referrer columns stay intact; entry_* columns
-- hold the attributed source used by the dashboard queries.
CREATE TABLE visit_source (
    website_id      TEXT NOT NULL REFERENCES website (id) ON DELETE CASCADE,
    visit_id        TEXT NOT NULL,
    referrer_domain TEXT NOT NULL DEFAULT '',
    referrer_path   TEXT NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    PRIMARY KEY (website_id, visit_id)
);

-- Seed one source per visit from the earliest event that carries an external
-- referrer. Visits that never had one (direct traffic) get no row.
INSERT INTO visit_source (website_id, visit_id, referrer_domain, referrer_path, created_at)
SELECT website_id, visit_id, referrer_domain, referrer_path, created_at
FROM (
    SELECT
        e.website_id,
        e.visit_id,
        e.referrer_domain,
        e.referrer_path,
        e.created_at,
        ROW_NUMBER() OVER (
            PARTITION BY e.website_id, e.visit_id
            ORDER BY e.created_at ASC, e.id ASC
        ) AS row_num
    FROM event e
    WHERE e.referrer_domain <> ''
)
WHERE row_num = 1;

ALTER TABLE event ADD COLUMN entry_referrer_domain TEXT NOT NULL DEFAULT '';
ALTER TABLE event ADD COLUMN entry_referrer_path TEXT NOT NULL DEFAULT '';

-- Backfill the attributed source on every historical event of an attributed
-- visit, including the landing page itself.
UPDATE event
SET entry_referrer_domain = COALESCE((
        SELECT vs.referrer_domain FROM visit_source vs
        WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id
    ), ''),
    entry_referrer_path = COALESCE((
        SELECT vs.referrer_path FROM visit_source vs
        WHERE vs.website_id = event.website_id AND vs.visit_id = event.visit_id
    ), '');

-- +goose Down
ALTER TABLE event DROP COLUMN entry_referrer_path;
ALTER TABLE event DROP COLUMN entry_referrer_domain;
DROP TABLE IF EXISTS visit_source;
