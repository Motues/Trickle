-- +goose Up
-- filter_rule stores traffic exclusion/inclusion rules. website_id NULL marks
-- an explicitly global rule; otherwise the rule only applies to its website.
-- Higher priority rules are evaluated first and the first match wins.
CREATE TABLE filter_rule (
    id         TEXT PRIMARY KEY,
    website_id TEXT REFERENCES website (id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    type       TEXT NOT NULL,
    value      TEXT NOT NULL,
    action     TEXT NOT NULL DEFAULT 'exclude',
    priority   INTEGER NOT NULL DEFAULT 0,
    enabled    INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
);
CREATE INDEX idx_filter_rule_website ON filter_rule (website_id, enabled, priority DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_filter_rule_website;
DROP TABLE IF EXISTS filter_rule;

