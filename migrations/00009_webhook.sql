-- +goose Up
-- webhook stores outbound notification endpoints. Each endpoint has its own
-- signing secret, subscribed event types and retry/timeout policy. Delivery
-- state is kept for the settings page; a bounded in-process goroutine performs
-- retries so no external queue is required.
CREATE TABLE webhook (
    id                    TEXT PRIMARY KEY,
    name                  TEXT NOT NULL,
    url                   TEXT NOT NULL,
    secret                TEXT NOT NULL,
    events                TEXT NOT NULL DEFAULT '[]',
    enabled               INTEGER NOT NULL DEFAULT 1,
    max_retries           INTEGER NOT NULL DEFAULT 3,
    timeout_seconds       INTEGER NOT NULL DEFAULT 10,
    last_delivery_at      INTEGER,
    last_delivery_status  INTEGER,
    last_delivery_error   TEXT NOT NULL DEFAULT '',
    created_at            INTEGER NOT NULL,
    updated_at            INTEGER NOT NULL
);

CREATE INDEX idx_webhook_enabled ON webhook (enabled);

-- +goose Down
DROP INDEX IF EXISTS idx_webhook_enabled;
DROP TABLE IF EXISTS webhook;

