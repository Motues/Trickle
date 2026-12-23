-- +goose Up
-- auth_session backs server-side revocable dashboard logins. The signed
-- cookie carries the row id in its jti claim; a request only counts as
-- authenticated while this row exists, is unrevoked and has not expired.
-- Keeping it in SQLite means logout and sign-out-everywhere survive restarts.
CREATE TABLE auth_session (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES app_user (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    revoked_at INTEGER
);

CREATE INDEX idx_auth_session_user ON auth_session (user_id);
CREATE INDEX idx_auth_session_expires ON auth_session (expires_at);

-- +goose Down
DROP INDEX IF EXISTS idx_auth_session_expires;
DROP INDEX IF EXISTS idx_auth_session_user;
DROP TABLE IF EXISTS auth_session;
