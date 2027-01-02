# Deployment and operations

[简体中文](../zh-CN/deployment.md) · **English**

Trickle is designed for a single host and a single process per database. Every tagged release is published to Docker Hub as `motues/trickle` and to GitHub Container Registry as `ghcr.io/motues/trickle`; both support `linux/amd64` and `linux/arm64`. The same release attaches self-contained Linux and Windows archives to GitHub Releases; see [Native binary](#native-binary).

## Requirements

- A 64-bit Linux host (or Docker Desktop on macOS/Windows for evaluation)
- Docker Engine 24+ with Compose v2, or a native binary
- A local disk for the SQLite database
- Optional: a reverse proxy for HTTPS, and a MaxMind-format GeoIP **city** database for region/city detail (country data is built in)

The container runs as uid/gid `10001`. If you use a bind mount instead of a named volume, make sure that directory is writable by `10001`:

```bash
sudo install -d -o 10001 -g 10001 /srv/trickle
```

## Docker Compose

The repository includes a [docker-compose.yml](../../docker-compose.yml):

```bash
git clone https://github.com/Motues/Trickle.git
cd Trickle
# Optionally set TRICKLE_ADMIN_PASSWORD in docker-compose.yml before the first
# start; leaving it empty generates a random password that is logged once.
docker compose up -d
docker compose logs -f trickle
```

Open <http://localhost:3000>. The first account is `admin`; its password is the value of `TRICKLE_ADMIN_PASSWORD` in `docker-compose.yml`, or the generated password from the startup log when that value is empty:

```bash
docker compose logs trickle | grep password
```

The generated password is printed once. After the first user exists, `TRICKLE_ADMIN_PASSWORD` is ignored.

### Ports and exposure

The example publishes port `3000` on all interfaces. When a reverse proxy runs on the same host, bind to loopback instead:

```yaml
ports:
  - "127.0.0.1:3000:3000"
```

You can also remove the `ports` section and connect the proxy over a shared Docker network. Do not expose port 3000 directly to the public internet without TLS and a trusted proxy.

### Environment

All variables are documented in [Configuration](configuration.md). The Compose example leaves `TRICKLE_ADMIN_PASSWORD` empty (which generates a random password and logs it once) and sets `TRICKLE_COOKIE_SECURE`; add any other setting under `environment:`. Edit the Compose file directly; it does not require an `.env` file. If you set `TRICKLE_SECRET` explicitly, keep the same value for backups and restores; otherwise accounts with two-factor authentication enabled can no longer sign in with TOTP codes. See [`TRICKLE_SECRET` and two-factor authentication](#trickle_secret-and-two-factor-authentication).

### Container hardening

The example Compose file runs the container with a read-only root filesystem, a temporary `/tmp` tmpfs, `cap_drop: [ALL]`, and `security_opt: [no-new-privileges:true]`. The process already runs as uid/gid `10001` and only persists state under `/data`:

- `data.db`, its WAL/SHM files, and pre-migration snapshots live in `/data`.
- Downloaded or uploaded city databases default to `/data/geoip`; if you set `TRICKLE_GEOIP_DIR` to another path, mount it read-write.
- `/tmp` is scratch space only (for example GeoIP upload validation); it does not need to persist across restarts.

Verify the effective configuration with `docker compose config`, start it with `docker compose up -d`, and check health with `docker compose ps` or `curl -fsS http://127.0.0.1:3000/readyz` (`/readyz` is the health check). If you add another writable path, add a volume/tmpfs for it and keep the root filesystem read-only.

## Single-instance database lock

Every serving instance takes an exclusive OS lock on `<database>.lock` next to the SQLite file (flock on Unix, `LockFileEx` on Windows). Starting a second server on the same database exits non-zero with `store: database is already in use by another Trickle instance: <path>.lock`. The OS releases the lock when the process exits (a leftover `.lock` file is harmless), so after stopping the first instance the next start succeeds. Short-lived maintenance commands (`-backup`, `-create-user`, `-create-website`, `-list-websites`, `-reset-password`, `-reset-2fa`, `-purge-website`, `-cleanup`, `-migrate-down`) skip the lock so they can run against a live data volume; only use them deliberately while a server is running.

## Native binary

Each release attaches self-contained archives to [GitHub Releases](https://github.com/Motues/Trickle/releases): the dashboard, tracker, migrations, and API are embedded in the binary, so no Node.js, PostgreSQL, Redis, or Docker is needed at runtime. They are built for `linux/amd64`, `linux/arm64`, `windows/amd64`, and `windows/arm64`:

```text
trickle_<version>_linux_amd64.tar.gz
trickle_<version>_linux_arm64.tar.gz
trickle_<version>_windows_amd64.zip
trickle_<version>_windows_arm64.zip
SHA256SUMS
```

Download the archive for the target plus `SHA256SUMS`, verify it, and unpack it. The archives contain the `trickle` binary (`trickle.exe` on Windows), `LICENSE`, `NOTICE.md`, and `README.md`:

```bash
sha256sum --check SHA256SUMS
tar -xzf trickle_0.1.0_linux_amd64.tar.gz
./trickle_0.1.0_linux_amd64/trickle -db /var/lib/trickle/data.db
```

On Windows, extract the zip and run `trickle.exe -db C:\trickle\data.db`. The `-db` flag and the `TRICKLE_*` environment variables behave the same as in the container. The process needs write access to the directory holding the database and listens on `:3000` by default; tune it with `TRICKLE_ADDR` and the other settings above. A minimal systemd unit:

```ini
[Unit]
Description=Trickle analytics
After=network-online.target

[Service]
User=trickle
WorkingDirectory=/var/lib/trickle
ExecStart=/opt/trickle/trickle -db /var/lib/trickle/data.db
Environment=TRICKLE_ADDR=127.0.0.1:3000
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

## HTTPS and reverse proxies

Set `TRICKLE_COOKIE_SECURE=true` whenever the browser reaches the dashboard over HTTPS. The proxy must preserve the original `Host` header and set `X-Forwarded-For` (or the header configured in `TRICKLE_CLIENT_IP_HEADER`).

### Caddy

```caddyfile
analytics.example.com {
    reverse_proxy 127.0.0.1:3000
}
```

Caddy obtains and renews certificates automatically and sets the forwarding headers. Keep Trickle bound to `127.0.0.1:3000`.

### Nginx

```nginx
server {
    listen 443 ssl;
    server_name analytics.example.com;

    ssl_certificate     /etc/letsencrypt/live/analytics.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/analytics.example.com/privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:3000;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

If the proxy is on another host or in a different Docker network, add its address/CIDR to `TRICKLE_TRUSTED_PROXIES`. Otherwise Trickle ignores the forwarded IP and records the proxy's address.

### Behind a reverse proxy

Trickle attributes every stored request to the address it resolves from `TRICKLE_CLIENT_IP_HEADER` (`X-Forwarded-For` by default), but only when the TCP peer is listed in `TRICKLE_TRUSTED_PROXIES`. When the proxy does not forward the header, every visitor collapses onto the proxy itself: often `172.18.0.1` (the Docker bridge gateway), `172.17.0.1`, or `127.0.0.1` for a proxy on the same host. Symptoms are one country for all traffic, identical visitor identities, and the same address on every logged request.

Nginx must set the header and preserve `Host`:

```nginx
location / {
    proxy_pass http://127.0.0.1:3000;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
```

`$proxy_add_x_forwarded_for` appends the address that connected to nginx, which is what Trickle expects: it reads the header right to left and skips trusted proxies. A client-supplied `X-Forwarded-For` prefix therefore cannot spoof the address.

To verify, set `TRICKLE_LOG_LEVEL=debug` and load the dashboard once. Successful requests are debug-only, and each line carries both addresses plus the request id:

```text
level=DEBUG msg=http method=GET path=/api/auth/status status=200 duration_ms=1 ip=203.0.113.9 request_id=4f9c2a7b0d1e4f6a8b3c5d7e9f0a1b2c peer=172.18.0.1
```

`ip` is what Trickle stores; `peer` is the TCP peer and is printed only when it differs. `request_id` matches the `X-Request-ID` response header and the `requestId` field of JSON error responses. If `ip` is still the proxy address, the forwarding header is missing or the proxy is not trusted. The visitor map on the overview page is the quick visual check: one uniformly colored country for traffic from everywhere means the addresses are not arriving.

Private addresses (`10/8`, `172.16/12`, `192.168/16`, loopback) never resolve to a country. A dashboard only reachable from a LAN therefore leaves the country columns empty, which is expected.

## Backup and restore

The database is a single SQLite file in the `/data` volume. Prefer the built-in online backup while the service runs:

```bash
mkdir -p backups
name="data-$(date +%F-%H%M%S).db"
docker compose exec trickle trickle -backup "/data/backups/$name"
docker compose cp "trickle:/data/backups/$name" "backups/$name"
```

`trickle -backup <path>` opens the database without running migrations and uses SQLite's `VACUUM INTO` to write a standalone, consistent snapshot. The running server can keep accepting writes; the snapshot contains what was committed when the copy started. Native installs use the same command:

```bash
./trickle -db /var/lib/trickle/data.db -backup "/var/backups/trickle/data-$(date -u +%Y%m%d-%H%M%S).db"
```

- A successful run prints `backup written: <path> (<bytes>)`. The target must not exist: an existing file (or any I/O failure) exits non-zero, so scripts can detect it and a backup never overwrites the previous one. Use a fresh timestamped name each time.
- The backup file is created with mode `0600`. Keep backups outside the Docker volume and copy them off the host. A backup contains password hashes, two-factor ciphertext and analytics data; protect it accordingly.
- The output is a normal SQLite database file with no dependency on the server's WAL or on this instance. You can open it by restoring it as described below.
- `-backup` cannot be combined with `-create-website`, `-create-user`, or `-migrate-down`.

If the container is stopped, or you are backing up a bind-mounted directory, the offline copy still works. Stop the container first so the WAL is checkpointed; never copy `data.db` from a running container by hand, because writes still in `data.db-wal` may be missed:

```bash
docker compose stop trickle
docker compose cp trickle:/data/data.db "backups/data-$(date +%F-%H%M%S).db"
docker compose start trickle
```

### Scheduled backups

Trickle does not run a built-in backup timer. Call `-backup` from cron or a systemd timer, using a fresh target name and pruning old files, for example:

```bash
#!/bin/sh
set -eu
mkdir -p /var/backups/trickle
stamp=$(date -u +%Y%m%d-%H%M%S)
/opt/trickle/trickle -db /var/lib/trickle/data.db \
  -backup "/var/backups/trickle/data-$stamp.db"
# Keep roughly two weeks of daily snapshots.
find /var/backups/trickle -name 'data-*.db' -type f -mtime +14 -delete
```

For Compose, run the container's binary via `docker compose exec trickle trickle -backup "/data/backups/data-<stamp>.db"` and copy the result out with `docker compose cp`; remember that the backup is written inside the container's volume first.

### Restore

Stop the container before replacing the database. A running process would keep writing to the old file and its WAL, so a restore is always an offline operation.

```bash
docker compose stop trickle
docker compose cp backups/data-2026-12-11-120000.db trickle:/data/data.db
# The app runs as uid 10001; fix ownership if docker cp changed it.
docker compose run --rm --user root --entrypoint chown trickle 10001:10001 /data/data.db
# Remove stale WAL/SHM files from the previous database.
docker compose run --rm --user root --entrypoint sh trickle -c \
  'rm -f /data/data.db-wal /data/data.db-shm'
docker compose start trickle
```

Verify with `curl -fsS http://127.0.0.1:3000/readyz`, `trickle -check`, and by logging in (including a TOTP verification for any account with two-factor authentication enabled). The backup command creates standalone SQLite files, so there is no WAL/SHM pair to copy with the backup; removing any stale `data.db-wal` / `data.db-shm` from the previous database is still required.

If you use a bind mount, replace the host file the same way after stopping the container (fix ownership for uid 10001 and remove stale WAL/SHM files next to it).

To roll back a schema upgrade, restore the automatic pre-migration snapshot (`data.db.pre-migrate-<version>-<timestamp>.bak`) or a manual backup as `/data/data.db`, remove stale WAL/SHM files, and start the **older** image. The snapshot is named after the schema version that was current before the upgrade, so you can pick the right one from the directory listing.

### `TRICKLE_SECRET` and two-factor authentication

`TRICKLE_SECRET` not only signs dashboard sessions but also derives the encryption key for TOTP secrets, so back it up and restore it as a pair with the database:

- When `TRICKLE_SECRET` is empty (the default), the generated secret lives in the database's `app_setting` table. A `trickle -backup` snapshot restored as the database brings back both the secret and the TOTP ciphertext, so enabled two-factor authentication keeps working without extra steps.
- When `TRICKLE_SECRET` is set explicitly, it is not stored in the database. Restoring a backup requires the same `TRICKLE_SECRET` value that was in effect when the backup was taken. With a different value, old TOTP secrets cannot be decrypted: the account can still sign in with a one-time recovery code (recovery codes store only a SHA-256 hash and do not depend on the secret), but TOTP logins fail with `two-factor authentication is unavailable`. Switch back to the original secret, or sign in with a recovery code and disable and re-enroll 2FA, or reset the factor offline.
- The offline reset command deletes the target user's TOTP secret, all recovery codes and pending login challenges, and revokes all of that user's dashboard sessions; the user can then sign in with a password and enroll two-factor authentication again:

```bash
# Works against a running service (it skips the instance lock).
docker compose exec trickle trickle -db /data/data.db -reset-2fa admin
# Native binary
./bin/trickle -db /var/lib/trickle/data.db -reset-2fa admin
```

It prints `user_id=...`, `username=...`, `two_factor_reset=true` (or JSON with `-json`) and exits non-zero when the user does not exist. Keep the same `TRICKLE_SECRET` with your backups (or leave the variable empty from the start so the secret travels with the database) to avoid losing 2FA after a restore.

## Data retention and disk space

Automatic retention is disabled by default (`TRICKLE_RETENTION_DAYS=0`). Set it to a number of days to make the background job delete events older than that window, then sessions older than the same cutoff that no longer have any events. Rows are deleted in small batches with pauses so ingest keeps working, and the job ignores soft-deleted websites themselves: their events and sessions age out like any other data, but the website rows remain.

- The first cleanup runs shortly after startup, then every `TRICKLE_RETENTION_INTERVAL` (default `1h`).
- **System settings → Data retention and storage** shows the database and WAL sizes, event/session row counts, oldest and newest event times, the retention configuration, and the last cleanup and deletion counts. It also has a pause/resume button (persisted across restarts). The same state is available through `GET /api/settings/system/storage` and the pause/resume endpoints.
- Space reclamation happens only after the cumulative deleted rows since startup or the last `VACUUM` reach `TRICKLE_RETENTION_VACUUM_THRESHOLD` (default `50000`). `VACUUM` holds the single write connection for its duration, so ingest can stall briefly; set the threshold to `0` to turn automatic `VACUUM` off and run it manually in a quiet window instead.
- Retention only rewrites the live database. Backups are never modified: a backup taken before cleanup still contains the old rows, and restoring it brings them back. Keep backups long enough for your compliance or recovery needs before letting retention delete source data.
- Pause before a maintenance window if you need predictable write latency, and resume afterwards. A paused flag is stored in the database, so restarting the container does not silently resume cleanup.

## Upgrades

Before applying pending migrations to an existing database, startup writes a snapshot next to the database file:

```text
data.db.pre-migrate-<current schema version>-<YYYYMMDD-HHMMSS in UTC>.bak
```

The newest `TRICKLE_MIGRATE_BACKUP_KEEP` snapshots are kept (default 3) and older ones are pruned automatically. New databases and databases that already have every migration applied are not snapshotted. If the snapshot cannot be written (for example `/data` is read-only or full, or a non-file exists at the target path), startup fails with a clear `pre-migration backup ... failed (upgrade aborted)` error and the schema is left at the old version. Fix the cause and start again. Set `TRICKLE_MIGRATE_BACKUP=false` if you manage pre-upgrade backups externally.

```bash
# Optional: keep a longer-lived backup before a larger upgrade.
name="pre-upgrade-$(date +%F).db"
docker compose exec trickle trickle -backup "/data/backups/$name"
docker compose cp "trickle:/data/backups/$name" "backups/$name"

docker compose pull
docker compose up -d
docker compose logs -f trickle
```

Migrations run automatically at startup. They are forward-only in normal operation; rolling back the image is not enough if a migration changed the schema. To undo an upgrade, restore the pre-migration snapshot (or your manual backup) together with the old image as described under [Restore](#restore).

Pin a version in production instead of following `latest`:

```yaml
image: motues/trickle:0.1.0
# Or: ghcr.io/motues/trickle:0.1.0
```

## Image tags

Both registries receive the same tags:

| Tag | Meaning |
|---|---|
| `latest` | Latest stable release. Updated only for non-prerelease `v*` tags. |
| `0.1.0` | Exact release version (the `v` prefix is removed). |
| `0.1` | Latest patch of the `0.1` line. |
| `sha-<short>` | Manual workflow build; not a release. |

Images are built for `linux/amd64` and `linux/arm64`. The release workflow also attaches SBOM and provenance attestations, and publishes the native archives described above.

## Publishing a release

The publish workflow is [.github/workflows/release.yml](../../.github/workflows/release.yml). It pushes the container images to both GHCR and Docker Hub, and attaches the native archives to a GitHub release:

```text
ghcr.io/motues/trickle
motues/trickle
```

Docker Hub requires two repository secrets:

| Secret | Value |
|---|---|
| `DOCKERHUB_USERNAME` | Docker Hub account that owns `motues/trickle` |
| `DOCKERHUB_TOKEN` | Docker Hub access token with read/write permission |

Add them under **Settings → Secrets and variables → Actions**. The `motues` namespace and the `trickle` repository must exist on Docker Hub; the first push can create the repository if the token has permission.

GHCR authenticates with the workflow's `GITHUB_TOKEN` and the `packages: write` permission; no extra secret is required. After the first push, make the package public under **Package settings → Change visibility** if you want anonymous pulls. Private packages require `docker login ghcr.io`.

Publish a stable release by pushing a semver tag:

```bash
git tag v0.1.0
git push origin v0.1.0
```

The workflow:

1. checks formatting, lint, types, unit tests, and i18n catalogs, and builds the dashboard once to share the result with both the container image and the native archives;
2. runs `gofmt`, `go vet`, the Go test suite, and `govulncheck`;
3. logs in to GHCR with `GITHUB_TOKEN` and to Docker Hub with the two secrets;
4. builds `linux/amd64` and `linux/arm64` in one buildx job, reusing the dashboard build instead of compiling it again inside the image;
5. packages Linux and Windows archives for `amd64` and `arm64`, plus `SHA256SUMS`, and attaches them to the GitHub release;
6. pushes `0.1.0`, `0.1`, and `latest` to both registries.

Pre-release tags (for example `v0.2.0-rc.1`) publish the version and the binary archives but do **not** move `latest` or the minor tag, and the GitHub release is marked as a pre-release.

For a manual build, run **Actions → Release → Run workflow**. Leave the version empty to publish `sha-<short>` and skip the GitHub release, or enter a version such as `0.1.6` to publish that version together with its binary archives. Enable "Also update the latest tag" only when you intend to promote that build.

Verify both registries:

```bash
docker pull motues/trickle:0.1.0
docker pull ghcr.io/motues/trickle:0.1.0
docker run --rm ghcr.io/motues/trickle:0.1.0 -version
```

## GeoIP

Trickle compiles a country database into the binary (DB-IP Lite, CC BY 4.0), so country data works out of the box: nothing to mount, nothing to configure. The built-in copy answers country only; region and city stay empty.

To fill region and city, download a MaxMind-format city database (DB-IP Lite City or GeoLite2), place it on the host, and mount it read-only:

```yaml
services:
  trickle:
    volumes:
      - trickle-data:/data
      - ./geoip:/geoip:ro
    environment:
      TRICKLE_GEOIP_DB: /geoip/GeoLite2-City.mmdb
```

A configured file takes precedence; if it is missing or invalid, Trickle logs a warning and uses the embedded country database instead of starting without geographic enrichment.

The built-in database is embedded at build time. Refresh it with `node scripts/fetch-geoip.mjs` and rebuild; see [Configuration](configuration.md#trickle_geoip_db-and-trickle_geoip_embedded). Set `TRICKLE_GEOIP_EMBEDDED=false` to drop it entirely. Check the database vendor's license before redistributing it.

## Health, metrics, and resources

```bash
docker compose ps
docker compose logs --tail=200 trickle
curl -fsS http://127.0.0.1:3000/healthz
curl -fsS http://127.0.0.1:3000/readyz
```

`/healthz` is the minimal liveness endpoint. It returns `200 {"ok":true}` as long as the process can answer HTTP and does not check dependencies; use it for liveness probes that should not restart the process when SQLite is briefly unavailable.

`/readyz` is the readiness endpoint. It returns HTTP 200 only when SQLite responds, the schema matches the binary's latest migration, the ingest queue is not full and no write failure was observed in the last 60 seconds:

```json
{"ok":true,"version":"v0.1.0","uptimeSeconds":42,
 "checks":{"database":{"ok":true},"schema":{"ok":true,"version":2,"expectedVersion":2},
           "ingest":{"ok":true,"queueDepth":0,"queueSize":8192,"failed":0,
                     "recentFailures":0,"recentFailureWindowSeconds":60}}}
```

Otherwise it returns `503` with the failing check marked `"ok":false` and a short static `status` (for example `database unavailable` or `recent write failures`). The response never includes paths, configuration or raw errors.

The image's `HEALTHCHECK` (and the Compose healthcheck) use `/readyz`, so a database outage or sustained ingest failure makes the container unhealthy. Docker does not restart unhealthy containers by itself; use `/healthz` for Kubernetes liveness probes or a process supervisor and `/readyz` for readiness probes and dashboards. Compose reports the container as `healthy` after startup.

### Prometheus metrics

Set `TRICKLE_METRICS_TOKEN` to a long random value and scrape `/metrics` with a bearer token:

```bash
curl -fsS -H "Authorization: Bearer $TRICKLE_METRICS_TOKEN" http://127.0.0.1:3000/metrics
```

```yaml
scrape_configs:
  - job_name: trickle
    metrics_path: /metrics
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/trickle-metrics-token
    static_configs:
      - targets: ["127.0.0.1:3000"]
```

If `TRICKLE_METRICS_TOKEN` is unset, `/metrics` only accepts an authenticated administrator session, so Prometheus needs the token in practice. See [API](api.md#45-metrics) for every metric family. Useful queries and alerts:

```promql
# Queue utilisation and recent write failures
trickle_ingest_queue_depth / trickle_ingest_queue_capacity
trickle_ingest_recent_failures > 0
increase(trickle_ingest_failed_total[5m]) > 0

# GeoIP upstream errors
increase(trickle_geoip_upstream_errors_total[15m]) > 0

# P95 analytics query latency
histogram_quantile(0.95,
  sum by (le, query) (rate(trickle_query_duration_seconds_bucket[5m])))
```

The ingest queue is also visible in `/readyz`. If `trickle_ingest_queue_depth` stays near `trickle_ingest_queue_capacity` or `failed` keeps growing, check disk I/O and tune `TRICKLE_QUEUE_SIZE` / `TRICKLE_BATCH_SIZE`.

### Self-check

`trickle -check` validates the configuration and installation without starting the server or touching the database:

```bash
docker compose run --rm trickle -db /data/data.db -check
# Native binary:
./bin/trickle -db /var/lib/trickle/data.db -check
```

It prints one `OK` / `WARN` / `FAIL` / `SKIP` / `INFO` line per check and exits non-zero when a critical check fails. It checks configuration and `TRICKLE_SECRET`, opens an existing database read-only for schema version and `PRAGMA integrity_check`, verifies the embedded dashboard, and opens the GeoIP database that startup would use. A missing database is reported as a warning because the first start creates and migrates it; `-check` never creates, migrates or modifies the database. Run it after a restore or before an upgrade.

The SQLite page-cache ceiling is `TRICKLE_DB_CACHE_MIB + TRICKLE_DB_READ_CONNS × TRICKLE_DB_READ_CACHE_MIB` (32 MiB by default); see [Configuration](configuration.md#sqlite-memory-tuning) for the formula and measured baseline. A simple memory limit is usually enough:

```yaml
services:
  trickle:
    deploy:
      resources:
        limits:
          memory: 256M
```

## Troubleshooting

| Symptom | Check |
|---|---|
| `permission denied` opening `/data/data.db` | Bind mount ownership; the process is uid 10001. |
| Login succeeds but the session immediately expires | `TRICKLE_COOKIE_SECURE=true` while using plain HTTP, or a proxy that drops `Set-Cookie`. |
| TOTP login fails with `two-factor authentication is unavailable` | `TRICKLE_SECRET` differs from the value in effect when 2FA was enabled (changed secret, or restored with the wrong environment). Restore the original secret, sign in with a recovery code and re-enroll 2FA, or run `trickle -reset-2fa <username>` offline; see [`TRICKLE_SECRET` and two-factor authentication](#trickle_secret-and-two-factor-authentication). |
| Authenticator lost or recovery codes exhausted | Run `trickle -reset-2fa <username>` offline to disable 2FA for that account and revoke its sessions; then sign in with the password and enroll again. |
| All visitors show the proxy IP | Proxy does not set `X-Forwarded-For`, or its address is not in `TRICKLE_TRUSTED_PROXIES`. See [Behind a reverse proxy](#behind-a-reverse-proxy). |
| `website not found` in tracker requests | The site has no matching domain and no `data-website-id`. |
| Dashboard says assets are not built | You built the Go binary without `web/dist`; run `make release`, or `make web-build` before `docker build`. |
| Container unhealthy after a restore | Stale `data.db-wal` / `data.db-shm`, wrong file ownership, or a corrupt backup. |
| Startup fails with `pre-migration backup ... failed (upgrade aborted)` | `/data` is read-only or full, or a directory/file is blocking the snapshot path; the schema was not changed, so fix it and restart. |
| `-backup` exits with `backup target already exists` | Each invocation needs a fresh target path; generate a timestamped name and do not overwrite earlier backups. |
| `/metrics` returns `401` | Send `Authorization: Bearer <TRICKLE_METRICS_TOKEN>` after setting the token, or sign in as an administrator. |
| Container is unhealthy while `/healthz` returns `200` | `/readyz` is failing; check SQLite, the schema version, or recent ingest write failures. |
