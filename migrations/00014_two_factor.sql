-- +goose Up
-- Two-factor authentication state for dashboard accounts.
-- secret_cipher is the TOTP secret sealed with AES-256-GCM using a key derived
-- from TRICKLE_SECRET. enabled_at is NULL while a setup is pending; only a
-- verified code promotes it to an active factor. last_used_step prevents
-- replaying a TOTP code within or across the accepted clock window.
CREATE TABLE user_totp (
    user_id        TEXT PRIMARY KEY REFERENCES app_user (id) ON DELETE CASCADE,
    secret_cipher  TEXT NOT NULL,
    enabled_at     INTEGER,
    last_used_step INTEGER,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL
);

-- Recovery codes are one-time credentials. Only a hash is stored, so a
-- database leak cannot recover the codes displayed during setup.
CREATE TABLE user_recovery_code (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES app_user (id) ON DELETE CASCADE,
    code_hash  TEXT NOT NULL,
    used_at    INTEGER,
    created_at INTEGER NOT NULL
);
CREATE INDEX idx_user_recovery_code_user ON user_recovery_code (user_id);

-- Short-lived, single-use login challenges between the password step and the
-- second factor. id is the SHA-256 hash of the opaque challenge token handed
-- to the browser; the raw token is never stored.
CREATE TABLE auth_challenge (
    id         TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL REFERENCES app_user (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at    INTEGER
);
CREATE INDEX idx_auth_challenge_user ON auth_challenge (user_id);
CREATE INDEX idx_auth_challenge_expires ON auth_challenge (expires_at);

-- +goose Down
DROP INDEX IF EXISTS idx_auth_challenge_expires;
DROP INDEX IF EXISTS idx_auth_challenge_user;
DROP TABLE IF EXISTS auth_challenge;
DROP INDEX IF EXISTS idx_user_recovery_code_user;
DROP TABLE IF EXISTS user_recovery_code;
DROP TABLE IF EXISTS user_totp;
