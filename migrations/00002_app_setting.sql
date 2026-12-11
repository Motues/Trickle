-- +goose Up
-- app_setting stores small key/value configuration that must survive restarts.
-- The first use is the HMAC secret that derives session IDs: it must stay
-- stable across restarts or every visitor would look new after a deploy.
CREATE TABLE app_setting (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);

-- +goose Down
DROP TABLE IF EXISTS app_setting;
