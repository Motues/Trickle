# Changelog

All notable changes to Trickle are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and releases use [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.6] - 2027-01-02

### Added

- Dashboard accounts now support two-factor authentication with TOTP and recovery codes, including enrollment, confirmation, disabling, regeneration, and 2FA login. TOTP secrets are encrypted at rest, steps cannot be replayed, failures are throttled per account, and migration 14 adds the related tables.
- Added operator command `-reset-2fa <username>` to disable 2FA for one account by deleting its TOTP secret, recovery codes, and pending challenges and revoking all sessions. It supports `-json` and works against a running database.
- Browser error monitoring now has issue statuses `unresolved`, `resolved`, and `ignored`, with environment/status filters and admin status updates. Status only affects filtering and display, collection continues, and migration 15 adds `error_issue`.
- Added optional client session salt via `TRICKLE_ENABLE_CLIENT_SALT`, off by default. When enabled, the tracker salt is mixed with the server salt for session derivation; raw salts are never stored, logged, or returned.
- Added a UTM report page with five UTM tabs, search, pagination, empty states, and row-click filtering. It shares date range, timezone, segments, and filters with the overview and reuses the metrics API.
- Completed the filter builder with `query`, `title`, `distinct_id`, session properties, AI fields, entry/exit page fields, `not_contains`, and `match=all|any`. Saved segments and share links persist `match`, the shared FilterBuilder appears on multiple report pages, and migration 16 adds the column.
- Added AI traffic detection and reporting for 13 AI providers using entry referrers, UTM, `googsrc`, and `oppref`. The main channel report adds `LLM`, and the new AI page/API shows AI visitors, share, bounce rate, duration, trend, and breakdowns; migration 17 adds the columns.
- Added previous-period and year-over-year comparison via `compare=prev|yoy` on stats, pageviews, overview, and public share analytics. In-progress ranges align to local day/month/year, invalid values return 400, and the overview adds a comparison selector.
- Added identified visitor profiles that link sessions within one website by distinct ID and return aggregates, paginated sessions, and a merged event timeline. A new visitor page shows the profile, session details link to it, and migration 18 adds a partial index.
- Added a More Reports page covering entry pages, exit pages, screen, language, and hostname. It supports search, pagination, row-click filtering, empty states, and deep links, reusing the metrics endpoint.
- Added typed event-property analysis API and panel showing occurrence count, distinct visitors, detected type, value distribution, numeric stats, and trend. Value rows can apply or remove property filters, and responses are cached for 30 seconds.
- Added ad click ID attribution for `gclid`, `fbclid`, `msclkid`, `ttclid`, `li_fat_id`, and `twclid`. IDs are derived from the original URL even when stripped, are exposed as filters, metrics, event JSON/CSV fields, and a UTM tab group, and migration 19 adds the columns.
- Added aggregate CSV export for the overview KPI summary plus TopN boards, or all matching rows of one dimension/UTM report. It reuses BOM, formula-injection protection, and abort-on-write-error behavior, with downloads on Overview, UTM, and Reports pages.
- Added single-session deletion API so admins can delete a session's events, errors, session row, orphaned visit_source rows, and error-issue statuses in one transaction. The ingestion queue is flushed first, UV and headline metrics are recomputed immediately, and public shares reflect the deletion.
- UI refinements: overview KPI cards now show sparklines, trend bars can be pinned and zoomed, and the top bar switches 12/24-hour formatting globally. The time format is stored in `localStorage` and defaults to 24-hour.
- Added an OpenAPI 3.1 description and a generated Go read-only client covering the read-only HTTP surface, aggregate export, and realtime SSE. A route-coverage test guards drift, and README/API guides list the token-readable endpoints.

### Changed

- `POST /api/auth/login` now returns `200 {"twoFactorRequired":true,"challenge":...}` without a session cookie for 2FA-enabled accounts, and login must finish at `/api/auth/login/2fa`. Accounts without 2FA still get 204, second-factor failures count toward login limits, and a per-account limiter caps failures at 5 per 15 minutes.
- The errors API now returns an `environments` breakdown and each group's `status`, and error detail occurrences include `sessionId`. The dashboard exposes the new filters and issue-status actions.
- Changing `TRICKLE_SECRET` now makes stored TOTP secrets undecryptable, so TOTP login returns 500 and requires a recovery code or `-reset-2fa`. Recovery codes still work, and backups/restores must keep the same secret or rely on the auto-generated database secret.
- Attribution privacy boundaries are now explicit: `utm_*`, `googsrc`, and `oppref` are always derived from the original URL even under strip or allowlist modes. Only derived entry UTM and AI markers are stored, raw `googsrc`/`oppref` values are not, and `redact` never masks `utm_*`.
- Public share metadata includes the saved `match` mode, and `compare` now supports `prev|yoy` while invalid values still return 400. API, configuration, and tracking docs cover the new filter fields, comparison windows, visitor profiles, report dimensions, property analysis, and migration effects.
- The dashboard now opens filters and saved segments from one Filters button in the site header, with active filters and segments shown as chips. Saving is disabled with a hint when no filter exists, and overview CSV export moved into header actions.
- Native `<select>` and `datetime-local` inputs in the dashboard were replaced by the in-house select menu and date-time picker, covering annotations, filter rules, saved segments, share links, and API token expiry.

### Fixed

- Dashboard pagination controls now wrap on narrow viewports, so the English Sessions and Events pages no longer overflow horizontally on phones.
- Error retention cleanup now removes `error_issue` status rows with no remaining events, so a later recurrence starts as a new `unresolved` issue.
- The site settings page no longer shows a stray divider above its first section.
- The Vite development proxy now preserves the browser's Host header, so API CSRF checks pass when the dashboard and API run on different local ports.
- Updated `golang.org/x/net` and `golang.org/x/crypto` to pick up upstream security fixes.

## [0.1.5] - 2026-12-27

### Added

- Visit-level source attribution records the first external referrer of each visit and credits it to the whole visit. The overview referrer and channel dimensions, channel classification, the referrer filter, event and session lists, session search, and CSV export use the attributed entry source, while raw referrer columns keep their original values. Migration 13 backfills existing visits from their earliest external referrer, and retention, website reset, and website purge clean up attribution rows.
- Tracker unit tests (Vitest with jsdom) cover SPA pageview handling, bfcache restores, event data normalization, error reporting, and click navigation. CI runs them in a dedicated Tracker job, and `make tracker-test` runs them locally.
- Tracking code switches in website settings toggle `data-performance`, `data-errors`, `data-do-not-track`, `data-exclude-search`, and `data-exclude-hash` in the generated snippet. They affect only the copied snippet and reset when switching websites.
- Browser error reports carry the page hostname, so websites resolved by domain record errors without `data-website-id`.
- The API token expiry field uses an in-house date-time picker instead of the browser's native `datetime-local` input.

### Changed

- Tracker SPA navigation debounces pageviews, coalesces rapid route changes, does not count a return to the last committed page, flushes pending pageviews when the page is hidden, and counts bfcache restores as new pageviews. Click tracking waits for application click handlers, skips downloads, named targets, modifier clicks, and in-page anchors, and holds same-tab navigation for at most one second.
- Tracker collection requests time out after 10 seconds, failed responses no longer overwrite cached state or `disabled`, `beforeSend` exceptions no longer reject `track()`, and loading a second copy of the script installs no duplicate listeners.
- Custom event data is normalized in the browser to the documented limits: numbers round to at most 4 decimals, strings truncate at 500 characters, arrays serialize to at most 500 characters, objects keep at most 50 properties and 32 levels of nesting, circular references become `[Circular]`, and serialized data stays within 8 KB by dropping excess properties.
- Performance events contain Core Web Vitals only, skip empty samples, and no longer include the unused `duration` field.
- The website navigation lists Events and Sessions before Vitals and Errors, and segment form controls share a consistent height.

### Fixed

- Error events from websites using domain matching resolve to the right website when no `data-website-id` header is sent.
- Tracker initialization no longer requires a `data-website-id` when `window.umamiConfig` provides `hostUrl`; automatic pageviews, declarative clicks, and performance collection initialize independently.

## [0.1.4] - 2026-12-23

### Added

- Saved segments (site or global filter sets) with a dashboard picker, plus previous-period trend overlay on the overview chart that matches the KPI comparison windows. Deployment/release/marketing annotations can be managed on the overview page and are hidden from public shares unless a share opts in.
- Outbound webhook notifications with per-endpoint HMAC-SHA256 signing, subscribed event types (daily/weekly summaries, write/GeoIP/disk/database alerts and traffic spikes), timeout/retry policy, redacted delivery logs, one-time secret reveal/rotation and test sends.
- Offline Umami/Plausible export importer CLI (`-import`, `-import-dry-run`, `-import-website`, `-import-restart`) with site matching/auto-creation, session/event/UTM/custom-property mapping, deduplication and checkpoint resume; see `docs/en/migrate-from-umami.md`.
- Optional browser error monitoring (off by default): `TRICKLE_ERRORS_ENABLED` stores scrubbed error events with rate limiting, deduplication, separate retention (`TRICKLE_ERROR_RETENTION_DAYS`), fingerprint aggregation and an Errors dashboard page.
- Traffic filter rules (IP/CIDR, path prefix, country, user-agent) with site/global scope, priority ordering, include/exclude actions, preview counts and immediate collector cache invalidation.
- Website recycle bin: `DELETE /api/websites/{id}` soft-deletes a website, and `GET /api/websites/deleted`, `POST /api/websites/{id}/restore` and `POST /api/websites/{id}/purge` list, restore and permanently delete it. The dashboard has a matching recycle-bin view; purging removes the website's events, sessions, share links and scoped API tokens and reclaims disk space.
- Cursor pagination for the events and sessions lists (`cursor`/`nextCursor` keyset mode, with the legacy `page`/`pageSize` offset mode kept), session search, and custom-event property filtering (`prop.<key>`) backed by a property browser endpoint (`GET /api/websites/{id}/properties`).
- Realtime dashboard updates over Server-Sent Events (`GET /api/websites/{id}/realtime/stream`), with polling as a fallback.
- Generated first-run and `-create-user` passwords now set `mustChangePassword`: the dashboard forces a password change on first sign-in and administrative APIs stay locked until it is complete. `-reset-password <user>` resets a password and revokes that user's sessions.
- GeoIP city-database auto-update (`TRICKLE_GEOIP_AUTO_UPDATE`, `TRICKLE_GEOIP_UPDATE_INTERVAL`, optional archive pin `TRICKLE_GEOIP_SHA256`) and an explicit `allowInsecure` confirmation before ip-api.com plaintext HTTP lookups.
- Operator CLI commands `-list-websites`, `-reset-password`, `-purge-website`, `-cleanup`, `-verify`, and the `-json`/`-yes` flags.

### Changed

- A serving process now holds an exclusive `<database>.lock` file; a second server on the same database exits with a clear error. Short-lived maintenance commands deliberately skip the lock.
- SQLite page-cache defaults are reduced to a 32 MiB ceiling and can be tuned with `TRICKLE_DB_CACHE_MIB`, `TRICKLE_DB_READ_CACHE_MIB` and `TRICKLE_DB_READ_CONNS`.
- The example Compose service runs with a read-only root filesystem, a tmpfs `/tmp`, dropped capabilities and `no-new-privileges`.

### Fixed

- SQLite file URIs now escape the whole database path, so paths containing `#`, `?`, `%` or non-ASCII characters open correctly.

## [0.1.3] - 2026-12-13

### Added

- The dashboard is now available in English as well as Simplified Chinese. The first visit follows the browser language, a language menu in the top bar (and on the sign-in page) switches instantly, and the choice is remembered per browser. Numbers, compact chart labels, month and weekday headings, country names, and dashboard-side error messages follow the active language.
- System settings live in the top bar next to the websites tab rather than in the account menu.
- The world map projects with Miller cylindrical instead of plate carrée, so high latitudes are no longer stretched.
- The world map carries the South China Sea nine-dash line, and the Paracel / Spratly groups and Scarborough Reef are marked as points.
- System settings can download the DB-IP Lite City database (~60 MB) and mount it automatically, upload an offline `.mmdb`/`.mmdb.gz` file, point the download at a mirror, and remove the managed copy again. Lookups switch over without a restart and the database survives restarts.
- System settings checks the newest published release (`GET /api/settings/geoip/local/latest`), shows the installed and latest month, and skips the download when the mounted copy is already current. `force` on `POST /api/settings/geoip/local/download` re-downloads anyway.
- Interrupted city-database downloads resume with a `Range` request instead of starting over; the page offers "continue" with the bytes already on disk.
- The offline upload uses a drag-and-drop area with file name, size, upload progress, and a cancel button.

### Changed

- `TRICKLE_GEOIP_DIR` (default `geoip/` next to the database) sets where the managed city database is stored. Startup precedence is `TRICKLE_GEOIP_DB`, then the managed copy, then the embedded country database.
- The system settings page is split into three sections (`#/settings/provider`, `#/settings/local`, `#/settings/test`) with an index pinned to the right edge instead of one long page.

## [0.1.2] - 2026-12-13

### Added

- System settings page (`#/settings`) for instance-wide IP geolocation. It can switch between the local database, IPinfo, and ip-api.com, store an IPinfo token server-side, and test a lookup with the saved configuration. `GET`/`PUT /api/settings/geoip` and `POST /api/settings/geoip/test` back it.
- Online geolocation lookups can fill region and city when the local database is country-only. Results are cached per IP, requests time out quickly, and any provider failure falls back to the local database.
- Overview rankings for region and city, so province/city data is visible and filterable alongside the existing dimensions.

### Changed

- The visitor world map uses a flat equirectangular projection and supports wheel/button zoom and drag panning. Taiwan, Hong Kong, and Macao are drawn as part of China, their metrics are aggregated into CN, and their labels use the "中国台湾/中国香港/中国澳门" wording.
- Custom time ranges now use an in-house calendar popover with one clickable range trigger, start/end date selection, minute-precise time fields, and keyboard navigation. The browser's native `datetime-local` pickers are gone.
- All dashboard tables (events, sessions, and websites) share the same left-aligned header and cell layout, padding, hover treatment, and numeric typography.
- Region and city values are truncated at 64/96 bytes instead of 20/50, so Chinese province names are no longer cut mid-name.
- A collection request whose hostname matches no configured website domain logs one warning per host every 30 seconds, with the host, page path, and client IP.

## [0.1.1] - 2026-12-12

### Added

- Visitor map on the overview page: every country is colored by visitor volume, hovering shows visitors/pageviews, and clicking a country filters the dashboard. Countries are labelled with the browser's `Intl.DisplayNames` data.
- A country-level GeoIP database (DB-IP Lite, CC BY 4.0) is now embedded in the binary, so country data and the map work without mounting `TRICKLE_GEOIP_DB`. Set `TRICKLE_GEOIP_EMBEDDED=false` to opt out; refresh the copy with `node scripts/fetch-geoip.mjs`.
- Account page (`#/account`), reachable from the user menu, for renaming the signed-in user and changing the password. `PATCH /api/auth/me` backs the rename; like a password change, it invalidates other sessions.
- New-site dialog is one click away from every page through a "新建站点" button in the top bar.

### Changed

- Access logging is quieter: successful requests are logged at `debug` only, while failures, server errors and requests slower than one second remain at `warn`/`error`. `TRICKLE_LOG_LEVEL=debug` still prints every request.
- Access log lines record the resolved client IP (`ip`) instead of the raw TCP peer, and add `peer` only when it differs, so a reverse proxy that does not forward the client address is visible instead of silently replacing it.
- Scrollbars use a themed, rounded thumb, and the root reserves the scrollbar gutter so navigating between short and long pages no longer shifts the layout.
- The top-right user area is a menu with "账户设置" and "退出登录".

### Documentation

- Reverse-proxy guidance for the common "every visitor is 172.18.0.1" case, including how to read `ip`/`peer` from a debug log.
- GeoIP, logging and API references updated for the embedded database, the new log policy and `PATCH /api/auth/me`.

## [0.1.0] - 2026-12-11

### Added

- Single Go binary that embeds the Vue dashboard and the Umami v3.5.1 tracker.
- SQLite-backed event ingestion with a bounded queue, batching, and graceful shutdown.
- Login, session cookies, CSRF protection, login rate limiting, and password changes.
- Website management with optional domain-based resolution, so `data-website-id` can be omitted.
- Overview, realtime, events, sessions, and settings views with filters, CSV export, and a dark theme.
- Docker images for `linux/amd64` and `linux/arm64`, published to Docker Hub and GitHub Container Registry, plus a Compose example.
- Linux and Windows release archives (`amd64` and `arm64`) with the dashboard, tracker, migrations, and API embedded, published to GitHub Releases together with a `SHA256SUMS` file.
- English and Chinese release documentation.

### Changed

- The Compose example no longer ships a default administrator password; leaving `TRICKLE_ADMIN_PASSWORD` empty generates a random password and logs it once.
- Collection endpoints may now answer `429` (per-IP budget) or `503` (in-flight ceiling); see `TRICKLE_INGEST_RATE_PER_MIN`, `TRICKLE_INGEST_BURST` and `TRICKLE_MAX_INFLIGHT`.
- Release builds the dashboard once and share it between the container image and the native archives. The Dockerfile now embeds a prebuilt `web/dist` instead of building the frontend itself: run `make web-build` before `docker build`, or use `make docker`.
- The dashboard and vendored tracker builds use pnpm instead of npm. Dependencies are pinned by `web/pnpm-lock.yaml` and `tracker/pnpm-lock.yaml`, and each `package.json` pins the pnpm version for `corepack`.

### Fixed

- Switching themes no longer animates controls through a grey midpoint: the dashboard now repaints in a single frame, so the dark-mode dropdown triggers, buttons and inputs go straight from light to dark instead of flashing grey.

### Security

- Read the forwarding header from the trusted end of the chain, so a client-supplied `X-Forwarded-For` prefix can no longer spoof the client address, bypass the login throttle, or poison visitor identity and GeoIP data.
- Bound failed logins globally in addition to the per-IP lockout, so rotating addresses cannot brute-force the dashboard indefinitely.
- Throttle the public collection endpoints per IP, cap concurrent collection requests, and log rejected batch items once per request instead of once per item.
- Neutralise spreadsheet formula injection in CSV exports.
- Send `Content-Security-Policy`, `X-Frame-Options`, `Referrer-Policy` and `Permissions-Policy` headers, plus HSTS when the cookie is marked Secure; this also blocks clickjacking the dashboard.
- Require `TRICKLE_SECRET` to be at least 32 bytes and keep the database file private (`0600`).
- Report only the database file name from the unauthenticated `/healthz`.
- Require Go 1.26.12 for its standard-library security fixes and scan for known vulnerabilities in CI.
