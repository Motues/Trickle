-- +goose Up
-- error_issue stores the triage status of one error fingerprint per website.
-- It is separate from error_event so changing a status never touches collected
-- occurrences and new occurrences never overwrite an operator decision.
CREATE TABLE error_issue (
    website_id  TEXT NOT NULL REFERENCES website (id) ON DELETE CASCADE,
    fingerprint TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'unresolved'
                CHECK (status IN ('unresolved', 'resolved', 'ignored')),
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (website_id, fingerprint)
);
CREATE INDEX idx_error_issue_website_status ON error_issue (website_id, status);

-- Existing fingerprints start unresolved. updated_at uses the newest known
-- occurrence so an upgraded database has a meaningful timestamp.
INSERT OR IGNORE INTO error_issue (website_id, fingerprint, status, updated_at)
SELECT website_id, fingerprint, 'unresolved', MAX(created_at)
FROM error_event
GROUP BY website_id, fingerprint;

-- +goose Down
DROP INDEX IF EXISTS idx_error_issue_website_status;
DROP TABLE IF EXISTS error_issue;
