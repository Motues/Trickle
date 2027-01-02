# Changelog

All notable changes to Trickle are documented here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and releases use [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.6] - 2027-01-02

### Added

- Two-factor authentication for dashboard accounts: TOTP (RFC 6238, 6 digits, 30-second period, one step of clock skew) and 10 one-time recovery codes. Accounts can enroll with a QR code or manual secret, confirm enrollment, disable 2FA, and regenerate recovery codes through the `/api/auth/2fa` endpoints, and log in with a password plus a TOTP or recovery code at `POST /api/auth/login/2fa`. TOTP secrets are encrypted at rest with a key derived from `TRICKLE_SECRET`, TOTP steps cannot be replayed, and verification failures are throttled per account. Migration 14 adds `user_totp`, `user_recovery_code` and `auth_challenge`; enabling, disabling or regenerating recovery codes revokes the account's other sessions and refreshes the current browser's cookie.
- Operator command `-reset-2fa <username>` (supports `-json`) disables two-factor authentication for one account by deleting its TOTP secret, recovery codes and pending login challenges, and revokes all of its sessions. It skips the instance lock and works against a running database, reporting `two_factor_reset=true`.
- Error triage statuses for browser error monitoring. Migration 15 adds `error_issue` with per-website fingerprint statuses `unresolved`, `resolved` and `ignored`, backfilling existing fingerprints as `unresolved`. `PATCH /api/websites/{id}/errors/{fingerprint}` changes an issue status (administrator sessions only), and `GET /api/websites/{id}/errors` gains `environment` and `status` filters. Changing a status only affects filtering and display; collection continues, new occurrences never reopen or overwrite a resolved or ignored issue, and error retention cleanup removes issue rows that no longer have events.
- Optional client session salt through `TRICKLE_ENABLE_CLIENT_SALT` (off by default). When enabled, the tracker's validated `salt` payload is mixed with the server salt for session derivation; when off it is ignored and session IDs stay unchanged. Raw salts are never stored, logged or returned, and server-side salt rotation and website isolation are unchanged. The tracking guide now documents the tracker's `data-distinct-id`, `data-salt`, `data-salt-rotation`, `data-release` and `data-environment` options, `window.umamiConfig`, and the privacy boundaries.
- UTM report page (`#/websites/:id/utm`) with five tabs for `utm_source`, `utm_medium`, `utm_campaign`, `utm_content` and `utm_term`, showing pageviews and visitors with search, pagination and empty states. Clicking a row applies or removes its filter; the page shares the date range, website timezone, segments and filter chips with the overview and links back to it with filters preserved. It reuses the existing `metrics` API and cache.
- Completed filter builder: new `query`, `title`, `distinct_id`, session-property `sprop.<key>`, AI `ai_provider`/`ai_channel`/`ai_detection` and `entry_page`/`exit_page` fields, the `not_contains` operator, and `match=all|any` combining only the filter group while time/site/search stay AND. Saved segments and share links persist their own `match` (migration 16, old rows default to `all`); public share queries reject caller-supplied `filter` or `match` and enforce the saved mode. A shared FilterBuilder with add/remove conditions, property-key entry, AND/OR switching and chips now appears on the Overview, UTM, Vitals, Events, Sessions, AI traffic and visitor pages, and the selected filters and match mode follow the site across pages.
- AI traffic detection and report: a server-side table of 13 AI providers (ChatGPT, Claude, Copilot, DeepSeek, Doubao, Gemini, Grok, Kimi, Le Chat, Meta AI, NotebookLM, Perplexity, Qwen) classifies visits from entry referrers, `utm_source`, Google's `googsrc=ai-*` and ChatGPT's `oppref` with referrer precedence, conflict and detection-method tracking. The main channel report adds `LLM` for AI assistants (AI search remains `Organic Search`, paid AI maps to `Paid Search`), while the new AI traffic page (`#/websites/:id/ai`) and `GET /api/websites/{id}/ai` show AI visitors/visits, share of visits, bounce rate, average visit duration, trend and provider/entry-page/channel/detection breakdowns with click-through filters. Migration 17 adds entry UTM and derived AI columns to `visit_source` and `event` plus an idempotent backfill marker; historical backfill only uses referrer/UTM/query values still in the database and never invents stripped markers.
- Previous-period and year-over-year comparison: `compare=prev|yoy` on `/stats`, `/pageviews`, `/overview` and public share analytics, with `comparisonRange` on stats and a matching range inside the pageviews comparison series. Historical `prev` keeps the old equal-length shift; a range ending within five minutes of server time is in progress, aligns `prev` to the previous local day/month/year (custom ranges keep the equal shift), shifts `yoy` by local calendar year (Feb 29 to Feb 28) and compares the elapsed duration rounded down to whole hours (under one hour keeps the actual duration). Invalid `compare` values return `400` on dashboard and public endpoints. The overview adds a comparison selector and labels KPI deltas and trend overlays consistently for previous period or last year.
- Identified visitor profiles: `GET /api/websites/{id}/visitors?distinctId=...` links sessions only within one website by distinct ID, returning aggregate totals, paginated linked sessions and a merged event timeline ordered newest first. Empty IDs create no profile, sessions and UV counts are not merged, and the distinct ID is an outer AND constraint that `match=any` cannot widen. A new visitor page (`#/websites/:id/visitors?distinctId=...`) shows the profile, and session details offer a link to the associated visitor; migration 18 adds a partial session index for lookups.
- More reports page (`#/websites/:id/reports`) covering entry pages, exit pages, screen, language and hostname with search, pagination, row-click filtering, empty states and `?type=...&filter=...` deep links, reusing the existing metrics endpoint, shared filters, segments and date range.
- Typed event-property analysis: `GET /api/websites/{id}/properties/analysis` and an analysis panel in the Events property browser show occurrence count, distinct visitors, detected type (string, number, boolean, date, array, object, mixed), raw type counts, value distribution with top 100 plus an Other bucket, numeric min/max/avg/sum with numeric and non-numeric sample counts, and a zero-filled trend. Value rows apply or remove the existing `prop.<key>` filter; the endpoint reuses the properties endpoint's value semantics and caches responses for 30 seconds.
- Ad click ID attribution: migration 19 adds raw and entry-attribution columns for `gclid`, `fbclid`, `msclkid`, `ttclid`, `li_fat_id` and `twclid`. The collector derives them from the original URL even under `strip`, `redact` or an allowlist, stores only the recognized IDs, and keeps the existing query-string policy for `url_query`; existing rows are backfilled once from retained columns and `url_query` without inventing stripped values. The six IDs are filter fields and metric types using visit-entry attribution with a raw fallback, appear as six event JSON fields and event CSV columns, and have their own tab group on the UTM report. Channel classification is unchanged, and the configuration, tracking and API guides document the privacy boundaries.
- Aggregate CSV exports: `GET /api/websites/{id}/export/aggregate` streams either the overview KPI summary plus the ten dimension TopN boards (`report=overview`, with optional `compare`) or every matching row of one dimension/UTM report (`report=metrics&type=...`, ignoring pagination limits) under the current range, filters, match mode and search. It reuses the UTF-8 BOM, formula-injection protection, pre-header validation and abort-on-write-error behaviour; the Overview, UTM and Reports pages now offer current-filter CSV downloads.
- Single-session deletion for privacy requests: `DELETE /api/websites/{id}/sessions/{sessionId}` (administrator cookie, CSRF header, read-only tokens rejected) removes the session's events, browser errors, session row, visits' `visit_source` rows that no longer back any event, and orphaned error-issue statuses in one transaction, after flushing the ingestion queue. The session drawer offers a confirmed delete action. UV and other headline metrics are recomputed from the remaining rows immediately, and public shares reflect the deletion; the cascade, UV rules and SQLite/backup erasure limits are documented.
- UI refinements: the overview KPI cards show sparklines backed by a zero-filled `kpiSeries` in the overview response (computed from events on read, no schema change); trend bars can be clicked or tapped to pin their numeric tooltip, double-clicked or zoomed from the tooltip to the bucket range, and the top bar switches 12/24-hour time formatting globally (stored in `localStorage`, default 24-hour).
- OpenAPI 3.1 description (`docs/openapi.yaml`) and a generated Go read-only client (`client/`) covering the read-only HTTP surface, including the aggregate export and realtime SSE endpoint. A route-coverage test guards drift, and the README/API guides list the complete token-readable endpoint set.

### Changed

- `POST /api/auth/login` now returns `200 {"twoFactorRequired":true,"challenge":...}` without a session cookie for accounts with two-factor authentication enabled; clients must finish the login at `POST /api/auth/login/2fa`. Accounts without 2FA keep the `204` cookie response. Failed second-factor verifications count toward the existing per-IP and global login limiter, and a separate per-account limiter caps failures at 5 per 15 minutes.
- `GET /api/websites/{id}/errors` now returns an `environments` breakdown and each group's current `status`; error detail occurrences include `sessionId`, which the Errors dashboard uses to jump to the corresponding session. The dashboard exposes the new filters and issue status actions.
- Changing `TRICKLE_SECRET` now also makes stored TOTP secrets undecryptable, so TOTP logins for accounts with 2FA enabled return `500` asking for a recovery code or an offline reset. Recovery codes keep working because they are stored as SHA-256 hashes, and `-reset-2fa <username>` is the offline unlock. Backups and restores must keep the same `TRICKLE_SECRET` (or rely on the auto-generated secret stored in the database) or 2FA stops working; the configuration and deployment guides document this.
- Privacy boundaries for attribution are now explicit: `utm_*`, `googsrc` and `oppref` are always derived from the original URL even under `TRICKLE_QUERY_PARAMS=strip` or an allowlist, and only derived entry UTM and AI provider/channel/detection markers are stored (raw `googsrc`/`oppref` values are not). `redact` still never masks `utm_*`. The tracking and configuration guides document what is derived and stored, and the historical backfill rules.
- Public share metadata includes the saved `match` mode, and `compare=prev|yoy` replaces the previous `compare=prev`-only allowlist while invalid values still return `400`. API, configuration and tracking documentation now cover the new filter fields and operators, comparison windows, reference channels, visitor profiles, report dimensions, property analysis, and migration effects.
- The dashboard opens filters and saved segments from one Filters button in the site header. The popover combines the segment picker, save/rename/delete actions and the filter builder; active filters and the selected segment appear as chips below the site tabs, segment saving is disabled with a hint while no filter exists, and the overview CSV export moved into the header actions.
- Native `<select>` and `datetime-local` inputs in the dashboard are replaced by the in-house select menu and date-time picker, covering annotations, filter rules, saved segments, share links and the API token expiry field.

### Fixed

- Dashboard pagination controls wrap on narrow viewports, so the English Sessions and Events pages no longer overflow horizontally on phones.
- Error retention cleanup removes `error_issue` status rows whose fingerprint has no remaining events, so a later recurrence starts as a new `unresolved` issue.
- The site settings page no longer shows a stray divider above its first section.
- The Vite development proxy preserves the browser's Host header, so API CSRF checks pass when the dashboard and API run on different local ports.
- `golang.org/x/net` and `golang.org/x/crypto` were updated to pick up upstream security fixes.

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
