<p align="center">
  <img src="docs/logo.svg" alt="Trickle logo" width="100">
</p>

<h1 align="center">Trickle</h1>

<p align="center">
  <i>A lightweight, self-hosted web analytics platform in a single Go binary. Privacy-first, cookie-free tracking, an Umami-compatible tracker, and SQLite storage — no Node.js, PostgreSQL, or Redis at runtime.</i>
</p>

<p align="center">
  <a href="https://github.com/Motues/Trickle/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/Motues/Trickle/ci.yml" alt="CI"></a>
  <a href="https://github.com/Motues/Trickle/releases"><img src="https://img.shields.io/github/v/release/Motues/Trickle" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/Motues/Trickle" alt="MIT License"></a>
  <a href="https://hub.docker.com/r/motues/trickle"><img src="https://img.shields.io/docker/pulls/motues/trickle" alt="Docker Pulls"></a>
  <a href="https://github.com/Motues/Trickle/pkgs/container/trickle"><img src="https://img.shields.io/badge/GHCR-ghcr.io%2Fmotues%2Ftrickle-2496ED" alt="GHCR"></a>
</p>

<p align="center">
  <a href="README.zh-CN.md">简体中文</a> · <strong>English</strong>
</p>

Trickle is built for personal sites and small teams that want useful traffic analytics without operating a large stack: 1–10 websites, one administrator, and a single instance per database.

<p align="center">
  <a href="#quick-start"><strong>Quick start</strong></a> ·
  <a href="docs/README.md">Documentation</a> ·
  <a href="docs/en/configuration.md">Configuration</a>
</p>

---

## Why Trickle

- **One binary, one file.** The dashboard, tracker, migrations, and API are embedded in the executable; analytics data lives in `data.db`.
- **Small footprint.** SQLite in WAL mode with a single writer, batched inserts, and no background services. It is designed to run in tens of megabytes; the default SQLite page-cache budget is 32 MiB and is tunable with `TRICKLE_DB_CACHE_MIB`, `TRICKLE_DB_READ_CACHE_MIB` and `TRICKLE_DB_READ_CONNS`. Exact usage depends on traffic, cache, and the size of the database.
- **Umami-compatible collection.** Reuses the vendored Umami v3.5.1 tracker and implements its `/api/send` and `/api/batch` protocols.
- **Optional website IDs.** `data-website-id` can be omitted when the site has a domain configured; Trickle resolves the website from the page hostname.
- **Practical dashboard.** Overview KPIs with sparklines, previous-period or year-over-year comparison and a matching trend overlay, clickable bars that pin values and zoom into a bucket, a flat visitor world map with zoom and pan, realtime visitors, pages/referrers/channels/countries/regions/cities/devices, events, sessions with privacy-preserving single-session deletion, a filter builder with URL query/title/distinct ID/event and session properties and OR mode, visitor profiles linked by distinct ID, saved segments, UTM and AI traffic reports (plus ad click ID tabs), entry/exit/screen/language/hostname reports, typed event-property analysis, event and aggregate CSV exports, a 12/24-hour preference, account settings, and a dark theme.
- **Country data included.** A country-level GeoIP database (DB-IP Lite, CC BY 4.0) is compiled into the binary, so the map works without mounting anything. For region and city detail download a city database from **System settings**, which skips the download when the newest release is already mounted and resumes interrupted transfers; drop an offline file instead, mount `TRICKLE_GEOIP_DB`, or enable IPinfo / ip-api (off by default). The visitor map ships with the nine-dash line and the South China Sea island groups marked.
- **Boring deployment.** Multi-arch Docker images, a Compose example, automatic migrations on startup, and graceful shutdown with queue draining.

## Preview

![Trickle overview](docs/screenshots/overview.jpg)

[Login page](docs/screenshots/login.jpg) · [Dark mode](docs/screenshots/overview-dark.jpg) · [Custom selects](docs/screenshots/select-menu.jpg) · [English UI](docs/screenshots/overview-en.jpg)

The dashboard ships in Simplified Chinese and English. It follows the browser language on first visit and can be switched at any time from the top bar; the choice is remembered per browser. The HTTP API, configuration, and release documentation are available in both languages.

## Quick start

### Docker Compose (recommended)

```bash
git clone https://github.com/Motues/Trickle.git
cd Trickle
# Optionally set TRICKLE_ADMIN_PASSWORD in docker-compose.yml before the first
# start; leaving it empty generates a random password that is logged once.
docker compose up -d
```

Open <http://localhost:3000> and sign in as `admin` with the password from `docker-compose.yml`, or with the generated one:

```bash
docker compose logs trickle | grep password
```

The password is only used while the database has no users. Changing it later does not reset an existing account; use the dashboard to change the password. A generated first-run password must be changed on first sign-in, and admin APIs stay blocked until it is.

### Docker

```bash
docker run -d --name trickle \
  --restart unless-stopped \
  -p 3000:3000 \
  -v trickle-data:/data \
  -e TRICKLE_ADMIN_PASSWORD='change-me-please' \
  motues/trickle:latest
```

The image supports `linux/amd64` and `linux/arm64`. It is published to Docker Hub as `motues/trickle` and to GitHub Container Registry as `ghcr.io/motues/trickle`. Data is stored in the `/data` volume; the process runs as uid/gid `10001`.

```bash
# GitHub Container Registry mirror
docker pull ghcr.io/motues/trickle:latest
```

### Native binary (Linux and Windows)

Every tagged release attaches self-contained archives to [GitHub Releases](https://github.com/Motues/Trickle/releases). The dashboard, tracker, migrations, and API are embedded in the binary, so neither Node.js nor Docker is needed at runtime.

| Asset | Platform |
|---|---|
| `trickle_<version>_linux_amd64.tar.gz` | Linux x86-64 |
| `trickle_<version>_linux_arm64.tar.gz` | Linux ARM64 |
| `trickle_<version>_windows_amd64.zip` | Windows x86-64 |
| `trickle_<version>_windows_arm64.zip` | Windows ARM64 |

```bash
tar -xzf trickle_0.1.0_linux_amd64.tar.gz
cd trickle_0.1.0_linux_amd64
./trickle -db data.db
```

```powershell
Expand-Archive .\trickle_0.1.0_windows_amd64.zip -DestinationPath .
.\trickle_0.1.0_windows_amd64\trickle.exe -db data.db
```

Verify downloads against the `SHA256SUMS` asset (`sha256sum --check SHA256SUMS`). On Linux, run the binary from a directory writable by its user; `-db` and the `TRICKLE_*` environment variables work exactly as they do in the container.

### First steps

1. Open the dashboard and log in.
2. Create a website from the **新建站点** button in the top bar, or from the Websites page.
3. Set its domain (for example `example.com`), or copy its website ID.
4. Add the tracker to the site you want to measure:

```html
<!-- Domain-based: the website must have a matching domain configured. -->
<script defer src="https://analytics.example.com/script.js"></script>

<!-- Or pin the website explicitly. -->
<script defer src="https://analytics.example.com/script.js"
        data-website-id="00000000-0000-0000-0000-000000000000"></script>
```

5. Reload the site and check **Realtime** in the dashboard.

See [Tracking](docs/en/tracking.md) for SPA behavior, custom events, domain rules, CSP, and verification.

### Read-only API tokens and badges

Create a read-only token under **System settings → API tokens**, optionally scoped to one website and given an expiry. The plaintext is shown only once at creation or rotation; Trickle stores only its SHA-256 hash, and the token can only read the analytics endpoints, never settings, auth, token management, or writes. Rotating invalidates the old token immediately, and revoking it takes effect at once.

Use the token as `Authorization: Bearer trickle_ro_...` for scripts, or embed a status badge in a README (the token travels in the query string because GitHub cannot send custom headers):

```markdown
![Pageviews](https://analytics.example.com/badge/<website-id>.svg?token=trickle_ro_...)
```

The badge supports `metric=pageviews|visitors`, `period=today|24h|7d|30d`, and an optional `label`. For scripts, the read-only API is described by [docs/openapi.yaml](docs/openapi.yaml) and has a generated Go client in `client/`; see [HTTP API](docs/en/api.md) §5 for the token management API, badge parameters, caching, rate limits, and error codes. Treat badge URLs as secrets and rotate or revoke a token if one leaks.

## Configuration

All settings are environment variables; the most important ones are:

| Variable | Default | Description |
|---|---|---|
| `TRICKLE_ADDR` | `:3000` | HTTP listen address |
| `TRICKLE_DB` | `data.db` | SQLite database path |
| `TRICKLE_ADMIN_PASSWORD` | empty | First-run admin password; random and logged once when empty |
| `TRICKLE_COOKIE_SECURE` | `false` | Set to `true` when served over HTTPS |
| `TRICKLE_SESSION_TTL` | `720h` | Dashboard session lifetime (Go duration, at most 90 days) |
| `TRICKLE_DB_CACHE_MIB` | `16` | SQLite page cache for the write connection (MiB) |
| `TRICKLE_DB_READ_CACHE_MIB` | `4` | SQLite page cache per read-only connection (MiB) |
| `TRICKLE_DB_READ_CONNS` | `4` | Read-only connection pool size |
| `TRICKLE_SECRET` | generated and stored | HMAC secret for sessions and cache tokens |
| `TRICKLE_TRUSTED_PROXIES` | loopback + private CIDRs | Proxies allowed to supply the client IP header |
| `TRICKLE_GEOIP_DB` | empty | Optional city-level MaxMind database for region/city |
| `TRICKLE_GEOIP_EMBEDDED` | `true` | Use the country database compiled into the binary |
| `TRICKLE_GEOIP_DIR` | `geoip/` next to the database | Where a city database downloaded from the settings page is stored |
| `TRICKLE_QUERY_PARAMS` | `all` | Page URL query retention: `all`, `redact`, or `strip`; use `redact` or `strip` on public sites |
| `TRICKLE_QUERY_PARAM_ALLOWLIST` | empty | Comma-separated query parameter names to keep (case-insensitive) |
| `TRICKLE_MIGRATE_BACKUP` | `true` | Snapshot the database before pending migrations; a snapshot failure aborts the upgrade |
| `TRICKLE_MIGRATE_BACKUP_KEEP` | `3` | Pre-migration snapshots kept next to the database |
| `TRICKLE_RETENTION_DAYS` | `0` | Delete events and sessions older than this many days; `0` disables cleanup |
| `TRICKLE_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error` |
| `TRICKLE_LOG_FORMAT` | `text` | `text` or `json` log output |
| `TRICKLE_METRICS_TOKEN` | empty | Bearer token for `/metrics`; when empty only an admin session is accepted |

The complete reference, including queue tuning and data lifecycle notes, is in [Configuration](docs/en/configuration.md). The Chinese version is [配置](docs/zh-CN/configuration.md).

Online geolocation providers (IPinfo, ip-api) and the local city database are configured from the top bar's **System settings** page, not through environment variables; changes and downloads apply immediately.

## Deployment notes

- Put Trickle behind HTTPS and set `TRICKLE_COOKIE_SECURE=true` before exposing it to the internet.
- Set `TRICKLE_QUERY_PARAMS=redact` or `strip` on public sites so tokens and OAuth codes in page URLs do not enter the analytics database. See [Tracking](docs/en/tracking.md) for the privacy boundaries.
- Run **one instance per database**. SQLite is configured with a single writer; replicas sharing a database are not supported. A serving instance holds an exclusive `<database>.lock` file; a second server exits with a clear "database is already in use by another Trickle instance" error, and the lock is released when the process exits. Short-lived maintenance commands (`-backup`, `-create-user`, `-create-website`, `-list-websites`, `-reset-password`, `-purge-website`, `-cleanup`, `-migrate-down`) deliberately skip the lock so they can run against a live volume.
- Keep the database on a local disk. WAL mode relies on shared memory and is not safe on NFS or SMB.
- The container listens on port `3000`; publish it only to a trusted network or put a reverse proxy in front of it.
- `/healthz` is the minimal liveness probe, `/readyz` is readiness (and the container health check), and `GET /metrics` exposes Prometheus metrics protected by `TRICKLE_METRICS_TOKEN` or an administrator session. `trickle -check` validates an installation without modifying the database.
- Back up with `trickle -backup <path>` while the server runs, or copy the `/data` volume after stopping it. See [Deployment](docs/en/deployment.md) for backup, restore, reverse proxy, GeoIP, and upgrade instructions.
- Dashboard sessions are stored server-side in SQLite and can be revoked. After a suspected cookie leak, use **Account settings → Sign out of all devices**; changing the password or username also invalidates every other session, and the revocation survives restarts.
- Read-only API tokens store only a SHA-256 hash; their plaintext is shown once at creation or rotation. They can be scoped, expired, rotated, or revoked immediately. README badge URLs carry the token in the query string, so keep them private and serve Trickle over HTTPS; rotate or revoke a leaked token.

## Backup, upgrades, and retention

- **Online backup:** `trickle -backup /path/to/backup.db` opens the database without migrating and writes a consistent snapshot with SQLite `VACUUM INTO` while the server keeps writing. It prints `backup written: <path> (<bytes>)` and exits non-zero if the target already exists or the copy fails. In Docker: `docker compose exec trickle trickle -backup /data/backups/data-<stamp>.db`, then `docker compose cp` the file out. Do not copy `data.db` by hand while the process is running.
- **Automatic pre-upgrade snapshots:** before applying pending migrations to an existing database, startup writes `<db>.pre-migrate-<current schema version>-<UTC time>.bak` next to the database and keeps the newest 3 by default. New databases and databases with no pending migrations are not snapshotted. If the snapshot cannot be written, startup fails with a clear `upgrade aborted` error and the old schema stays intact. Set `TRICKLE_MIGRATE_BACKUP=false` to disable this, or raise `TRICKLE_MIGRATE_BACKUP_KEEP` to retain more.
- **Restore:** stop the container, replace `/data/data.db` with the backup (fix ownership for uid 10001), delete stale `data.db-wal`/`data.db-shm`, then start the matching image. To undo a schema upgrade, restore the pre-migration snapshot together with the older image. Full steps are in [Deployment](docs/en/deployment.md#backup-and-restore).
- **Retention:** `TRICKLE_RETENTION_DAYS` (default `0`, off) deletes events and sessions older than N days in background batches, then optionally runs a thresholded `VACUUM` to reclaim disk space. Soft-deleted website rows are not purged automatically. Cleanup status and pause/resume are under **System settings → Data retention and storage**; see [Configuration](docs/en/configuration.md#data-lifecycle).

## Build from source

Requirements:

- Go **1.26.12** (the pure-Go SQLite driver requires it)
- Node.js **24** and pnpm **11** for the dashboard build; `corepack enable` picks up the version pinned in `web/package.json`
- No C compiler is required (`CGO_ENABLED=0` works)

```bash
pnpm --dir web install
pnpm --dir web run build
go build -trimpath -ldflags "-s -w -X main.version=v0.1.0" -o bin/trickle ./cmd/trickle
./bin/trickle -db data.db
```

Or use `make release`, which builds the dashboard and the single binary. The repository ships `web/dist/.gitkeep`, so Go still compiles before the dashboard is built; `/` then reports that the dashboard was not built. `make dist` builds the Linux and Windows release archives into `./dist`.

### Docker build

The image embeds the dashboard from `web/dist` and does not build the frontend itself, so build the dashboard first. `make docker` runs both steps:

```bash
pnpm --dir web install
pnpm --dir web run build
docker build -t trickle:local .
docker run --rm -p 3000:3000 -v trickle-data:/data \
  -e TRICKLE_ADMIN_PASSWORD=change-me trickle:local
```

## Development

```bash
node scripts/dev.mjs      # API on :3000 + Vite HMR on :5173
make test                 # Go unit and integration tests
make race                 # go test -race
make typecheck            # vue-tsc
pnpm --dir web run test         # frontend unit tests (Vitest)
pnpm --dir web run lint         # ESLint (Vue + TypeScript)
pnpm --dir web run format:check # Prettier check; use `format` to write
make e2e                  # real browser end-to-end tests (needs Chrome/Edge)
make bench                # analytics query benchmarks
make bench-large          # 1M-event/365-day pagination benchmarks (slow setup)
```

The development runner builds a temporary binary and runs the API and Vite together. See [CONTRIBUTING.md](CONTRIBUTING.md) for the test matrix and pull request expectations.

## Documentation

| Document | English | 中文 |
|---|---|---|
| Documentation index | [docs/README.md](docs/README.md) | [docs/README.md](docs/README.md) |
| Deployment and operations | [Deployment](docs/en/deployment.md) | [部署](docs/zh-CN/deployment.md) |
| Configuration reference | [Configuration](docs/en/configuration.md) | [配置](docs/zh-CN/configuration.md) |
| Tracker installation | [Tracking](docs/en/tracking.md) | [埋点](docs/zh-CN/tracking.md) |
| HTTP API | [API](docs/en/api.md) | [API](docs/zh-CN/api.md) |
| Umami/Plausible migration | [Migrating data](docs/en/migrate-from-umami.md) | [迁移数据](docs/zh-CN/migrate-from-umami.md) |

## Project status

Trickle is pre-1.0. The core collection and dashboard flows are complete and covered by unit, integration, browser, and Docker smoke tests. The following are intentionally out of scope for now:

- teams, roles, and multi-user permissions
- funnels, goals, heatmaps, and session replay (optional browser error monitoring is available but disabled by default)
- scheduled backups built into the server (run `trickle -backup` from cron or a systemd timer)
- horizontal scaling or multiple replicas sharing one SQLite file
- dashboard languages beyond Simplified Chinese and English

## License

Trickle is released under the [MIT License](LICENSE). The vendored Umami tracker and the dashboard design inspiration are covered by the notices in [NOTICE.md](NOTICE.md).
