-- +goose Up
-- api_token stores read-only API tokens used by scripts, dashboards and
-- status badges. Only the SHA-256 hex digest of a token is persisted; the
-- plaintext is returned once when the token is created or rotated. The
-- website_id column scopes a token to one website; the empty string grants
-- read access to every live website.
CREATE TABLE api_token (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    token_prefix TEXT NOT NULL,
    website_id   TEXT NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER,
    expires_at   INTEGER,
    revoked_at   INTEGER
);

CREATE INDEX idx_api_token_website ON api_token (website_id);

-- +goose Down
DROP INDEX IF EXISTS idx_api_token_website;
DROP TABLE IF EXISTS api_token;
