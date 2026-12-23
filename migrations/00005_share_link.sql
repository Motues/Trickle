-- +goose Up
-- share_link stores read-only public dashboard links. Only the SHA-256 hash
-- of the bearer token is persisted; the full URL is returned once at creation
-- or rotation. The token can be restricted with saved filters, an optional
-- expiry, an optional password hash and a revocation timestamp.
CREATE TABLE share_link (
    id            TEXT PRIMARY KEY,
    website_id    TEXT NOT NULL REFERENCES website (id) ON DELETE CASCADE,
    name          TEXT NOT NULL,
    token_hash    TEXT NOT NULL UNIQUE,
    token_prefix  TEXT NOT NULL,
    filters       TEXT NOT NULL DEFAULT '[]',
    password_hash TEXT,
    expires_at    INTEGER, -- unix milliseconds, matching the API
    created_at    INTEGER NOT NULL,
    last_used_at  INTEGER,
    revoked_at    INTEGER
);

CREATE INDEX idx_share_link_website ON share_link (website_id, created_at);

-- +goose Down
DROP INDEX IF EXISTS idx_share_link_website;
DROP TABLE IF EXISTS share_link;
