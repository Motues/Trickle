# HTTP API

[简体中文](../zh-CN/api.md) · **English**

The same binary serves the dashboard, the management API, and the collection
endpoints. This document is the public contract for the management API and the
Umami-compatible collection API.

- All JSON endpoints live under `/api`.
- `/api/send` and `/api/batch` are public and do not require authentication.
- Request timestamps (`startAt`, `endAt`) are Unix **milliseconds**. Responses
  use milliseconds for ranges and series buckets, except event `createdAt`,
  which is Unix **seconds** like the tracker and database.
- Time ranges are `[startAt, endAt)`.
- Error format: `{"error":{"code":"400","message":"..."},"requestId":"..."}`;
  the HTTP status is also set. `requestId` is additive and mirrors the
  `X-Request-ID` response header.
- Every response carries `X-Request-ID`. A well-formed inbound value is reused
  so a correlation id can cross reverse proxies; otherwise a random 128-bit hex
  id is generated.
- Every state-changing request under `/api` (including login and logout) must
  send `X-Trickle-Client: dashboard`. If an `Origin` header is present, its host
  must equal the request `Host`. The only exceptions are `/api/send` and
  `/api/batch`.
- Dashboard authentication uses the HttpOnly cookie `trickle_session`
  (`SameSite=Lax`; lifetime `TRICKLE_SESSION_TTL`, 30 days by default and at
  most 90 days). The signed token carries a random `jti` naming a row in the
  `auth_session` table; a request is authenticated only while that row exists,
  is unrevoked and has not expired. Logging out, signing out of all devices,
  and changing the password or username all revoke the stored session(s), and
  the revocation is persisted in SQLite so it survives restarts. Browser
  requests on the same origin carry the cookie automatically.
- Expired `auth_session` rows are pruned on login and logout. Revoked rows are
  kept until their original expiry so the revocation state is still present
  after a restart.
- Read-only API tokens (`trickle_ro_...`) authenticate the read-only
  analytics endpoints and the badge endpoint through `Authorization: Bearer`
  or, for README badges, a `token` query parameter. They are managed with an
  admin session cookie under `/api/tokens`, store only a SHA-256 hash, and can
  be scoped to one website, expired or revoked. See §5.

## 1. Authentication

| Method | Path | Auth | Description |
|---|---|---|---|
| GET | `/api/auth/status` | no | Current session and whether any user exists |
| POST | `/api/auth/login` | no | Log in; returns `204` and sets the cookie |
| POST | `/api/auth/logout` | no | Revoke the current session and clear the cookie; always `204` |
| POST | `/api/auth/logout-all` | yes | Revoke every session of the current user and clear the cookie |
| GET | `/api/auth/me` | yes | Current user |
| PATCH | `/api/auth/me` | yes | Rename the current user |
| POST | `/api/auth/password` | yes | Change the current password |

### `GET /api/auth/status`

```json
{
  "authenticated": true,
  "hasUsers": true,
  "user": {
    "id": "...",
    "username": "admin",
    "role": "admin",
    "createdAt": 1736500000,
    "updatedAt": 1736500000
  }
}
```

When not logged in, `authenticated` is `false` and `user` is absent.
`hasUsers=false` is only possible before the first admin is created; normal
startup creates one immediately.

### `POST /api/auth/login`

```http
POST /api/auth/login
Content-Type: application/json
X-Trickle-Client: dashboard

{"username":"admin","password":"..."}
```

- `204 No Content` plus
  `Set-Cookie: trickle_session=...; Path=/; HttpOnly; SameSite=Lax`.
- `401` for a wrong username or password; the response does not say which.
- `429` after too many failures (default: 5 failures from one IP in 15 minutes,
  locked for 15 minutes). The response includes `Retry-After`.
- `400` for an invalid body or empty username/password.
- `403` when the client header is missing or `Origin` does not match.

```bash
curl -i -c cookies.txt http://127.0.0.1:3000/api/auth/login \
  -H 'Content-Type: application/json' \
  -H 'X-Trickle-Client: dashboard' \
  -d '{"username":"admin","password":"change-me"}'
```

### `POST /api/auth/logout`

- Revokes the server-side session named by the `trickle_session` cookie and
  clears the cookie.
- Always `204`, including when no cookie is sent or the cookie is already
  invalid or expired; in those cases no session is revoked and the cookie is
  simply cleared.
- Requires `X-Trickle-Client: dashboard` like every state-changing call.
- A cookie copied before logout gets `401` on every protected endpoint. The
  revocation is persisted in SQLite, so it still applies after a restart.

### `POST /api/auth/logout-all`

```http
POST /api/auth/logout-all
X-Trickle-Client: dashboard
```

- Requires a valid session.
- Revokes every active session of the signed-in account, including the one
  making the request, and clears the cookie.
- `204` on success. The old cookie from this browser and from every other
  browser is rejected with `401`.
- `401` when not signed in.
- Useful after a suspected password or cookie leak: every other browser must
  sign in again. The revocation persists across restarts.

### `GET /api/auth/me`

Returns the `User` object. Password hashes are never returned. `401` when not
authenticated.

### `PATCH /api/auth/me`

```http
PATCH /api/auth/me
Content-Type: application/json
X-Trickle-Client: dashboard

{"username":"new-name"}
```

- `200` with the updated `User`. The token embeds the username, so every old
  session of the account is revoked; the response sets a fresh
  `trickle_session` cookie backed by a new `auth_session` row for this browser.
  Cookies from every other session get `401`, and the revocation survives
  restarts.
- `400` for a blank username or one longer than 255 bytes.
- `409` when another account already uses the name.

### `POST /api/auth/password`

```http
POST /api/auth/password
Content-Type: application/json
X-Trickle-Client: dashboard

{"currentPassword":"old","newPassword":"new"}
```

- `204` on success. Every old session of the user is revoked, and a fresh
  cookie and `auth_session` row are issued for this browser. Old cookies get
  `401`, which holds across restarts.
- `400` when the new password is shorter than 8 characters.
- `401` when the current password is wrong.

## 2. Websites and instance settings

### 2.1 Instance settings (GeoIP)

| Method | Path | Description |
|---|---|---|
| GET | `/api/settings/geoip` | Current geolocation configuration and local database status |
| PUT | `/api/settings/geoip` | Change the provider or IPinfo token; applies immediately |
| POST | `/api/settings/geoip/test` | Look up one public IP with the saved configuration |
| GET | `/api/settings/geoip/local` | Local database state, download progress, and source template |
| GET | `/api/settings/geoip/local/latest` | Probe the newest published release (`refresh=1` skips the cache) |
| PUT | `/api/settings/geoip/local/source` | Change the download source template |
| POST | `/api/settings/geoip/local/download` | Download and mount a city database (asynchronous, resumable) |
| POST | `/api/settings/geoip/local/upload` | Upload a MaxMind file and mount it (`multipart/form-data`) |
| POST | `/api/settings/geoip/local/remove` | Remove the managed city database and fall back to the built-in one |

`GET` returns; the stored token is never included, only whether one exists and
a masked hint:

```json
{
  "provider": "local",
  "tokenConfigured": false,
  "tokenHint": "",
  "localSource": "embedded",
  "localCityAvailable": false,
  "updatedAt": 0
}
```

- `provider` is `local`, `ipinfo`, or `ipapi`.
- `localSource` is `embedded` (country only), `file` (a MaxMind file), or
  `none`.
- `localCityAvailable` is true when a mounted city database provides region and
  city. Online lookups are skipped when the local database already answers both.

`PUT` body:

```json
{"provider":"ipinfo","token":"optional","clearToken":false}
```

- An omitted or empty `token` keeps the stored token, so the dashboard never has
  to round-trip the secret.
- `clearToken=true` removes the token and resets the provider to `local`.
- `400` for an unknown provider, an IPinfo provider without a token, or a token
  longer than 512 bytes.
- The token is stored in the `app_setting` table. Responses only expose
  `tokenConfigured` and `tokenHint` (for example `••••abcd`).

`POST /api/settings/geoip/test` body `{"ip":"8.8.8.8"}` returns:

```json
{
  "ip": "8.8.8.8",
  "country": "US",
  "region": "California",
  "city": "Los Angeles",
  "source": "local",
  "latencyMs": 3
}
```

- `source` is `local`, `ipinfo`, or `ipapi`.
- `400` when the IP is malformed or not public.
- `502` when the configured provider fails; the message never contains the
  token.

#### Local city database

`GET /api/settings/geoip/local` reports the database actually mounted, including
the state of the background download job:

```json
{
  "source": "managed",
  "managed": true,
  "path": "/var/lib/trickle/geoip/dbip-city-lite.mmdb",
  "cityAvailable": true,
  "databaseType": "DBIP-City-Lite",
  "buildTime": 1764547200,
  "sizeBytes": 191234567,
  "urlTemplate": "https://download.db-ip.com/free/dbip-city-lite-{month}.mmdb.gz",
  "defaultUrlTemplate": "https://download.db-ip.com/free/dbip-city-lite-{month}.mmdb.gz",
  "installedMonth": "2026-12",
  "latestMonth": "2027-01",
  "latestCheckedAt": 1766188800,
  "updateAvailable": true,
  "resume": { "month": "2027-01", "bytes": 31457280, "totalBytes": 59488534 },
  "download": {
    "state": "idle",
    "month": "",
    "downloadedBytes": 0,
    "totalBytes": 0,
    "startedAt": 0,
    "finishedAt": 0,
    "error": ""
  }
}
```

- `source` is `embedded` (compiled-in countries), `file` (`TRICKLE_GEOIP_DB`),
  `managed` (downloaded or uploaded here), or `none`.
- `managed=true` marks a database this instance can remove; `file` requires an
  environment change instead.
- `buildTime` and `sizeBytes` come from the database metadata and are `0` when
  unknown.
- `installedMonth` is the release month of the managed copy (empty when it was
  uploaded). `latestMonth` is the newest published release found by the last
  check, and `updateAvailable` reports that the installed copy is older.
- `resume` only appears while an interrupted download can be continued: `bytes`
  is on disk, `totalBytes` is the archive size.
- `download.state` is `idle`, `downloading`, `validating`, `ready`, or `failed`.
  Poll this endpoint while downloading; `totalBytes=0` means the server did not
  announce a length.

`GET /api/settings/geoip/local/latest` probes for the newest published release
(HEAD, walking back at most three months from the current one) and caches the
answer for 15 minutes. It returns the same structure as the status endpoint plus
`latestMonth`, `latestCheckedAt`, and `latestError`. `?refresh=1` ignores the
cache. A failed probe still answers `200` and reports the reason in
`latestError`; the plain status endpoint never touches the network.

`PUT /api/settings/geoip/local/source` body `{"urlTemplate":"https://.../{month}.mmdb.gz"}`:
the template must contain `{month}`, only `http`/`https` is accepted, and it is
capped at 512 bytes. An empty string restores the default.

`POST /api/settings/geoip/local/download` body `{"month":"2026-12","force":false}`
(both fields optional): a missing release falls back to the most recent available
month. Returns `202` with the structure above and `download.state=downloading`.

- With `month` omitted, an already mounted release answers `409` with
  `{"error":{"code":"geo_already_current"}}` instead of downloading 60 MB again.
- `force=true` skips that check and downloads anyway (repair or explicit
  re-install).
- An interrupted download keeps its `.part` file plus the `.part.json` record
  next to it; the next attempt continues with a `Range` request, and starts over
  when the server ignores ranges or the release was republished.
- `409` while another download is running (code `409`).
- `400` when `month` is not `YYYY-MM`.

`POST /api/settings/geoip/local/upload` takes `multipart/form-data` with a `file`
field, accepts `.mmdb` and `.mmdb.gz`, caps the upload at 512 MB, and mounts the
database as soon as it validates.

`POST /api/settings/geoip/local/remove` deletes the managed file and falls back
to the built-in database (or to `TRICKLE_GEOIP_DB` when it is configured).

### 2.2 Data retention and storage

| Method | Path | Description |
|---|---|---|
| GET | `/api/settings/system/storage` | Database size, row counts, event age, and cleanup state |
| POST | `/api/settings/system/storage/pause` | Pause automatic cleanup; returns the updated status |
| POST | `/api/settings/system/storage/resume` | Resume automatic cleanup; returns the updated status |

All three require the dashboard session; the `POST` endpoints also require
`X-Trickle-Client: dashboard`. Responses expose sizes, counts, ages, and cleanup
state but never filesystem paths.

`GET` returns (and `pause`/`resume` return the same shape after applying the
change):

```json
{
  "retentionDays": 30,
  "enabled": true,
  "intervalSeconds": 3600,
  "batchSize": 2000,
  "vacuumThreshold": 50000,
  "databaseBytes": 892928,
  "walBytes": 0,
  "totalBytes": 892928,
  "events": 1200,
  "sessions": 340,
  "oldestEventAt": 1736500000,
  "newestEventAt": 1736590000,
  "running": false,
  "paused": false,
  "lastCleanupAt": 1736589600,
  "lastCleanupDurationMs": 42,
  "lastCleanupEvents": 100,
  "lastCleanupSessions": 20,
  "totalEventsDeleted": 100,
  "totalSessionsDeleted": 20,
  "lastVacuumAt": 0,
  "vacuumCount": 0
}
```

- `enabled` is true when `TRICKLE_RETENTION_DAYS` is greater than zero;
  `retentionDays`, `intervalSeconds`, `batchSize`, and `vacuumThreshold` echo the
  running configuration. They are read from the environment at startup and are
  not writable through the API. `vacuumThreshold=0` means automatic `VACUUM` is
  off.
- `databaseBytes` is the SQLite file size; `walBytes` is the current WAL file
  size and `totalBytes` their sum. `events`, `sessions`, `oldestEventAt`, and
  `newestEventAt` are point-in-time values; the timestamps are Unix seconds and
  `0` means there are no events.
- `running` is true while a cleanup or `VACUUM` is executing; `paused` is the
  persisted pause flag. `lastCleanupAt` is Unix seconds (`0` before the first
  run), `lastCleanupDurationMs` is the wall time, and `lastCleanupEvents` /
  `lastCleanupSessions` are the counts removed by that run.
  `totalEventsDeleted` / `totalSessionsDeleted` accumulate since process start.
  `lastVacuumAt` is Unix seconds (`0` if never) and `vacuumCount` counts
  completed `VACUUM` runs in this process.
- `lastCleanupError` is present only when the last cleanup or space reclaim
  reported a failure; a context cancellation or pause is not an error.
- A paused job starts no new cleanup, and an in-flight cleanup stops after its
  current batch. Pausing is persisted in `app_setting` and survives restarts;
  resuming schedules a cleanup shortly instead of waiting a full interval.
- `401` without a session, `403` without the client header on `POST`, and `503`
  if the server was started without a retention manager.
- Cleanup removes expired events and sessions only. Soft-deleted websites are
  not purged automatically, and backups are never modified.

### 2.3 Websites

| Method | Path | Description |
|---|---|---|
| GET | `/api/websites` | List websites with today's pageviews/visitors |
| POST | `/api/websites` | Create a website |
| GET | `/api/websites/{id}` | Website details |
| PATCH | `/api/websites/{id}` | Update name, domain, or timezone |
| DELETE | `/api/websites/{id}` | Soft-delete, `204` |
| POST | `/api/websites/{id}/reset` | Delete the website's events and sessions, `204` |

`Website`:

```json
{
  "id": "6d1c...",
  "name": "My Blog",
  "domain": "example.com",
  "timezone": "Asia/Shanghai",
  "createdAt": 1736500000,
  "updatedAt": 1736500000
}
```

`GET /api/websites` returns:

```json
{
  "data": [
    { "...Website": "...", "pageviews": 123, "visitors": 45 }
  ]
}
```

`domain` is used both for display and for resolving a website when
`data-website-id` is omitted. It may contain multiple domains separated by
commas/semicolons/whitespace, or `*.example.com` wildcards. Changes invalidate
the domain index immediately.

`pageviews` and `visitors` cover the current day in the website's timezone,
starting at 00:00.

`POST /api/websites` body (`timezone` defaults to `UTC`):

```json
{"name":"My Blog","domain":"example.com","timezone":"Asia/Shanghai"}
```

- `201` with the `Website`.
- `400` for an empty name, a name longer than 100 characters, a domain longer
  than 500 characters, or an invalid timezone.

`PATCH` accepts any subset of `name`, `domain`, and `timezone` and returns the
updated `Website`.

`DELETE` is a soft delete: the website disappears from the API and dashboard,
but its rows remain in the database. Automatic retention cleans up its events
and sessions once they expire, but the website row itself is not purged
automatically in this release.

`POST /api/websites/{id}/reset` permanently deletes that website's events and
sessions. It also flushes the analytics response cache.

## 3. Analytics queries

Common query parameters:

| Parameter | Description |
|---|---|
| `startAt` / `endAt` | Unix milliseconds; defaults to the last 24 hours |
| `unit` | `hour`, `day`, `week`, or `month`; chosen from the range when omitted |
| `filter` | Repeatable `field:op:value`, up to 10 filters |
| `compare` | `prev` adds the previous equal-length period to `stats` |

Filter operators:

- `eq` / `neq`: exact match.
- `contains`: `LIKE %value%` with escaping.
- `in`: comma-separated values, up to 20.

Allowed filter fields (anything else returns `400`):

`path`, `referrer`, `channel`, `country`, `region`, `city`, `browser`, `os`,
`device`, `screen`, `language`, `hostname`, `event`, `tag`, `utm_source`,
`utm_medium`, `utm_campaign`, `utm_content`, `utm_term`.

Example:

```text
?startAt=1736500000000&endAt=1736586400000&filter=path:eq:/pricing&filter=country:in:CN,US
```

Constraints: `endAt > startAt`, maximum range 5 years; invalid parameters return
`400`.

### 3.1 `GET /api/websites/{id}/stats`

```json
{
  "pageviews": 1234,
  "visitors": 567,
  "visits": 890,
  "bounces": 321,
  "totaltime": 45678,
  "comparison": {
    "pageviews": 1100,
    "visitors": 500,
    "visits": 800,
    "bounces": 300,
    "totaltime": 40000
  },
  "range": {
    "startAt": 1736500000000,
    "endAt": 1736586400000,
    "unit": "day",
    "timezone": "Asia/Shanghai"
  }
}
```

- `totaltime` is in seconds; average duration is `totaltime / visits`.
- `comparison` is `null` unless `compare=prev` is set.

### 3.2 `GET /api/websites/{id}/pageviews`

```json
{
  "unit": "hour",
  "series": [
    {"t": 1736500000000, "pageviews": 10, "sessions": 4},
    {"t": 1736503600000, "pageviews": 0, "sessions": 0}
  ],
  "range": {
    "startAt": 1736500000000,
    "endAt": 1736586400000,
    "unit": "hour",
    "timezone": "Asia/Shanghai"
  }
}
```

- Returns continuous buckets for the range, filling missing buckets with zero.
- `t` is the bucket start in milliseconds.
- `sessions` is `COUNT(DISTINCT session_id)` in the bucket.
- Buckets use local calendar boundaries in the website timezone: day, week
  (Monday) and month buckets start at local midnight. A DST day can be 23 or
  25 hours long; hourly buckets skip the nonexistent spring-forward hour and
  keep both occurrences of a repeated fall-back hour.

### 3.3 `GET /api/websites/{id}/metrics`

Query parameters: `type` (required), `limit` (default 20, max 100), `offset`
(default 0), `search` (substring match on the value).

`type` values:

| Type | Meaning | Example value |
|---|---|---|
| `path` | Page path | `/pricing` |
| `entry` | Entry page of a visit | `/` |
| `exit` | Exit page of a visit | `/checkout` |
| `referrer` | Referrer domain | `google.com` |
| `channel` | Channel classification | `Organic Search` |
| `country` / `region` / `city` | Geography | `CN` / `Beijing` |
| `browser` / `os` / `device` / `screen` / `language` | Client | `Chrome` |
| `hostname` | Hostname | `example.com` |
| `event` | Custom event name | `signup` |
| `tag` | Event tag | `docs` |
| `utm_source` / `utm_medium` / `utm_campaign` / `utm_content` / `utm_term` | UTM | `newsletter` |

Response:

```json
{
  "type": "path",
  "values": [
    {"value": "/", "count": 100, "visitors": 50},
    {"value": "/pricing", "count": 40, "visitors": 30}
  ]
}
```

- `count` is the event count. For `entry`/`exit` it is the visit count.
- `visitors` is the distinct visitor count.
- Empty values are shown as `(not set)`; an empty referrer is `(direct)`.
- `entry` and `exit` cannot be used as `filter` fields (`400`).

### 3.4 `GET /api/websites/{id}/events`

Query parameters: `page` (1-based, default 1), `pageSize` (default 50, max 200),
`event` (exact event name), `search` (path/title/event/referrer), plus the common
range/filter parameters.

```json
{
  "data": [
    {
      "id": 42,
      "websiteId": "6d1c...",
      "sessionId": "...",
      "visitId": "...",
      "createdAt": 1736500000,
      "eventType": 1,
      "urlPath": "/pricing",
      "urlQuery": "",
      "pageTitle": "Pricing",
      "hostname": "example.com",
      "referrerPath": "/",
      "referrerDomain": "google.com",
      "utmSource": "",
      "utmMedium": "",
      "utmCampaign": "",
      "utmContent": "",
      "utmTerm": "",
      "eventName": "",
      "tag": "",
      "props": "{}",
      "lcp": 1.2,
      "inp": 80,
      "cls": 0.01,
      "fcp": 0.8,
      "ttfb": 0.3
    }
  ],
  "page": 1,
  "pageSize": 50,
  "total": 123,
  "range": {
    "startAt": 1736500000000,
    "endAt": 1736586400000,
    "unit": "day",
    "timezone": "Asia/Shanghai"
  }
}
```

- `createdAt` is Unix seconds; the dashboard formats it in the website timezone.
- `props` is a JSON string; parse it client-side.
- Performance fields may be `null`.

### 3.5 `GET /api/websites/{id}/sessions`

Query parameters: `page`, `pageSize` (default 20, max 100), `search`, plus the
common range/filter parameters.

```json
{
  "data": [
    {
      "id": "abc...",
      "browser": "Chrome",
      "os": "Windows",
      "device": "Desktop",
      "screen": "1920x1080",
      "language": "zh-CN",
      "country": "CN",
      "region": "Beijing",
      "city": "Beijing",
      "distinctId": "",
      "props": "{}",
      "createdAt": 1736500000,
      "lastAt": 1736503600,
      "pageviews": 3,
      "events": 1,
      "visits": 2,
      "duration": 3600
    }
  ],
  "page": 1,
  "pageSize": 20,
  "total": 2,
  "range": {
    "startAt": 1736500000000,
    "endAt": 1736586400000,
    "unit": "day",
    "timezone": "Asia/Shanghai"
  }
}
```

- Only sessions with events in the range are returned.
- `createdAt` is the session creation time; `lastAt` is the last event in the
  range.
- `events` counts custom/performance events; `pageviews` counts page views;
  `duration = lastAt - first event in range` (seconds, at least 0).

### 3.6 `GET /api/websites/{id}/sessions/{sessionId}`

```json
{
  "session": {
    "id": "abc...",
    "websiteId": "...",
    "browser": "Chrome",
    "os": "Windows",
    "device": "Desktop",
    "screen": "1920x1080",
    "language": "zh-CN",
    "country": "CN",
    "region": "Beijing",
    "city": "Beijing",
    "distinctId": "",
    "props": "{}",
    "createdAt": 1736500000
  },
  "visits": [
    {
      "id": "v1...",
      "startAt": 1736500000,
      "endAt": 1736500300,
      "pageviews": 2,
      "events": 1,
      "entry": "/",
      "exit": "/about"
    }
  ],
  "events": [{"...Event": "..."}]
}
```

- `events` are ordered by time ascending, at most 1000.
- A session that does not belong to the website returns `404`.

### 3.7 `GET /api/websites/{id}/realtime`

Query parameters: `minutes` (1–60, default 5).

```json
{
  "visitors": 3,
  "pageviews": 12,
  "series": [
    {"t": 1736500000000, "pageviews": 2, "sessions": 1}
  ],
  "pages": [{"value": "/", "count": 5, "visitors": 2}],
  "referrers": [{"value": "google.com", "count": 3, "visitors": 2}],
  "countries": [{"value": "CN", "count": 3, "visitors": 2}],
  "updatedAt": 1736503600000
}
```

- Counts cover the last `minutes` minutes.
- `series` always contains the last 30 one-minute buckets, zero-filled.
- `pages`, `referrers`, and `countries` each return the top 5.

### 3.8 `GET /api/websites/{id}/export`

Query parameters: common range/filter parameters, plus `type` (`all` by default,
`pageview`, `custom`, or `performance`) and `event` (exact event name).

Returns `text/csv; charset=utf-8` with a UTF-8 BOM (for Excel). Columns:

```text
created_at,date,url_path,url_query,page_title,referrer_domain,country,region,city,
browser,os,device,screen,language,event_type,event_name,tag,session_id,visit_id,props
```

- `date` is RFC3339 in the website timezone.
- Streaming output; no row limit.

### 3.9 `GET /api/websites/{id}/vitals`

Core Web Vitals aggregates over performance events (`event_type = 5`) in the
range. It accepts the common range, `filter`, and `search` parameters plus:

| Parameter | Description |
|---|---|
| `limit` | Number of pages returned; default 10, max 50 |
| `minSamples` | Minimum performance samples for a page to be listed; default 5, max 1000 |

```json
{
  "range": {
    "startAt": 1736500000000,
    "endAt": 1736586400000,
    "unit": "day",
    "timezone": "Asia/Shanghai"
  },
  "overall": {
    "lcp": {"p75": 2150, "samples": 42, "rating": "good"},
    "inp": {"p75": 250, "samples": 38, "rating": "needs-improvement"},
    "cls": {"p75": 0.3, "samples": 42, "rating": "poor"},
    "fcp": {"p75": 1400, "samples": 42, "rating": "good"},
    "ttfb": {"p75": 900, "samples": 44, "rating": "needs-improvement"}
  },
  "pages": [
    {
      "value": "/",
      "samples": 30,
      "metrics": {
        "lcp": {"p75": 2100, "samples": 30, "rating": "good"},
        "inp": {"p75": 180, "samples": 26, "rating": "good"},
        "cls": {"p75": 0.05, "samples": 30, "rating": "good"},
        "fcp": {"p75": 1200, "samples": 30, "rating": "good"},
        "ttfb": {"p75": 600, "samples": 30, "rating": "good"}
      }
    }
  ],
  "devices": [
    {
      "value": "desktop",
      "samples": 40,
      "metrics": {
        "lcp": {"p75": 2050, "samples": 40, "rating": "good"},
        "inp": {"p75": 210, "samples": 36, "rating": "needs-improvement"},
        "cls": {"p75": 0.04, "samples": 40, "rating": "good"},
        "fcp": {"p75": 1300, "samples": 40, "rating": "good"},
        "ttfb": {"p75": 620, "samples": 40, "rating": "good"}
      }
    }
  ],
  "browsers": [
    {
      "value": "Chrome",
      "samples": 35,
      "metrics": {
        "lcp": {"p75": 2100, "samples": 35, "rating": "good"},
        "inp": {"p75": 230, "samples": 31, "rating": "needs-improvement"},
        "cls": {"p75": 0.05, "samples": 35, "rating": "good"},
        "fcp": {"p75": 1250, "samples": 35, "rating": "good"},
        "ttfb": {"p75": 650, "samples": 35, "rating": "good"}
      }
    }
  ]
}
```

- Every metric is `{"p75": number|null, "samples": number, "rating": string|null}`.
  `samples` counts non-null values for that metric only; each metric has its
  own sample set, so an event missing LCP still contributes to INP.
- `p75` is the nearest-rank 75th percentile: with `n` non-null samples sorted
  ascending, it is the value at 1-based rank `ceil(0.75 * n)` (0-based index
  `ceil(0.75 * n) - 1`). `p75` and `rating` are `null` when `samples` is 0.
- Units are the tracker units: LCP, INP, FCP, and TTFB in milliseconds; CLS is
  unitless.
- Ratings use the Core Web Vitals thresholds:
  - LCP: good `<= 2500` ms, poor `> 4000` ms
  - INP: good `<= 200` ms, poor `> 500` ms
  - CLS: good `<= 0.10`, poor `> 0.25`
  - FCP: good `<= 1800` ms, poor `> 3000` ms
  - TTFB: good `<= 800` ms, poor `> 1800` ms

  Values outside the good and poor bounds are `needs-improvement`.
- `overall` covers every filtered performance event. `pages` keeps pages with
  at least `minSamples` performance samples (events with at least one non-null
  metric), ordered by sample count descending then path ascending, and returns
  at most `limit` rows. `devices` and `browsers` return every group with at
  least one sample in the same order; empty values are grouped as `(not set)`.
- A group row `samples` counts events with at least one non-null metric; each
  metric inside `metrics` has its own independent `samples`.
- Only performance events (`event_type = 5`) contribute. `filter` and `search`
  narrow every breakdown the same way as the other analytics endpoints.
- Cached for 30 seconds like `stats`, `pageviews`, and `metrics`.

### 3.10 `GET /api/websites/{id}/overview`

The dashboard overview in one response. Query parameters: the common range,
filter, `unit` and `search` parameters, plus `compare` (`prev` adds the previous
equal-length period to `stats`).

```json
{
  "stats": {
    "pageviews": 1234,
    "visitors": 567,
    "visits": 890,
    "bounces": 321,
    "totaltime": 45678,
    "comparison": null,
    "range": {"startAt": 1736500000000, "endAt": 1736586400000, "unit": "day", "timezone": "Asia/Shanghai"}
  },
  "pageviews": {
    "unit": "day",
    "series": [{"t": 1736500000000, "pageviews": 10, "sessions": 4}],
    "range": {"startAt": 1736500000000, "endAt": 1736586400000, "unit": "day", "timezone": "Asia/Shanghai"}
  },
  "metrics": {
    "path": [{"value": "/", "count": 100, "visitors": 50}],
    "referrer": [],
    "browser": [],
    "os": [],
    "device": [],
    "country": [{"value": "CN", "count": 80, "visitors": 40}],
    "region": [],
    "city": [],
    "channel": [],
    "event": []
  },
  "countries": [
    {"value": "CN", "count": 80, "visitors": 40}
  ]
}
```

- `stats` is identical to `GET /stats` for the same query, including
  `comparison` when `compare=prev`.
- `pageviews` is identical to `GET /pageviews`.
- `metrics` always contains the ten overview dimensions (`path`, `referrer`,
  `browser`, `os`, `device`, `country`, `region`, `city`, `channel`, `event`),
  each limited to the top 10. `search` filters values the same way as on
  `/metrics`.
- `countries` is the complete country list (`limit=100`, same rows as
  `/metrics?type=country`). The map uses it and the country card reuses its top
  ten, so the country dimension is queried once.
- `events`, `sessions`, and `realtime` have no combined form.

## 4. Collection and health endpoints

| Method | Path | Description |
|---|---|---|
| POST | `/api/send` | Tracker collection, CORS, no auth; `website` may be omitted |
| POST | `/api/batch` | Offline replay, at most 500 requests |
| GET | `/script.js` | Embedded tracker script (ETag) |
| GET | `/healthz` | Minimal liveness probe |
| GET | `/readyz` | Readiness probe (database, schema, ingest queue) |
| GET | `/metrics` | Prometheus metrics (bearer token or admin session) |

### 4.1 `/api/send`

```http
POST /api/send
Content-Type: application/json
x-umami-cache: <opaque>        # absent on the first request

{"type":"event","payload":{"website":"<uuid>","url":"https://example.com/","title":"Home"}}
```

```json
{"cache":"v1....","sessionId":"...","visitId":"..."}
```

- `200` with JSON is required for the tracker to keep its cache token.
- `400` for an invalid payload or an unknown website.
- `429` when the client IP exceeds its collection budget; `Retry-After` holds
  the number of seconds to wait.
- `503` when the instance is at its in-flight ceiling, or while shutting down.
- Bot requests receive `200 {"beep":"boop"}` and are not stored.

When `payload.website` is empty, the server resolves the website by hostname:

- It uses the host from `payload.url`, falling back to `payload.hostname`.
- It normalizes the hostname: lowercase, strip scheme/port/path/query, trailing
  dot, and a leading `www.`.
- The website's `domain` field may list multiple domains and may use
  `*.example.com` / `.example.com` wildcards.
- The earliest-created matching website wins.
- The domain index is cached for 60 seconds and invalidated on website changes.
- No match returns
  `400 {"error":{"code":"400","message":"website not found"},"requestId":"..."}`.

`x-umami-website-id` and `x-umami-hostname` headers are accepted for
compatibility, but the payload is authoritative.

### 4.2 `/api/batch`

```http
POST /api/batch
Content-Type: application/json

[{"type":"event","payload":{...}}, ...]
```

- At most 500 requests and 2 MiB body.
- Returns `204`; individual invalid items are logged and skipped.
- No authentication.

### 4.3 `/healthz`

```json
{"ok": true}
```

The liveness endpoint only reports that the process is alive and able to answer
HTTP. It performs no database or queue checks and always returns `200` while
the server is running, so a dependency outage does not trigger a restart loop.
It is unauthenticated and deliberately minimal: use `/readyz` for dependency
status and `/metrics` for the ingest counters.

### 4.4 `/readyz`

```json
{
  "ok": true,
  "version": "v0.1.0",
  "uptimeSeconds": 42,
  "checks": {
    "database": {"ok": true},
    "schema": {"ok": true, "version": 2, "expectedVersion": 2},
    "ingest": {
      "ok": true,
      "queueDepth": 0,
      "queueSize": 8192,
      "failed": 0,
      "recentFailures": 0,
      "recentFailureWindowSeconds": 60
    }
  }
}
```

Returns `200` when every check passes and `503` when one fails. The endpoint is
unauthenticated for orchestrators, but it never contains file paths,
configuration values or raw error strings; details stay in the server log.

- `database`: SQLite ping; failure reports `{"ok":false,"status":"database unavailable"}`.
- `schema`: compares the applied goose schema version with the newest
  migration embedded in the binary. Statuses include `migrations pending`,
  `database schema is newer than this binary` and `database unavailable`.
- `ingest`: reports `queueDepth` against `queueSize`, the cumulative
  `failed` counter and `recentFailures` observed within the last 60 seconds.
  It fails with `status: "recent write failures"` while failures were seen in
  that window, or `status: "queue full"` when the queue is at capacity. A
  failure keeps readiness false for the window even if a later write succeeds.

Use `/healthz` for liveness probes and `/readyz` for readiness probes and
container health checks.

### 4.5 `/metrics`

Prometheus text exposition format (`text/plain; version=0.0.4`). Access is
protected:

- With `TRICKLE_METRICS_TOKEN` set, send
  `Authorization: Bearer <token>` (compared in constant time).
- An authenticated administrator session cookie is accepted too.
- With the token unset, only an administrator session is accepted; there is no
  unauthenticated loopback exception.
- Unauthorized requests receive `401` with the normal JSON error envelope
  (including `requestId`). When a token is configured, the response also
  carries `WWW-Authenticate: Bearer`.

Metric families:

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `trickle_build_info` | gauge | `version` | Always `1`; build version label. |
| `trickle_uptime_seconds` | gauge | | Seconds since the server started. |
| `trickle_ingest_queue_depth` | gauge | | Events waiting in the ingest queue. |
| `trickle_ingest_queue_capacity` | gauge | | Configured queue size. |
| `trickle_ingest_enqueued_total` | counter | | Events submitted to the queue. |
| `trickle_ingest_written_total` | counter | | Events written to SQLite. |
| `trickle_ingest_batches_total` | counter | | Successful write batches. |
| `trickle_ingest_failed_total` | counter | | Failed write batches and identify updates. |
| `trickle_ingest_dropped_total` | counter | | Events permanently dropped after ingest retries were exhausted. |
| `trickle_ingest_retried_total` | counter | | Ingest write attempts retried after transient storage errors. |
| `trickle_ingest_recent_failures` | gauge | | Ingest failures observed within the readiness window. |
| `trickle_http_requests_total` | counter | `method`, `route`, `status` | HTTP requests handled. |
| `trickle_http_request_duration_seconds` | histogram | `method`, `route` | HTTP request duration. |
| `trickle_query_duration_seconds` | histogram | `query` | Analytics query endpoint duration. |
| `trickle_geoip_upstream_requests_total` | counter | `provider` | Online GeoIP lookups attempted. |
| `trickle_geoip_upstream_errors_total` | counter | `provider` | Online GeoIP lookups that failed. |

`route` is the chi route pattern (for example
`/api/websites/{websiteID}/stats`), never the raw path, so website IDs and
asset names do not become label values. `query` is one of `stats`,
`pageviews`, `metrics`, `events`, `sessions`, `session`, `realtime` or
`export`; it includes cache lookups and response rendering. `provider` is
`ipinfo` or `ipapi`; local lookups are not counted. Histograms use buckets
from 5 ms to 10 s plus `+Inf`.

## 5. Read-only API tokens and badges

Read-only API tokens let scripts, dashboards and README badges read analytics
without an admin session. They can never change data or settings. A token is
identified by the prefix `trickle_ro_`, and the full plaintext is shown exactly
once when the token is created or rotated. Only its SHA-256 hex digest is
stored in the `api_token` table (with a non-reversible display prefix), so a
copy of the database cannot be used to recover the token.

### 5.1 Managing tokens

Token management requires an admin session cookie. Bearer tokens are rejected
on these endpoints, and mutations require the `X-Trickle-Client: dashboard`
header like every other state-changing `/api` request.

| Method | Path | Description |
|---|---|---|
| GET | `/api/tokens` | List tokens (metadata only) |
| POST | `/api/tokens` | Create a token; the plaintext is returned once |
| POST | `/api/tokens/{id}/rotate` | Replace the token hash; the new plaintext is returned once |
| DELETE | `/api/tokens/{id}` | Revoke a token (`204`) |

`GET /api/tokens` returns `{"data": [...]}`. Each `APIToken` is:

```json
{
  "id": "53d1...",
  "name": "README badge",
  "prefix": "trickle_ro_AbCdEf",
  "websiteId": "",
  "createdAt": 1736500000,
  "lastUsedAt": null,
  "expiresAt": 1739092000,
  "revokedAt": null
}
```

- `websiteId` is `""` for every live website, otherwise the only website the
  token may read.
- All timestamps are Unix **seconds**. `lastUsedAt`, `expiresAt`, and
  `revokedAt` are `null` when unset.
- The plaintext token and its hash are never included in list responses.

Create a token with `POST /api/tokens`:

```http
POST /api/tokens
Content-Type: application/json
X-Trickle-Client: dashboard

{"name":"README badge","websiteId":"<website-id>","expiresAt":1739092000}
```

- `name` is trimmed and required (1–100 bytes); `websiteId` may be omitted or
  `""` for all websites, and a non-empty value must name a live website;
  `expiresAt` is optional and must be a future Unix second. Omit it (or send
  `null`) for a token that never expires.
- `201` with the `APIToken` fields plus `"token": "trickle_ro_..."` — this is
  the only time the plaintext is returned.
- `400` for an invalid body, blank or too-long name, or non-future `expiresAt`;
  `404` for an unknown or deleted `websiteId`; `401` without an admin session;
  `403` without the client header.

```bash
curl -i -b cookies.txt https://analytics.example.com/api/tokens \
  -H 'Content-Type: application/json' \
  -H 'X-Trickle-Client: dashboard' \
  -d '{"name":"README badge","websiteId":"<website-id>"}'
```

`POST /api/tokens/{id}/rotate` issues a new plaintext token for the same row:
the name, scope and expiry stay unchanged, the new hash replaces the old one,
and the old token starts returning `401` immediately. It returns `200` with
the `APIToken` fields plus the new `token` (shown once). Rotating an unknown
token returns `404`; rotating a revoked or expired token returns `409` with
`"token is revoked"` or `"token is expired"`.

`DELETE /api/tokens/{id}` marks the token revoked (`revokedAt` is set) and
returns `204`. Revocation is immediate and idempotent: repeating it returns
`204` and keeps the original `revokedAt`. An unknown ID returns `404`. Later
requests using the token get `401`.

Successful authentication records `lastUsedAt`. To keep read traffic off the
single SQLite writer, the timestamp is written at most once per token per
minute; a quieter token may therefore show a timestamp up to about a minute
behind. Authentication still checks the database on every request, so
revocation and expiry are immediate.

Token validation uses a constant-time digest comparison and does not reveal
whether an unknown, revoked or expired credential failed. Tokens are never
written to logs; the access log records the path only, never the query string
or `Authorization` header.

### 5.2 Using a read-only token

Send the token as `Authorization: Bearer <token>`:

```bash
curl -H 'Authorization: Bearer trickle_ro_...' \
  'https://analytics.example.com/api/websites/<website-id>/stats?startAt=1736500000000&endAt=1736586400000'
```

The following endpoints accept either a dashboard session cookie or a
read-only token, and support both `GET` and `HEAD`:

- `GET /api/websites` — a website-scoped token sees only its own website
- `GET /api/websites/{id}`
- `GET /api/websites/{id}/stats`
- `GET /api/websites/{id}/pageviews`
- `GET /api/websites/{id}/metrics`
- `GET /api/websites/{id}/events`
- `GET /api/websites/{id}/sessions`
- `GET /api/websites/{id}/sessions/{sessionId}`
- `GET /api/websites/{id}/realtime`
- `GET /api/websites/{id}/export`

Response bodies are identical to cookie-authenticated requests. A valid
session cookie still works everywhere; when a request carries both a valid
cookie and a token, the cookie identity is used.

Everything else stays behind the admin session: `/api/auth/*` (apart from the
public status, login and logout calls), `/api/settings/*`, `/api/tokens*` and
every write method (`POST`, `PATCH`, `PUT`, `DELETE`) reject bearer-only
requests with `401`. The public collection endpoints `/api/send` and
`/api/batch` remain public and do not use tokens. A website-scoped token receives
`404` for any other website ID, the same answer as for a non-existent website,
so it cannot probe which other websites exist. Missing, malformed, unknown,
revoked or expired tokens receive
`401 {"error":{"code":"401","message":"unauthorized"}}`.

### 5.3 Badge endpoint

`GET /badge/{websiteId}.svg` (also `HEAD`) returns an SVG status badge for a
website. No dashboard session is needed, but it still requires a read-only
token that allows the website. The token can be passed either as
`Authorization: Bearer <token>` or, for GitHub READMEs that cannot set
headers, as the `token` query parameter:

```markdown
![Pageviews](https://analytics.example.com/badge/<website-id>.svg?token=trickle_ro_...)
```

When both are present, the `Authorization` header wins. Query parameters:

| Parameter | Values | Default | Meaning |
|---|---|---|---|
| `metric` | `pageviews`, `visitors` | `pageviews` | Metric shown on the badge |
| `period` | `today`, `24h`, `7d`, `30d` | `today` | Time window |
| `label` | up to 64 characters | `Pageviews` / `Visitors` | Optional custom label |

- `today` uses the website's local day (midnight to midnight in its timezone,
  DST-aware) and the same totals as `analytics.Today`, matching the website
  list and the overview's "today" numbers.
- `24h`, `7d` and `30d` are rolling windows ending at the server's current
  time (including the current second) and use the same `Stats` totals as the
  overview for the equivalent range.
- The value is rendered as a raw integer (not abbreviated). The SVG is valid
  XML with `role="img"`, `<title>`, and `aria-label`; the custom `label` is
  XML-escaped and control characters or invalid UTF-8 are rejected.
- `200` responses carry `Content-Type: image/svg+xml; charset=utf-8`,
  `Cache-Control: public, max-age=60`, and `Vary: Authorization`. Because the
  response may be cached for up to a minute, a badge can trail the dashboard by
  up to about 60 seconds.

Errors use the normal JSON error format:

| Status | When |
|---|---|
| `400` | `metric` or `period` is not one of the values above, or `label` is too long or contains control characters |
| `401` | Missing, malformed, unknown, revoked or expired token |
| `403` | Token is scoped to a different website (the response does not reveal whether the requested website exists or its name) |
| `404` | Allowed token, but the website does not exist |
| `405` | Method other than `GET` or `HEAD` |
| `429` | Per-IP badge rate limit exceeded; `Retry-After` holds the wait in seconds |

Badge requests are throttled per client IP with a token bucket of **120
requests per minute** (burst 120); `X-Forwarded-For` is honored only from
trusted proxies. The limiter is in memory, so counters reset on restart.

Because a README badge carries the token in the query string, treat the badge
URL as a secret: it can appear in browser history, reverse-proxy logs, or
GitHub's rendered page. Trickle's own access log omits query strings and
`Authorization` headers, but other proxies may not. Prefer `Authorization:
Bearer` for scripts, serve Trickle over HTTPS, and rotate or revoke the token
if a badge URL leaks. Each token stores only its hash, so a leaked database
does not expose usable tokens.

## 6. Read-only share links

Share links expose a public, read-only aggregate dashboard for one website.
They never require the dashboard cookie, never expose event or session detail,
custom event properties, visitor identifiers or CSV export, and enforce the
creator's filters on the server for every query.

### 6.1 Management endpoints

All management endpoints require a signed-in dashboard session and the
`X-Trickle-Client: dashboard` header (plus a matching `Origin` when present).

| Method | Path | Description |
|---|---|---|
| GET | `/api/websites/{id}/shares` | List share links (`{"data":[...]}`) |
| POST | `/api/websites/{id}/shares` | Create a share link; returns the URL once |
| POST | `/api/websites/{id}/shares/{shareId}/rotate` | Replace the token; old URL fails immediately |
| DELETE | `/api/websites/{id}/shares/{shareId}` | Revoke the link (`204`, idempotent) |

Share object:

```json
{
  "id": "...",
  "name": "Weekly report",
  "prefix": "trickle_sh_AbCdEf12",
  "filters": ["path:eq:/pricing", "country:in:CN,US"],
  "expiresAt": 1736586400000,
  "hasPassword": true,
  "createdAt": 1736500000000,
  "lastUsedAt": null,
  "revokedAt": null
}
```

`createdAt`, `expiresAt`, `lastUsedAt` and `revokedAt` are Unix
milliseconds; `expiresAt`, `lastUsedAt` and `revokedAt` are `null` when
absent. The token, its hash and the password hash are never returned by the
list endpoint. `prefix` is a display-only token prefix. Tokens are
`trickle_sh_` followed by 32 random bytes encoded as base64url; only the
SHA-256 hex hash is stored.

Create request:

```json
{
  "name": "Weekly report",
  "filters": ["path:eq:/pricing", "country:in:CN,US"],
  "expiresAt": 1736586400000,
  "password": "at-least-8-bytes"
}
```

- `name`: required, trimmed, at most 100 bytes.
- `filters`: optional array of up to 10 `field:op:value` strings using the
  same fields and operators as §3. They are validated by the analytics parser
  and stored canonically; every public query ANDs them in.
- `expiresAt`: optional Unix milliseconds, strictly in the future (stored as
  Unix milliseconds).
- `password`: optional; 8 to 1024 bytes (the dashboard password policy).
  Stored as a PBKDF2-SHA256 hash. Empty or omitted means no password.
- Response: `201` with the share object plus one-time `token` and `link`
  (`http(s)://<host>/#/share/<token>`). The plaintext token and full URL are
  returned only here and from rotate; they cannot be retrieved again.
- Errors: `400` for validation (empty/too-long name, invalid filter, more than
  10 filters, expiry not in the future, password too short/long, invalid
  body), `401` without a dashboard session, `403` without the client header,
  `404` for an unknown or soft-deleted website, or a share belonging to
  another website.
- Rotate returns `200` with the updated share object plus a fresh one-time
  `token` and `link`; the old URL stops resolving immediately. Rotating a
  revoked or expired share returns `409`; an unknown share returns `404`.
- Revoke returns `204` even when the share was already revoked; later public
  requests get `410`. Revoking an unknown share returns `404`.

### 6.2 Public endpoints

| Method | Path | Auth | Description |
|---|---|---|---|
| GET | `/api/public/share/{token}` | link (+ grant if password) | Minimal metadata |
| POST | `/api/public/share/{token}/unlock` | link | Exchange password for a grant |
| GET | `/api/public/share/{token}/stats` | link (+ grant if password) | Headline totals |
| GET | `/api/public/share/{token}/pageviews` | link (+ grant if password) | Time series |
| GET | `/api/public/share/{token}/metrics` | link (+ grant if password) | Aggregate breakdown |

These routes are unauthenticated and never use the dashboard session. Only
`POST .../unlock` is exempt from the CSRF client header; every other non-GET
path keeps the normal CSRF rules. None of `/events`, `/sessions`, `/export`,
`/realtime`, `/reset` or any write operation exists under the public prefix.

Link state and errors:

- Missing, malformed or unknown token, or a share whose website was
  soft-deleted: `404` with code `share_not_found`.
- Revoked link: `410` code `share_revoked`. Expired link: `410` code
  `share_expired`. Both are checked on every request (public responses are
  not cached), so they take effect immediately.
- Password-protected link without a valid grant: `401` code
  `password_required` from every public endpoint, including metadata; no
  statistics are returned.
- Every public response sets `Cache-Control: no-store`.

Metadata response; it never contains the token/hash or admin fields:

```json
{
  "websiteName": "Example",
  "timezone": "Asia/Shanghai",
  "filters": ["path:eq:/pricing"],
  "hasPassword": true,
  "expiresAt": 1736586400000
}
```

Password flow:

1. `POST /api/public/share/{token}/unlock` with `{"password":"..."}`.
2. Success: `200` `{"grant":"sg1....","expiresAt":1736503600000}` (Unix
   milliseconds, one hour). Send the grant on every following public request
   as `X-Trickle-Share-Grant: <grant>`. Grants are HMAC-SHA256 signed with the
   server secret, bound to one share ID, and expire after one hour (or when the
   link is revoked or expired); a grant is not accepted for another share.
3. Wrong password: `401` code `invalid_password`. Empty password: `400`.
   Unlocking a link without a password: `400` code `password_not_required`.
4. Failed unlocks are throttled per client IP like dashboard logins: after 5
   failures that IP receives `429` with `Retry-After` and is blocked for 15
   minutes (using a limiter separate from dashboard login).

Public analytics query parameters: `startAt`/`endAt` (Unix milliseconds;
default the last 24 hours; `endAt > startAt`; range at most 5 years),
`unit` (`hour`, `day`, `week` or `month`), `compare=prev`, and `search`
(at most 200 characters). The share's saved filters are always ANDed in; a
caller-supplied `filter` parameter is rejected with `400` (`filter is fixed
by the share link`) so the scope cannot be widened. `compare` only accepts
`prev`. Buckets use the website timezone.

Responses use the same aggregate shapes as §3.1–§3.3. Public `metrics`
accepts only aggregate metric types (`path`, `entry`, `exit`, `referrer`,
`channel`, `country`, `region`, `city`, `browser`, `os`, `device`,
`screen`, `language`, `hostname`, `event`, `tag` and `utm_*`), with
`limit` 1–100 and `offset >= 0`; unknown types or out-of-range paging return
`400`. Responses contain aggregate values, counts and visitors only — no
event/session rows, `sessionId`, `props`, IP data or export. Successful
public access records `last_used_at` on the link (at most one write per link
per minute; the first use is always recorded).

## 7. Caching and performance

- Successful `stats`, `pageviews`, `metrics`, `vitals`, and `overview` responses are cached
  in memory for **30 seconds**. The key is the full path plus query string.
  Website create/update/delete/reset operations flush the cache; other writes do
  not.
- `events`, `sessions`, `realtime`, and `export` are not cached.
- Target: 30-day range with ~10k events, P95 under 400 ms.
