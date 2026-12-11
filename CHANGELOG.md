# Changelog

All notable changes to Trickle are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and releases use
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.1] - 2026-12-12

### Added

- Visitor map on the overview page: every country is colored by visitor volume,
  hovering shows visitors/pageviews, and clicking a country filters the
  dashboard. Countries are labelled with the browser's `Intl.DisplayNames` data.
- A country-level GeoIP database (DB-IP Lite, CC BY 4.0) is now embedded in the
  binary, so country data and the map work without mounting `TRICKLE_GEOIP_DB`.
  Set `TRICKLE_GEOIP_EMBEDDED=false` to opt out; refresh the copy with
  `node scripts/fetch-geoip.mjs`.
- Account page (`#/account`), reachable from the user menu, for renaming the
  signed-in user and changing the password. `PATCH /api/auth/me` backs the
  rename; like a password change, it invalidates other sessions.
- New-site dialog is one click away from every page through a "新建站点" button
  in the top bar.

### Changed

- Access logging is quieter: successful requests are logged at `debug` only,
  while failures, server errors and requests slower than one second remain at
  `warn`/`error`. `TRICKLE_LOG_LEVEL=debug` still prints every request.
- Access log lines record the resolved client IP (`ip`) instead of the raw TCP
  peer, and add `peer` only when it differs, so a reverse proxy that does not
  forward the client address is visible instead of silently replacing it.
- Scrollbars use a themed, rounded thumb, and the root reserves the scrollbar
  gutter so navigating between short and long pages no longer shifts the layout.
- The top-right user area is a menu with "账户设置" and "退出登录".

### Documentation

- Reverse-proxy guidance for the common "every visitor is 172.18.0.1" case,
  including how to read `ip`/`peer` from a debug log.
- GeoIP, logging and API references updated for the embedded database, the new
  log policy and `PATCH /api/auth/me`.

## [0.1.0] - 2026-12-11

### Added

- Single Go binary that embeds the Vue dashboard and the Umami v3.5.1 tracker.
- SQLite-backed event ingestion with a bounded queue, batching, and graceful
  shutdown.
- Login, session cookies, CSRF protection, login rate limiting, and password
  changes.
- Website management with optional domain-based resolution, so
  `data-website-id` can be omitted.
- Overview, realtime, events, sessions, and settings views with filters, CSV
  export, and a dark theme.
- Docker images for `linux/amd64` and `linux/arm64`, published to Docker Hub and
  GitHub Container Registry, plus a Compose example.
- Linux and Windows release archives (`amd64` and `arm64`) with the dashboard,
  tracker, migrations, and API embedded, published to GitHub Releases together
  with a `SHA256SUMS` file.
- English and Chinese release documentation.

### Changed

- The Compose example no longer ships a default administrator password; leaving
  `TRICKLE_ADMIN_PASSWORD` empty generates a random password and logs it once.
- Collection endpoints may now answer `429` (per-IP budget) or `503` (in-flight
  ceiling); see `TRICKLE_INGEST_RATE_PER_MIN`, `TRICKLE_INGEST_BURST` and
  `TRICKLE_MAX_INFLIGHT`.
- Release builds the dashboard once and share it between the container image and
  the native archives. The Dockerfile now embeds a prebuilt `web/dist` instead of
  building the frontend itself: run `make web-build` before `docker build`, or
  use `make docker`.
- The dashboard and vendored tracker builds use pnpm instead of npm. Dependencies
  are pinned by `web/pnpm-lock.yaml` and `tracker/pnpm-lock.yaml`, and each
  `package.json` pins the pnpm version for `corepack`.

### Fixed

- Switching themes no longer animates controls through a grey midpoint: the
  dashboard now repaints in a single frame, so the dark-mode dropdown triggers,
  buttons and inputs go straight from light to dark instead of flashing grey.

### Security

- Read the forwarding header from the trusted end of the chain, so a
  client-supplied `X-Forwarded-For` prefix can no longer spoof the client
  address, bypass the login throttle, or poison visitor identity and GeoIP
  data.
- Bound failed logins globally in addition to the per-IP lockout, so rotating
  addresses cannot brute-force the dashboard indefinitely.
- Throttle the public collection endpoints per IP, cap concurrent collection
  requests, and log rejected batch items once per request instead of once per
  item.
- Neutralise spreadsheet formula injection in CSV exports.
- Send `Content-Security-Policy`, `X-Frame-Options`, `Referrer-Policy` and
  `Permissions-Policy` headers, plus HSTS when the cookie is marked Secure;
  this also blocks clickjacking the dashboard.
- Require `TRICKLE_SECRET` to be at least 32 bytes and keep the database file
  private (`0600`).
- Report only the database file name from the unauthenticated `/healthz`.
- Require Go 1.26.12 for its standard-library security fixes and scan for known
  vulnerabilities in CI.
