# Configuration

[简体中文](../zh-CN/configuration.md) · **English**

Trickle is configured with environment variables. Two command-line flags (`-db` and `-addr`) override the corresponding environment variables; the other flags perform one-off administrative actions and exit.

## Environment variables

| Variable | Default | Description |
|---|---|---|
| `TRICKLE_ADDR` | `:3000` | HTTP listen address. Use `127.0.0.1:3000` to bind only loopback. |
| `TRICKLE_DB` | `data.db` | SQLite database file. The parent directory is created if needed. |
| `TRICKLE_SECRET` | generated and stored in the database | HMAC key used for session cookies, session IDs, and cache tokens, and the root for the derived two-factor TOTP encryption key. |
| `TRICKLE_ADMIN_PASSWORD` | empty | Password used only when the database has no users. Empty means generate a random password and log it once. |
| `TRICKLE_COOKIE_SECURE` | `false` | Adds `Secure` to the session cookie. Set to `true` behind HTTPS. |
| `TRICKLE_SESSION_TTL` | `720h` | Dashboard session lifetime as a Go duration. Positive, at most `2160h` (90 days). Applies to new logins. |
| `TRICKLE_DB_CACHE_MIB` | `16` | SQLite page cache of the write connection, in MiB (`1`–`4096`). |
| `TRICKLE_DB_READ_CACHE_MIB` | `4` | SQLite page cache of each read-only connection, in MiB (`1`–`4096`). |
| `TRICKLE_DB_READ_CONNS` | `4` | Read-only connection pool size (`1`–`64`). |
| `TRICKLE_SALT_ROTATION` | `month` | Visitor identity rotation: `month`, `day`, or `none`. |
| `TRICKLE_ENABLE_CLIENT_SALT` | `false` | Mix the validated client salt from tracker payloads into the session ID HMAC; off ignores it and keeps existing session IDs unchanged. |
| `TRICKLE_CLIENT_IP_HEADER` | `X-Forwarded-For` | Header carrying the client IP behind a reverse proxy. |
| `TRICKLE_TRUSTED_PROXIES` | loopback and private CIDRs | Comma-separated CIDRs allowed to supply the client IP header. |
| `TRICKLE_DISABLE_BOT_CHECK` | `false` | Disable user-agent bot filtering. |
| `TRICKLE_IGNORE_LOCALHOST` | `false` | Drop events from loopback and private source addresses. |
| `TRICKLE_QUERY_PARAMS` | `all` | Page URL query retention: `all`, `redact`, or `strip`. |
| `TRICKLE_QUERY_PARAM_ALLOWLIST` | empty | Comma-separated query parameter allowlist; when set, only these parameters are kept. |
| `TRICKLE_GEOIP_DB` | empty | Optional MaxMind-format database (`.mmdb`) for region/city data. |
| `TRICKLE_GEOIP_EMBEDDED` | `true` | Use the country database compiled into the binary. |
| `TRICKLE_GEOIP_DIR` | `geoip/` next to the database | Where the city database downloaded from the settings page is stored. |
| `TRICKLE_GEOIP_AUTO_UPDATE` | `false` | Periodically check for and download a newer monthly city database. |
| `TRICKLE_GEOIP_UPDATE_INTERVAL` | `24h` | How often auto-update checks the release host (positive Go duration). |
| `TRICKLE_GEOIP_SHA256` | empty | Optional expected SHA-256 (64 hex chars) of the downloaded archive file; a mismatch is rejected and keeps the current database. |
| `TRICKLE_QUEUE_SIZE` | `8192` | Maximum number of events waiting for the writer. |
| `TRICKLE_BATCH_SIZE` | `512` | Maximum events per SQLite transaction. Must not exceed the queue size. |
| `TRICKLE_FLUSH_INTERVAL` | `250ms` | Maximum time before a partial batch is committed. |
| `TRICKLE_INGEST_RATE_PER_MIN` | `120` | Per-IP request budget for `/api/send` and `/api/batch`. `0` disables throttling. |
| `TRICKLE_INGEST_BURST` | `60` | Token-bucket burst for the collection endpoints. `0` reuses the per-minute value. |
| `TRICKLE_MAX_INFLIGHT` | `512` | Concurrent collection requests; excess requests get `503`. `0` disables the cap. |
| `TRICKLE_MIGRATE_BACKUP` | `true` | Snapshot an existing database before pending migrations. A snapshot failure aborts the upgrade. |
| `TRICKLE_MIGRATE_BACKUP_KEEP` | `3` | Pre-migration snapshots kept next to the database (minimum `1`). |
| `TRICKLE_RETENTION_DAYS` | `0` | Delete events and sessions older than this many days. `0` disables cleanup; valid range `0`–`365000`. |
| `TRICKLE_RETENTION_INTERVAL` | `1h` | How often cleanup runs, and how long after startup the first run happens. |
| `TRICKLE_RETENTION_VACUUM_THRESHOLD` | `50000` | Deleted rows since startup or the last `VACUUM` that trigger a space-reclaiming `VACUUM`. `0` disables automatic `VACUUM`. |
| `TRICKLE_ERRORS_ENABLED` | `false` | Store browser exception reports sent by the tracker with `data-errors`. Disabled by default; when off, error requests return a no-op response. |
| `TRICKLE_ERROR_RETENTION_DAYS` | `30` | Delete stored browser errors older than this many days. Independent of `TRICKLE_RETENTION_DAYS`; `0` disables error cleanup. Error cleanup only runs while `TRICKLE_ERRORS_ENABLED=true`, and it also removes `error_issue` status rows that no longer have any events. |
| `TRICKLE_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error`. |
| `TRICKLE_LOG_FORMAT` | `text` | `text` (`key=value`) or `json` (one JSON object per line). |
| `TRICKLE_METRICS_TOKEN` | empty | Bearer token for `/metrics`. When empty, `/metrics` requires an authenticated administrator session. |

Booleans accept the usual Go/strconv forms: `true`, `false`, `1`, `0`, `t`, `f`. An empty value is treated as unset, so leaving a variable empty in Compose uses the default.

### `TRICKLE_SECRET`

When empty, Trickle generates a 32-byte random secret on first start and stores it in the `app_setting` table. Keeping it stable means sessions, visitor identity and two-factor authentication survive restarts.

If you set `TRICKLE_SECRET` explicitly, it overrides the stored value. It must be at least 32 bytes: the secret signs dashboard sessions, so a short or guessable value would let anyone forge an administrator cookie, and Trickle refuses to start instead of silently accepting one. Changing the effective secret invalidates existing dashboard sessions and changes how visitor and session IDs are derived, so existing visitors may be counted again. For a normal single-instance deployment, leaving it empty is the simplest safe choice.

Two-factor TOTP secrets also depend on this secret: each TOTP secret is encrypted at rest with AES-256-GCM under a key derived from `TRICKLE_SECRET` through domain-separated HMAC-SHA256. After `TRICKLE_SECRET` changes, old TOTP secrets can no longer be decrypted:

- A login using a TOTP code for an account with 2FA enabled returns `500` and tells the user to use a recovery code or reset offline. Recovery codes store only a SHA-256 hash and do not depend on the secret, so they still work for login.
- After signing in with a recovery code, the user can disable and re-enable 2FA. Alternatively, run `trickle -reset-2fa <username>` offline to delete the old TOTP secret, recovery codes and pending challenges and revoke all of that user's sessions; password login then works and 2FA can be enrolled again.
- When the variable is left empty, the generated secret lives in the database's `app_setting` table, so backing up and restoring the database preserves it. When `TRICKLE_SECRET` is set explicitly, keep the same value across every instance and backup/restore workflow; see [Backup and restore](deployment.md#backup-and-restore) in the deployment guide.

### `TRICKLE_SESSION_TTL`

Dashboard logins are revocable server-side: each `trickle_session` cookie is a signed token whose `jti` names a row in the `auth_session` table, and a request is accepted only while that row exists, is unrevoked and has not expired. This variable sets how long a new login lasts. The default is `720h` (30 days); the value uses Go duration syntax (`24h`, `720h`), must be positive, and must not exceed `2160h` (90 days). An invalid or over-long value makes Trickle refuse to start. Existing sessions keep the expiry they were issued with; a change applies to logins from then on.

- **Sign out** (`POST /api/auth/logout`) revokes only the session in the current browser.
- **Sign out of all devices** (Account settings, or `POST /api/auth/logout-all`) revokes every session of the account, including the caller's.
- Changing the password or username revokes every old session and issues a new one for the browser that made the change; other browsers get `401`.

Revocations are stored in SQLite (`revoked_at`), so they survive restarts and a copied cookie keeps failing until its original expiry. Restoring an older database backup also restores the session state from that backup, including sessions revoked after it was taken. Expired rows are pruned on login and logout; revoked rows are kept until their original expiry. There is no background cleanup job. Upgrading from a build that predates server-side sessions invalidates existing dashboard cookies once, because old tokens carry no `jti`; users simply sign in again.

### SQLite memory tuning

The write connection has its own page cache, and each read-only connection has one of its own. The worst-case page-cache budget is therefore:

```text
TRICKLE_DB_CACHE_MIB + TRICKLE_DB_READ_CONNS × TRICKLE_DB_READ_CACHE_MIB
```

The defaults are `16 + 4 × 4 = 32 MiB`, down from the earlier fixed 64 MiB writer plus 4 × 8 MiB readers that did not fit the "tens of megabytes" target. SQLite allocates cache pages on demand, so an idle instance uses less than the budget; the budget is the ceiling while queries run. On top of it, allow roughly 15–25 MiB for the Go runtime and HTTP/server state, plus about 8 MiB when the embedded GeoIP country database is enabled.

All three values are read at startup and accepted ranges are documented in the table above. For a small VPS, `TRICKLE_DB_CACHE_MIB=4`, `TRICKLE_DB_READ_CACHE_MIB=1` and `TRICKLE_DB_READ_CONNS=1` reduce the ceiling to 5 MiB. For a large database and busier dashboard, raise the caches (for example `64`/`8`/`4`, a 96 MiB ceiling).

Measured on Linux amd64 against a 72 MB database with 200,000 events and grouped dashboard scans, a small process opening the database used about 21 MiB RSS with `4/1/1`, 27 MiB with the default `16/4/4`, and 33 MiB with `64/8/4`. A full server with the dashboard, GeoIP and HTTP stack adds its own overhead (about 43–46 MiB RSS when newly started on an empty database), so the page-cache settings are only one part of the limit to plan for.

### `TRICKLE_ADMIN_PASSWORD`

This value is consulted only while there are no rows in `app_user`. After the first admin is created, the variable is ignored. To create another admin later:

```bash
docker compose exec trickle trickle -db /data/data.db -create-user admin2
```

or, for a native binary:

```bash
./bin/trickle -db data.db -create-user admin2 -user-password 'a-strong-password'
```

The command prints the generated password when `-user-password` is omitted. Passwords generated by the first-run bootstrap or by `-create-user` (when `-user-password` is omitted) are logged once and mark the account with `mustChangePassword`: the dashboard forces a password change on first sign-in and administrative APIs return `403` until it is completed. An explicitly set `TRICKLE_ADMIN_PASSWORD` / `-user-password` does not set the flag.

### `TRICKLE_METRICS_TOKEN`

`GET /metrics` exposes Prometheus text metrics. Set this variable to a long random value and scrape with `Authorization: Bearer <token>`:

```bash
curl -fsS -H "Authorization: Bearer $TRICKLE_METRICS_TOKEN" http://127.0.0.1:3000/metrics
```

When the variable is empty (the default), `/metrics` is still protected: it only accepts an authenticated administrator session (the dashboard cookie) and returns `401` otherwise. There is no unauthenticated loopback exception, because behind a reverse proxy every request looks local. The token is compared in constant time and is never logged. An administrator session remains valid even when a token is configured. See [Deployment](deployment.md#prometheus-metrics) for a scrape configuration and example alert queries.

### `TRICKLE_SALT_ROTATION`

The salt is part of the derived visitor/session identity:

- `month` (default): a new salt each UTC month.
- `day`: a new salt each UTC day; useful for privacy-sensitive sites but makes month-long unique-visitor counts less meaningful.
- `none`: one stable salt, so visitor history is continuous.

The server salt above always takes part in derivation; the optional client salt (`TRICKLE_ENABLE_CLIENT_SALT`) is layered on top, as described below and in [Tracking](tracking.md#client-session-salt).

### `TRICKLE_ENABLE_CLIENT_SALT`

Off by default (`false`). When enabled, the client salt in the tracker payload (the value from `data-salt` or generated by `data-salt-rotation`, sent as the payload `salt` field) is validated and mixed with the server salt in the session ID HMAC. When disabled, the field is ignored completely and session IDs remain byte-for-byte identical to earlier versions.

- The server trims surrounding whitespace, accepts only ASCII letters, digits and `.`, `_`, `:` and `-`, and truncates valid values to at most 64 bytes. An empty or otherwise invalid salt is ignored as a whole without an error or a dropped event, falling back to the server-salt-only algorithm.
- The client salt stacks with the server-side `TRICKLE_SALT_ROTATION`: a change in either produces a new session. Websites stay isolated by website ID, and cache tokens are bound to the derived session, so old tokens stop matching when the salt changes.
- The raw salt is never written to the database or logs and never appears in an API response; it only enters the session ID derivation as HMAC input.
- The tracker uses a fixed salt via `data-salt` or rotates one from UTC time via `data-salt-rotation` (hourly, daily, weekly or monthly; `data-salt` wins). See [Tracking](tracking.md#client-session-salt) for fields and examples.
- A client salt is not authentication and does not prevent forged requests: anyone can post any `salt` directly to the public collection endpoints. Do not put sensitive data in a salt.

### `TRICKLE_TRUSTED_PROXIES`

`X-Forwarded-For` can be spoofed by clients. Trickle only uses it when the direct peer address belongs to one of these CIDRs. The default is:

```text
127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16
```

This covers a proxy on the same host or on a Docker bridge network. If your proxy connects from a public address, add that exact address or network. Do not add `0.0.0.0/0`; that trusts every client-supplied header.

Set `TRICKLE_CLIENT_IP_HEADER` when the proxy uses a different header, such as `CF-Connecting-IP` behind Cloudflare.

Proxies append the address they connected to, so Trickle reads the forwarding header from right to left and uses the first address that is not itself a trusted proxy. A client-supplied prefix (`X-Forwarded-For: 1.2.3.4` followed by the real address) is therefore ignored, whether the proxy overwrites or appends the header. Keep `TRICKLE_TRUSTED_PROXIES` narrow: any address listed there is also skipped while scanning the header.

### `TRICKLE_QUERY_PARAMS` and `TRICKLE_QUERY_PARAM_ALLOWLIST`

These variables decide what the event `url_query` field keeps at ingestion time. They only affect the page URL query string; `url_path`, the page title, referrer path and custom event properties are unchanged. Attribution markers are always parsed from the original URL, regardless of this policy: the existing `utm_source`, `utm_medium`, `utm_campaign`, `utm_content` and `utm_term` columns, the six ad click IDs `gclid`, `fbclid`, `msclkid`, `ttclid`, `li_fat_id` and `twclid`, plus the AI detection inputs `googsrc` and `oppref`. Only derived results are stored (entry UTM and click ID parameters and the derived `ai_provider`, `ai_channel` and `ai_detection` markers); raw `googsrc` and `oppref` values are never stored. `strip` or an allowlist only removes these parameters from `url_query` and does not disable UTM, click ID or AI attribution; `redact` never redacts `utm_*`. Ad click IDs are still stored in their own attribution columns even when the query string is stripped, so do not put sensitive data in values named like a click ID.

- `all` (default): stores the original query string verbatim, matching the behaviour before this policy existed for upgrade compatibility. Password-reset tokens, OAuth `code`, email tracking parameters and similar values will be stored and shown in the event log, event details, API and CSV exports. Public instances should use `redact` or `strip`.
- `redact`: parses the query string and replaces values of common sensitive parameters with the fixed placeholder `redacted`, keeping parameter names, order and duplicates. Matching is case-insensitive and ignores `_`, `-` and `.` differences (`access_token`, `access-token` and `accessToken` compare alike), and PHP-style array suffixes such as `token[]` are matched by their base name. Common covered names include `token`, `access_token`, `refresh_token`, `id_token`, `code`, `password`, `passwd`, `secret`, `key`, `api_key`, `auth`, `session`, `sessionid`, `sid`, `signature`, `sig`, `otp`, `nonce`, `jwt` and `csrf`, plus names ending in `token`, `password`, `secret`, `key`, `signature`, `sig`, `sessionid` and similar suffixes. `utm_*` parameters are never redacted.
- `strip`: drops the query string entirely (`url_query` is empty). It takes precedence over the allowlist, which is ignored.

`TRICKLE_QUERY_PARAM_ALLOWLIST` is a comma-separated list of parameter names (whitespace ignored, case-insensitive, duplicates collapsed). An unset, empty or comma-only value does not enable filtering. When enabled, only allowlisted parameters are kept and every other parameter is dropped. Its interaction with each mode:

| `TRICKLE_QUERY_PARAMS` | Behaviour with an allowlist |
|---|---|
| `all` | Keeps only allowlisted parameters with their original values; a sensitive name listed explicitly is not redacted. |
| `redact` | Filters to the allowlist first, then redacts sensitive values among the survivors; being allowlisted does not bypass redaction. |
| `strip` | Still drops the whole query string; the allowlist is ignored. |

`redact` and allowlist filtering parse the query string: pairs are separated by `&`, invalid percent-escapes are treated literally instead of failing collection, empty segments are skipped, duplicate keys keep their order, and kept pairs are rebuilt in their original order with canonical URL encoding. With `all` and no allowlist the input is returned verbatim, including malformed escapes.

Example:

```yaml
environment:
  TRICKLE_QUERY_PARAMS: redact
  # Keep only parameters needed for analytics; redact still masks sensitive names.
  TRICKLE_QUERY_PARAM_ALLOWLIST: utm_source,utm_medium,utm_campaign,page,ref
```

The policy applies before events are written and only to events collected afterwards; historical rows, exports and backups are not backfilled or cleaned. To clean existing data, stop writers and edit or purge `event.url_query` manually. The migrations that add AI attribution and ad click IDs perform one-time backfills of derived markers for existing visits, but only use the referrer, UTM, click ID columns and `url_query` values still retained in the database; values previously stripped, redacted away or never stored are not recovered or invented. See [Tracking](tracking.md).

### `TRICKLE_GEOIP_DB` and `TRICKLE_GEOIP_EMBEDDED`

Trickle compiles a country-level database into the binary, so country data works without mounting anything. It is DB-IP Lite (CC BY 4.0) and answers country only: the region and city columns stay empty.

Point `TRICKLE_GEOIP_DB` at a MaxMind-format city database (DB-IP Lite City or GeoLite2 City) to fill region and city too. The file is opened read-only; mount it into the container and set the path:

```yaml
volumes:
  - ./geoip:/geoip:ro
environment:
  TRICKLE_GEOIP_DB: /geoip/GeoLite2-City.mmdb
```

If the configured file cannot be opened, Trickle logs a warning and falls back to the embedded database instead of failing to start.

Set `TRICKLE_GEOIP_EMBEDDED=false` to drop the built-in copy. Country attribution then comes only from `TRICKLE_GEOIP_DB`, and is empty when that is unset. The embedded database adds roughly 4 MiB to the binary and about 8 MiB of resident memory while running.

Refresh the embedded copy when DB-IP publishes a new month:

```bash
node scripts/fetch-geoip.mjs   # current UTC month, or --month 2026-11
make build                     # rebuild so //go:embed picks it up
```

DB-IP Lite is licensed CC BY 4.0. Its attribution is recorded in `NOTICE.md`, which ships with the container and release archives; follow the same requirement if you redistribute the data.

### Settings page: local city database

Top bar → **System settings** → **Local city database** downloads DB-IP Lite City (about 60 MB, no token) and mounts it automatically. A `.mmdb` or `.mmdb.gz` file can be uploaded instead, which suits servers without outbound access. Mounting is hot: sessions collected afterwards carry region and city immediately, and the database survives a restart. Historical rows are never backfilled.

- The index on the right splits the page into **IP geolocation**, **Local city database**, and **Test lookup**, at `#/settings/provider`, `#/settings/local`, and `#/settings/test`.
- Opening the page probes the newest published release in the background (the answer is cached for 15 minutes). When the mounted copy is already the newest month the button reads "Already up to date" instead of downloading the archive again; a separate "Download again" button remains for repairs.
- An interrupted download is resumed: the next attempt continues with an HTTP range request from the bytes already on disk, and the page shows how much is there.
- The file lives in `TRICKLE_GEOIP_DIR` (default `geoip/` next to `data.db`) and is always named `dbip-city-lite.mmdb`; downloads write a `.part` file (with a `.part.json` record naming the release and its ETag) and replace the final file atomically.
- Startup precedence: `TRICKLE_GEOIP_DB` > the managed download > the embedded country database. Only the managed copy can be removed from the settings page.
- The default download source is `https://download.db-ip.com/free/dbip-city-lite-{month}.mmdb.gz`; the "Advanced: release and download source" fields accept an explicit month and a mirror, and the template must contain `{month}`.
- Offline uploads accept a file dropped onto the dashed area or picked with the keyboard; the chosen file shows its name and size, and the upload reports progress with a cancel button.
- Progress, file size, the database build time, and the installed/latest release are shown in the same block; removing the copy falls back to the embedded country database.

Mount the directory as a volume in containers, otherwise a rebuilt container has to download the database again:

```yaml
volumes:
  - ./data:/data          # data.db and geoip/ both live here
environment:
  TRICKLE_DB: /data/data.db
  # TRICKLE_GEOIP_DIR: /data/geoip
```

### System settings: online geolocation

The top bar's **System settings** page configures the instance-wide geolocation source without environment variables. Changes apply immediately to every website:

- **Local database** (default): the embedded DB-IP country database. When `TRICKLE_GEOIP_DB` points at a city database, its region and city values are preferred and no external request is made.
- **IPinfo**: requires a token with city-level access. The free Lite plan returns country only and calls HTTPS. The token is stored unencrypted in `app_setting` inside `data.db`; the API returns a masked hint and never the token itself. Database backups contain the token, so keep the data directory and backups private (the server creates the database with mode `0600`).
- **ip-api.com**: free and tokenless, returns Chinese region/city names, and is limited to roughly 45 requests per minute. Requests use plaintext HTTP, so enabling it requires ticking the explicit confirmation checkbox in the settings page (`allowInsecure: true` in the API). Until confirmed, no HTTP request is sent and lookups fall back to the local database; an existing pre-upgrade `ipapi` setting without the confirmation is paused with a startup warning. The collector falls back to the local database on errors or rate limits.

Online lookups are off by default. When enabled, visitor IPs are sent to the provider, so review your privacy requirements first. Results are cached in memory for 24 hours per IP (failures for 10 minutes), each request times out after 1.2 seconds, and only public IPs leave the process. The settings page's test action verifies the token, quota and province/city response and shows the source that answered.

The online provider is skipped when the local database already returns both region and city. An unreadable setting, an unsupported provider or an IPinfo entry without a token falls back to the local database and logs a warning. The configuration only affects sessions collected afterwards; existing data is not backfilled.

Threat-model note: provider tokens are secrets stored in the SQLite file, not encrypted with an external key. Anyone who obtains `data.db` or a backup can read an IPinfo token; Trickle logs only masked hints and errors, but treat backups and the data volume with the same care as credentials. For stronger isolation, run the instance on a dedicated host/volume or use a token with the minimum provider permissions and revoke/rotate it if a backup leaks.

### GeoIP city database auto-update

Automatic monthly updates are off by default (`TRICKLE_GEOIP_AUTO_UPDATE=false`). When enabled, the server checks the release host at startup and then every `TRICKLE_GEOIP_UPDATE_INTERVAL`. It compares the newest published month with the installed metadata and starts the same resumable download used by the settings page only when they differ; if the current month is not published yet it falls back to the previous published month. Manual and automatic downloads share the same validation path: the `.part` file is checked as a MaxMind database, promoted by atomic rename, and then swapped into the live resolver. Any failure (network, invalid database, checksum mismatch) keeps the currently mounted database and records the error in the task status.

`TRICKLE_GEOIP_SHA256` pins the SHA-256 of the archive **as downloaded from the URL** (for example the `.mmdb.gz` file); it is checked after a complete download and before decompression/validation, and a mismatch removes the partial file. Because the hash changes every month, either update this value when the provider publishes a new release or leave it empty and rely on the MMDB structure validation and HTTPS transport. Uploads via the settings page are not covered by this pin. Interrupted downloads preserve their `.part` file and resume with a Range request when the release is still the same.

### `TRICKLE_QUEUE_SIZE`, `TRICKLE_BATCH_SIZE`, `TRICKLE_FLUSH_INTERVAL`

Collection handlers enqueue events into a bounded channel. When the queue is full, the HTTP handler waits instead of dropping the event, which applies backpressure to the tracker. The writer drains up to `TRICKLE_BATCH_SIZE` events or waits at most `TRICKLE_FLUSH_INTERVAL` before committing a transaction.

The defaults (8192 / 512 / 250ms) are appropriate for a personal site. Increase the queue for bursty traffic; keep `BATCH_SIZE <= QUEUE_SIZE`.

### `TRICKLE_INGEST_RATE_PER_MIN`, `TRICKLE_INGEST_BURST`, `TRICKLE_MAX_INFLIGHT`

The collection endpoints are public by design, so they are throttled per client IP and bounded in concurrency. A request over budget gets `429` with `Retry-After`; a request over the in-flight cap gets `503`. A batch is charged about one extra token per 25 events on top of the request itself, so a single large batch cannot bypass the budget.

The defaults (120/min, burst 60, 512 concurrent) leave normal browsing untouched, including several visitors behind one NAT. Raise the budget for very active sites or busy shared egress addresses. Set the rate to `0` only when a reverse proxy already limits the endpoint.

## Command-line flags

| Flag | Description |
|---|---|
| `-db <path>` | Override `TRICKLE_DB`. |
| `-addr <addr>` | Override `TRICKLE_ADDR`. |
| `-version` | Print the build version and exit. |
| `-check` | Validate configuration, database, schema, embedded dashboard and GeoIP read-only, then exit. |
| `-create-website <name>` | Create a website, print `website_id=<uuid>`, and exit. |
| `-create-user <name>` | Create an admin user and exit. |
| `-user-password <password>` | Password for `-create-user`; generated when omitted. |
| `-backup <path>` | Write a consistent snapshot of the database to `<path>` and exit; the target must not exist. |
| `-list-websites` | List live and soft-deleted websites with ID, domain, event/session counts and state. Supports `-json`. |
| `-reset-password <user>` | Replace a user's password (generated when `-user-password` is omitted), revoke their sessions, and exit. Supports `-json`. |
| `-reset-2fa <user>` | Disable all two-factor authentication for this user (delete the TOTP secret, recovery codes and pending challenges), revoke all their sessions, and exit. Supports `-json`. |
| `-purge-website <id>` | Permanently delete a soft-deleted website and its data (requires `-yes`). Supports `-json`. |
| `-cleanup` | Run one retention cleanup pass using `TRICKLE_RETENTION_DAYS` and exit. Supports `-json`. |
| `-import <path>` | Import an Umami or Plausible event-level export file and exit. Supports `-json`. See [Migrating historical data](migrate-from-umami.md). |
| `-import-format <format>` | Import format: `auto` (default), `umami` or `plausible`. |
| `-import-website <id>` | Force every imported record into one existing Trickle website. |
| `-import-dry-run` | Preview an import (counts, duplicates, warnings) without writing anything. |
| `-import-restart` | Ignore a saved import checkpoint and scan the file from the start; dedup still prevents duplicate events. |
| `-verify <path>` | Check an existing database file's integrity and schema without modifying it. Supports `-json`. |
| `-yes` | Confirm destructive operator commands such as `-purge-website`. |
| `-json` | Emit machine-readable JSON for `-list-websites`, `-reset-password`, `-reset-2fa`, `-purge-website`, `-cleanup`, `-import` and `-verify`. |
| `-migrate-down` | Roll back **all** migrations and exit. Destructive. |

Examples:

```bash
# Create a site before the first start.
docker compose run --rm trickle -db /data/data.db -create-website "My Blog"

# Print the running version.
docker compose exec trickle trickle -version

# Native binary with an explicit database and listen address.
./bin/trickle -db /var/lib/trickle/data.db -addr 127.0.0.1:3000

# Online backup while the server is running (or before an upgrade).
docker compose exec trickle trickle -backup "/data/backups/data-$(date +%F-%H%M%S).db"

# Read-only self-check before starting or after a restore.
./bin/trickle -db /var/lib/trickle/data.db -check

# Operator commands against a live database (they intentionally skip the instance lock).
./bin/trickle -db /var/lib/trickle/data.db -list-websites
./bin/trickle -db /var/lib/trickle/data.db -list-websites -json
./bin/trickle -db /var/lib/trickle/data.db -reset-password admin
./bin/trickle -db /var/lib/trickle/data.db -reset-2fa admin
./bin/trickle -db /var/lib/trickle/data.db -purge-website <id> -yes
TRICKLE_RETENTION_DAYS=90 ./bin/trickle -db /var/lib/trickle/data.db -cleanup -json
./bin/trickle -verify /var/backups/trickle/data-latest.db
./bin/trickle -db /var/lib/trickle/data.db -import umami-export.json -import-dry-run
```

Historical data can be imported offline from Umami or Plausible event exports; see [Migrating historical data](migrate-from-umami.md) for export formats, mapping rules, dry-run, dedup and resume details.

```bash
# (continued) real import after the dry-run looks correct.
./bin/trickle -db /var/lib/trickle/data.db -import umami-export.json
```

The action flags `-backup`, `-create-website`, `-create-user`, `-list-websites`, `-reset-password`, `-reset-2fa`, `-purge-website`, `-cleanup`, `-import`, `-verify`, `-migrate-down` and `-check` are mutually exclusive: each performs one action and exits. `-backup` opens the database without migrating, so it is safe against a live server and captures the schema the running process uses. The backup target must not exist; the command exits non-zero instead of overwriting it. A successful run prints `backup written: <path> (<bytes>)`.

`-migrate-down` drops the schema. Back up the database first; there is no undo.

`-reset-password` revokes all existing dashboard sessions for that user. When the password is generated it is printed once and sets `mustChangePassword=true` so the next login must change it.

`-reset-2fa` is the offline unlock for a lost authenticator or a changed `TRICKLE_SECRET`: it deletes the target user's TOTP secret, every recovery code and unused login challenge, and revokes all of that user's dashboard sessions, so the user can sign in with just the password and enroll 2FA again. It exits non-zero when the user does not exist. The text output is `user_id=...`, `username=...`, `two_factor_reset=true`; with `-json` the payload is `{"userId":...,"username":...,"twoFactorReset":true}`. The command skips the instance lock and works against a live database.

`-purge-website` only accepts websites in the recycle bin and refuses to run without `-yes`; after deleting rows it runs `VACUUM` to release disk space. `-cleanup` is a one-shot retention run (the normal server has its own background scheduler). `-verify` never opens the database read-write and exits non-zero if the file is missing, corrupt or has no Trickle schema.

`-check` prints one line per check with an `OK`, `WARN`, `FAIL`, `SKIP` or `INFO` tag and exits non-zero when a critical check fails. It opens the database read-only and never creates, migrates or modifies it. A missing database file is a warning (it will be created and migrated on first start); a missing embedded dashboard and an unusable optional GeoIP database are also warnings. Invalid configuration, a short `TRICKLE_SECRET`, an unreadable or corrupt database, and a schema newer than the binary are failures.

## HTTP behavior

- `TRICKLE_ADDR=:3000` listens on all interfaces. Use `127.0.0.1:3000` when a reverse proxy on the same host is the only client.
- The server has a 5s read-header timeout and a 60s idle timeout. Read/write deadlines are applied per route: JSON API requests keep a 15s read / 20s write budget, the GeoIP upload endpoint gets 30 minutes for reading and writing, and CSV exports get a 30-minute write budget so long downloads are not cut off.
- Text responses (HTML, JS, CSS, JSON, CSV exports and SVG) are compressed with gzip when the request sends `Accept-Encoding: gzip`, and carry `Vary: Accept-Encoding`. Images, fonts and other already-compressed binaries are served as-is; `gzip;q=0` opts out. `/script.js` pre-compresses the tracker and uses a distinct ETag for each encoding, so `If-None-Match` still returns `304 Not Modified` for the matching variant. `HEAD` responses have no body, and a `304` carries neither a body nor `Content-Encoding`.
- On `SIGINT`/`SIGTERM`, it stops accepting requests, drains the ingest queue, checkpoints WAL, and exits. HTTP shutdown has its own 10s budget and the ingest drain gets a separate 30s budget. Compose allows 30 seconds for this.
- `/healthz` is the minimal liveness endpoint: it returns `200 {"ok":true}` as long as the process can answer HTTP and performs no dependency checks, so a database outage does not trigger a restart loop. `/readyz` is the readiness endpoint: it checks the SQLite ping, schema/migration version, ingest queue depth and recent write failures, returns `503` when a check fails, and never includes file paths, configuration values or raw errors. Container health checks use `/readyz`; liveness probes should use `/healthz`.
- `GET /metrics` serves Prometheus text format (see [API](api.md#45-metrics) and [Deployment](deployment.md#prometheus-metrics)). It is protected by `TRICKLE_METRICS_TOKEN` or an administrator session.

## Data lifecycle

- Schema migrations run automatically at startup. Before applying pending migrations to an existing database, Trickle writes a snapshot next to it: `<database>.pre-migrate-<current schema version>-<YYYYMMDD-HHMMSS>.bak` (the timestamp is UTC). Only the newest `TRICKLE_MIGRATE_BACKUP_KEEP` snapshots (default 3) are kept; older ones with the same database name are deleted. New databases and databases with no pending migrations are never snapshotted. If the snapshot cannot be written (read-only directory, disk full, or a non-file at the target path), startup fails with a clear `pre-migration backup ... failed (upgrade aborted)` error and the schema is left unchanged; fix the cause and restart. Set `TRICKLE_MIGRATE_BACKUP=false` to disable automatic snapshots.
- Online backups use `trickle -backup <path>`: it writes a consistent snapshot with `VACUUM INTO` while the server keeps writing, without running migrations. Backups are standalone SQLite files; retention never modifies them, and restoring an older backup brings back rows that were cleaned up since it was taken. The backup file is created with mode `0600`.
- Timestamps are UTC Unix seconds in SQLite; the dashboard displays them in the website's IANA timezone. Range presets such as Today/This month, the custom date picker, chart buckets, and export range labels all use that timezone instead of the browser's timezone. The exception is `share_link.expires_at`, which is stored in Unix milliseconds to match the share API contract.
- Deleting a website is a soft delete: it disappears from the dashboard and API, but its rows remain in the database. Soft-deleted website rows are not purged automatically; their events and sessions age out under the same retention setting as every other row.
- Automatic retention is off by default. With `TRICKLE_RETENTION_DAYS=N`, the cleanup job deletes events older than N days (`created_at < now - N*24h`), then sessions older than the same cutoff that are no longer referenced by a remaining event. Rows are removed in short batches (2000 by default) with a pause between batches so ingestion keeps getting turns on the single write connection. It runs once shortly after startup and then every `TRICKLE_RETENTION_INTERVAL` (default `1h`). Status, pause, and resume are available under **System settings → Data retention and storage** and through the API; the pause flag is stored in `app_setting` and survives restarts. A paused job starts no new run, and an in-flight run stops after its current batch. Cleanup never touches websites or backups.
- Browser error retention runs independently (only while `TRICKLE_ERRORS_ENABLED=true` and `TRICKLE_ERROR_RETENTION_DAYS>0`): after deleting expired `error_event` rows it also removes `error_issue` status rows that no longer have any events; fingerprints with remaining events keep their status. Disabling error monitoring does not delete existing data.
- Disk reclamation: SQLite keeps freed pages in the database file. When the cumulative number of deleted rows since startup or the last `VACUUM` reaches `TRICKLE_RETENTION_VACUUM_THRESHOLD` (default `50000`), the cleanup ends with `VACUUM` plus a WAL-truncating checkpoint so the file shrinks. `VACUUM` blocks the single write connection for its duration (ingest waits and very large databases can take seconds), so it is deliberately threshold-based and never runs after every cleanup. Set the threshold to `0` to disable automatic `VACUUM` and run it yourself during a maintenance window if you prefer. Backups are not affected by `VACUUM`.
- There is no built-in scheduler for backups in this release. Run `trickle -backup <path>` from cron or a systemd timer with a fresh timestamped target, and copy the files off the host. See [Deployment](deployment.md#backup-and-restore).
- Dashboard sessions live in `auth_session`. Expired rows are removed on the next login or logout; revoked rows stay until their original expiry. There is no background cleanup job.
- WAL mode requires local disk. Do not put the database on NFS, SMB, or a network block device that does not provide shared-memory semantics.
- Run exactly one Trickle process per database. Multiple writers are not supported.

## Read-only share links

Share links (`/api/websites/{id}/shares`, public `/api/public/share/{token}` routes) are a read-only projection of one website's aggregate analytics.

- **Scope and data boundary.** Public share endpoints return only aggregate stats, time-series buckets and grouped metric values. They never expose event or session detail, custom event properties, visitor/session IDs, IP clues or CSV export, and none of the admin detail endpoints exist under the public prefix. Saved filters are validated at creation and enforced server-side on every query; callers cannot pass their own filters to widen the scope. A password grant is bound to one share and lasts one hour.
- **Secrets.** The token is `trickle_sh_` + 32 random bytes; only its SHA-256 hash is stored. The full URL is returned once on create/rotate and is never retrievable again. Password hashes use the same PBKDF2-SHA256 scheme as the admin account. Rotating replaces the token hash, so the old URL stops resolving immediately, and the list UI shows only a display prefix.
- **Revocation and expiry.** Revocation and expiry are checked on every public request without a response cache, so both take effect immediately (`410`). Revoked and expired rows remain in the share list for auditing until the website is physically deleted (the foreign key cascades). There is no automatic purge job for old share rows. `last_used_at` is recorded on successful access with at most one write per link per minute.
- **Transport.** Public share requests use no dashboard cookie; links contain the bearer token, so serve Trickle over HTTPS and avoid logging full URLs at the reverse proxy. Behind a TLS-terminating proxy, set `TRICKLE_COOKIE_SECURE=true` and forward `X-Forwarded-Proto` so generated share URLs use `https`.

## Logging

Logs go to stderr. `TRICKLE_LOG_LEVEL` defaults to `info` and stays deliberately quiet, so an operator only sees what needs attention. `TRICKLE_LOG_FORMAT` selects the handler: `text` (the default, structured `key=value`) or `json` (one JSON object per line for log collectors such as Loki, Fluent Bit or the Docker json-file driver).

- startup and shutdown, the first-run generated password, and every warning or error;
- a request that fails (`4xx`/`5xx`) or takes longer than one second, with method, path, status, duration, the resolved client IP and `request_id`;
- a collection request whose hostname matches no website domain, as one `unconfigured website domain` warning with the host, page path (query string removed) and client IP; each host is logged at most once every 30 seconds;
- successful requests, at `debug` only.

Every response carries `X-Request-ID`. A well-formed inbound value (`A-Z`, `a-z`, `0-9`, `-`, `_`, `.`, `:`; at most 128 characters) is reused so one id can span a reverse proxy and Trickle; otherwise a random 128-bit hex id is generated. Log lines use the same value as `request_id`, and JSON error responses include it as a top-level `requestId` field alongside the unchanged `error.code` / `error.message` envelope.

With `TRICKLE_LOG_FORMAT=json` the same records are one JSON object per line:

```json
{"time":"2026-12-23T12:00:00Z","level":"WARN","msg":"http","method":"GET","path":"/api/websites","status":401,"duration_ms":1,"ip":"203.0.113.9","request_id":"4f9c2a7b0d1e4f6a8b3c5d7e9f0a1b2c","peer":"172.18.0.1"}
```

```bash
docker compose logs -f trickle
```

Use `TRICKLE_LOG_LEVEL=debug` temporarily when diagnosing collection or database problems; it also prints one line per request. Debug logs can include request metadata, so avoid leaving them enabled on a busy public instance.
