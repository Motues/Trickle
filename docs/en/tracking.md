# Tracking

[简体中文](../zh-CN/tracking.md) · **English**

Trickle serves the vendored Umami v3.5.1 tracker at `/script.js`. Add one script tag to the pages you want to measure:

```html
<script defer src="https://analytics.example.com/script.js"></script>
```

Replace `analytics.example.com` with the public origin of your Trickle instance. The tracker sends events to `/api/send` on the same origin unless `data-host-url` is set.

## Website IDs and domains

There are two ways to tell Trickle which website an event belongs to.

### Option A: domain resolution (no ID in the snippet)

1. Create a website in the dashboard.
2. Set its **domain** to the site's hostname, for example `example.com`.
3. Use the plain script tag above.

When `payload.website` is empty, the server takes the hostname from `payload.url` (falling back to `payload.hostname`) and matches the website's `domain` field.

Domain matching rules:

- Matching ignores the protocol, port, path, query string, a trailing dot, and a leading `www.`. `example.com` also matches `https://www.example.com/path`.
- A website can list several domains separated by commas, semicolons, or whitespace: `example.com, shop.example.net`.
- `*.example.com` and `.example.com` are wildcards: they match the root domain and any subdomain. An exact domain does **not** match subdomains.
- If more than one website matches, the website created earliest wins. Use `data-website-id` when one hostname serves multiple websites.
- The domain index is cached for 60 seconds and invalidated when a website is created, updated, or deleted.
- No match returns `400 website not found`; the tracker silently drops the event.

### Option B: explicit website ID

Copy the website UUID from the dashboard and add it to the snippet:

```html
<script defer src="https://analytics.example.com/script.js"
        data-website-id="6d1c2b3a-0000-0000-0000-000000000000"></script>
```

The ID always takes precedence over domain matching. This is the most reliable choice when several websites share a hostname or when the page URL is rewritten by a proxy.

## Single-page applications

The tracker hooks `history.pushState`, `history.replaceState`, and `popstate`, so normal SPA route changes are counted without extra code. It waits 300 ms after a route change, then sends a pageview using the new URL and the last recorded URL as the internal referrer path. Rapid changes within that window are coalesced; returning to the last recorded page does not count twice. A pending pageview is flushed immediately when the page is hidden or unloaded, and a page restored from the bfcache is counted again.

Hash-only changes are ignored by the `popstate` handler. If your router uses hash routes and you want them counted as separate pages, call `window.umami.track()` manually or use the custom event API.

## Source attribution

The first external referrer of a visit (a new visit starts after 30 minutes of inactivity) becomes that visit's source. Later same-site navigations and SPA route changes no longer send an external referrer, but the overview referrer breakdown, channel classification, filters, event list, and export still use the entry source. Direct visits, bookmarks, typed URLs, and source sites that send `Referrer-Policy: no-referrer` still appear as `(direct)`.

Ad click IDs are parsed from the original landing URL and attributed to the whole visit in the same way: `gclid` (Google Ads), `fbclid` (Meta Ads), `msclkid` (Microsoft Advertising), `ttclid` (TikTok Ads), `li_fat_id` (LinkedIn Ads) and `twclid` (X Ads). They are available as filters, CSV columns and a grouped set of tabs on the UTM report. The raw event keeps the IDs seen on that URL while the visit entry value is used by reports and filters, so later same-site pages keep the entry attribution. Click IDs do not change channel classification; channel rules continue to use the referrer and UTM values.

The AI traffic report (the **AI traffic** page and `GET /api/websites/{id}/ai`) builds on the entry referrer and UTM values to recognize 13 AI providers: a matching AI entry referrer wins, `utm_source` applies only when there is no external referrer, a conflict keeps the referrer's provider, and `googsrc=ai-*` / `oppref` are supplemental markers. The main channel report only adds `LLM` (AI assistants); AI search stays in `Organic Search` and paid AI in `Paid Search`.

## Custom events

### Declarative click tracking

Add `data-umami-event` to an element. Any `data-umami-event-*` attribute becomes a property of the event:

```html
<button
  data-umami-event="signup"
  data-umami-event-plan="pro"
  data-umami-event-source="pricing">
  Start free trial
</button>
```

The event name is `signup`; its properties are `plan=pro` and `source=pricing`. The tracker delays same-origin navigation briefly so the event can be sent.

### JavaScript API

```js
// A custom event with optional properties.
window.umami.track('checkout_started', { plan: 'pro', currency: 'USD' })

// Associate subsequent events with an application-specific ID.
window.umami.identify('user-1234')

// A pageview for a virtual route.
window.umami.track()
```

`identify` does not create a dashboard user; it only adds a distinct ID to the session payload.

### Event data limits

The `data` passed to `umami.track(name, data)` or `umami.identify`, and the properties collected from `data-umami-event-*`, are normalized before sending:

- numbers are rounded to at most 4 decimal places;
- strings are truncated to 500 characters;
- arrays are serialized to a JSON string and truncated to 500 characters;
- objects keep at most 50 properties and 32 levels of nesting; circular references become `[Circular]`;
- the serialized `data` is limited to 8 KB, with properties dropped from the end when it is too large.

## Core Web Vitals

Set `data-performance="true"` on the script tag to collect Core Web Vitals:

```html
<script defer src="https://analytics.example.com/script.js"
        data-performance="true"></script>
```

When the page is hidden, left, or has been open for about 10 seconds, the tracker sends a separate `performance` event with the readings it observed: `lcp`, `inp`, `cls`, `fcp`, and `ttfb`. LCP, INP, FCP, and TTFB are in milliseconds; CLS is unitless. Metrics the browser does not report are omitted instead of being sent as zero, and no event is sent when nothing was observed. Performance events do not include time on page.

The dashboard **Vitals** page aggregates these samples into p75 values by page, device, and browser, coloured by Core Web Vitals rating. Only pages with at least five performance samples appear in the page breakdown by default, and metrics with fewer than five samples are flagged so a single visit is not overinterpreted.

## Tracker options

All options are attributes on the script tag, or fields on `window.umamiConfig` if you initialize the tracker manually.

| Attribute | Default | Description |
|---|---|---|
| `data-website-id` | empty | Website UUID; takes precedence over domain matching. |
| `data-distinct-id` | empty | Visitor distinct ID. When set, the tracker sends an identify request on startup and includes `id` on later payloads; the server keeps at most 50 bytes. Use an internal ID or hash, not an email address or phone number. |
| `data-salt` | empty | Fixed client salt; only takes effect when the server sets `TRICKLE_ENABLE_CLIENT_SALT=true`, and takes precedence over `data-salt-rotation`. |
| `data-salt-rotation` | empty | Derive the client salt from UTC time: `hourly`, `daily`, `weekly`, or `monthly`; ignored when `data-salt` is set. Only effective when the server enables client salt. |
| `data-host-url` | script origin | Origin that receives `/api/send`; set this when the script is served from a CDN. |
| `data-domains` | empty | Comma-separated **exact** hostnames where tracking is allowed. |
| `data-auto-pageview` | `true` | Set to `false` to disable automatic pageviews. |
| `data-auto-track` | `true` | Set to `false` to disable declarative click tracking. |
| `data-do-not-track` | `false` | Set to `true` to skip tracking when the browser sends DNT. |
| `data-exclude-search` | `false` | Set to `true` to drop query strings from tracked URLs. |
| `data-exclude-hash` | `false` | Set to `true` to drop fragments from tracked URLs. |
| `data-performance` | `false` | Set to `true` to collect Core Web Vitals. |
| `data-errors` | `false` | Set to `true` to report browser errors; also set `TRICKLE_ERRORS_ENABLED=true` on the server. |
| `data-release` | empty | Release or build identifier for browser error reports, included in error grouping and usable as an error list filter; the server keeps at most 100 bytes. Only used for browser error reports. |
| `data-environment` | `production` | Default environment label for browser error reports, included in error grouping; the server keeps at most 50 bytes. Only used for browser error reports. |
| `data-tag` | empty | A label attached to events. |
| `data-before-send` | empty | Name of a global function that can modify or drop a payload. |
| `data-fetch-credentials` | `omit` | Fetch credentials mode for collection requests. |

Example with a CDN-hosted script and a domain allowlist:

```html
<script defer
  src="https://cdn.example.com/script.js"
  data-host-url="https://analytics.example.com"
  data-domains="example.com,www.example.com"
  data-performance="true"></script>
```

`data-domains` is enforced by the browser and uses exact hostname comparison. The server-side domain matcher is broader (it supports wildcards); the two settings are independent.

`data-auto-track` (declarative clicks), `data-auto-pageview` (automatic pageviews), and `data-performance` (performance collection) are independent.

### `beforeSend`

```html
<script>
  window.trickleBeforeSend = function (type, payload) {
    if (payload.url && payload.url.includes('/private')) return null
    return payload
  }
</script>
<script defer src="https://analytics.example.com/script.js"
        data-before-send="trickleBeforeSend"></script>
```

Returning `null` drops the event. The function may return a promise.

### `window.umamiConfig`

Instead of script attributes you can pass options through `window.umamiConfig` before the tracker loads. Fields use camelCase; when the same option is set both as an attribute and in `window.umamiConfig`, the **attribute wins**:

```html
<script>
  window.umamiConfig = {
    websiteId: '6d1c2b3a-0000-0000-0000-000000000000',
    hostUrl: 'https://analytics.example.com',
    saltRotation: 'daily',
    release: 'web-2026.12',
    environment: 'production',
    errors: true,
    beforeSend: (type, payload) => {
      if (payload.url && payload.url.includes('/private')) return null
      return payload
    },
  }
</script>
<script defer src="https://analytics.example.com/script.js"></script>
```

- Supported fields: `websiteId`, `hostUrl`, `domains` (string or array), `autoPageview`, `autoTrack`, `doNotTrack`, `excludeSearch`, `excludeHash`, `performance`, `errors`, `tag`, `distinctId`, `salt`, `saltRotation`, `release`, `environment`, `beforeSend`, and `fetchCredentials`.
- The tracker reads `window.umamiConfig` when the script executes, so assign it before loading the tracker.
- Without `data-before-send`, `umamiConfig.beforeSend` can be a function (as above) or the name of a global function.

## Client session salt

By default Trickle derives the session ID by HMAC-hashing `website + IP + User-Agent + server salt` with the server secret; the server salt rotates according to `TRICKLE_SALT_ROTATION` (monthly by default). A site owner can also have the tracker send a client salt to split sessions by a business dimension or on a shorter schedule.

The feature is off by default: the server reads the tracker's `payload.salt` only when `TRICKLE_ENABLE_CLIENT_SALT=true`. When it is off, the client salt is ignored completely and the session ID is byte-for-byte identical to earlier releases.

- **Fixed salt**: set `data-salt="..."` on the script tag to use the same client salt for every payload from that site. Changing the salt gives the visitor a new session.
- **Automatic rotation**: set `data-salt-rotation` to `hourly`, `daily`, `weekly`, or `monthly`. The tracker derives the salt from the current UTC time and recomputes it for every payload, so a long-lived page rotates on schedule too. `data-salt` takes precedence over `data-salt-rotation`.
  - `hourly`: `YYYY-MM-DDTHH` (UTC hour);
  - `daily`: `YYYY-MM-DD` (UTC day);
  - `weekly`: the date of the UTC week's start, with weeks starting on Sunday;
  - `monthly`: `YYYY-MM` (UTC month).
- **Validation and truncation**: the server trims leading and trailing whitespace, allows only ASCII letters, digits, and `.`, `_`, `:`, `-`, and truncates a longer value to 64 bytes. An empty salt or one containing other characters is ignored without dropping the event; the session falls back to the legacy server-salt-only derivation.
- **Combined with server rotation**: both the client salt and the server salt feed the session HMAC, so a change to either yields a new session. Cache tokens are bound to the derived session, so an old token stops matching when the salt changes. Sessions never cross websites.

Examples:

```html
<script defer src="https://analytics.example.com/script.js"
        data-salt-rotation="daily"></script>
```

```html
<script defer src="https://analytics.example.com/script.js"
        data-salt="campaign-2026-12"></script>
```

## Privacy boundaries and query strings

The tracker derives the page URL from `location.href`. By default (`TRICKLE_QUERY_PARAMS=all`) the server stores the complete query string in the event's `url_query` and shows it in the event log/details, API and CSV exports. Query strings can contain password-reset tokens, OAuth `code` values, login or invitation tokens and email tracking parameters, which should not be kept verbatim. The privacy boundaries are:

- **Server-side policy (recommended)**: set `TRICKLE_QUERY_PARAMS=redact` to replace values of common sensitive parameters with `redacted`, or `strip` to drop the query string entirely. `TRICKLE_QUERY_PARAM_ALLOWLIST` keeps only parameters needed for analytics, for example `utm_source,utm_medium,utm_campaign,page`. The policy runs before storage, so the database, dashboard, API and exports never contain the masked or dropped values. See [Configuration](configuration.md) for the combination semantics.
- **UTM still works**: the `utm_source`, `utm_medium`, `utm_campaign`, `utm_content` and `utm_term` attribution columns are always derived from the original URL. `redact` keeps these parameters verbatim; `strip` or an allowlist only removes them from `url_query` and does not affect UTM reporting. Note that `utm_*` values are still stored in their attribution columns even under `strip`, so do not put sensitive data in them.
- **Ad click IDs are derived from the original URL too**: `gclid`, `fbclid`, `msclkid`, `ttclid`, `li_fat_id` and `twclid` are read before storage and stored as event-level raw values plus visit-entry attribution (in `visit_source` and the event entry columns). They keep working under `all`, `redact`, `strip` and allowlists, and only the recognized click ID values are kept, never the rest of the query string. Ad click IDs are advertising identifiers: if your privacy policy does not allow storing them, tell users or strip them before they reach Trickle (for example with client-side `beforeSend`), because the server-side query policy does not remove the derived attribution columns.
- **AI attribution markers are derived from the original URL too**: `googsrc` (the `ai-` prefix) and `oppref` are read from the original URL before storage and used to derive `ai_provider`, `ai_channel` and `ai_detection`. The derived markers are stored in the entry attribution record, but the raw `googsrc` / `oppref` values are never stored. AI attribution keeps working whether `TRICKLE_QUERY_PARAMS` is `all`, `redact` or `strip`, and whether or not the allowlist includes these parameters; do not put sensitive data in values that could be parsed as `utm_*`, `googsrc` or `oppref`.
- **Distinct ID and visitor profiles**: the value supplied by `data-distinct-id` or `umami.identify(id)` is generated by the site; the server keeps at most the first 50 bytes. A visitor profile links sessions only within one website and merges their timeline; it does not link across sites, use IP/UA, or add cookies. Empty IDs create no profile and never merge or rewrite `session` rows or UV counts. Prefer an internal ID or hash; do not send email addresses, phone numbers or other direct identifiers. Visitor profiles and visitor endpoints require an administrator session or a website-scoped read-only API token.
- **Client-side opt-out (supplementary)**: the tracker's `data-exclude-search="true"` drops the query string before sending, and `beforeSend` can rewrite or drop `payload.url`. Client-side handling only constrains browsers running that script; it cannot stop direct requests to the public collection endpoint, so it does not replace the server policy.
- **Client session salt (optional)**: off by default; only when `TRICKLE_ENABLE_CLIENT_SALT=true` does the server mix the validated client salt into the session HMAC. The raw salt is not stored in the database, not logged, and never returned in API responses; it is only an HMAC input for deriving the session ID. The client salt is not authentication and cannot prevent forged requests: anyone can still send any `salt` directly to the public collection endpoint. `data-salt-rotation` generates the salt from the UTC hour/day/week/month and splits sessions accordingly. Do not put sensitive data in the salt.
- **Other fields are outside the query-string policy**: `url_path` (including any hash/fragment), the page title and custom event properties (`data-umami-event-*` or the `track()` data) are stored as sent; the referrer keeps only its hostname and path, not its query string. Do not put sensitive data in titles, paths, hashes, custom properties or referrers. Use `data-exclude-hash="true"` to drop fragments.
- **Historical data is not backfilled or cleaned**: changing the policy only affects events collected afterwards. Existing `url_query` values, backups and exports stay as they are. If sensitive parameters were collected, stop writers, clean `url_query` in the database manually, and rotate the exposed tokens or passwords. Soft-deleted websites also keep their event rows. The AI and ad click ID migrations backfill derived values once, using only retained database columns and `url_query`; values that were already stripped, redacted or never stored are not reconstructed.
- **Deleting a single session (privacy request)**: administrators can permanently delete one session from its detail drawer or with `DELETE /api/websites/{id}/sessions/{sessionId}`. The transaction removes that session's events, browser errors, session row and visit attribution rows that no longer back any event, and drops error-issue statuses whose last occurrence was deleted. Other sessions with the same distinct ID and other websites are untouched. Unique visitors, visits, pageviews, bounce rate and average duration are recomputed from the remaining events, so deleting a session lowers the affected counts immediately (including on public share pages); there is no historical UV snapshot to keep. The ingest queue is flushed first so already accepted events cannot land after the delete, but later browsing by the same visitor creates a new session. Deletion is a hard database delete inside a transaction, not an immediate forensic wipe: SQLite free pages, the WAL and backups may retain old bytes until reused or rewritten, and no automatic `VACUUM` runs. Use disk encryption or a deliberate snapshot/rewrite procedure when erasure from backups is required.

To verify, set `TRICKLE_QUERY_PARAMS=redact` and open `https://example.com/p?token=secret&utm_source=hn`: the event details or API should show `token=redacted&utm_source=hn`. With `strip`, `url_query` is empty while the UTM source is still recorded as `hn`. Opening `?utm_source=chatgpt.com&googsrc=ai-uk` should still be recognized in the AI traffic report, with the derived detection method, even when `url_query` is stripped or filtered by the allowlist. Opening `https://example.com/p?gclid=test-click` with `strip` should show the click ID on the UTM report's Google Ads tab and in filters while `url_query` remains empty.

## Content Security Policy

If the site uses CSP, allow the tracker script and its collection endpoint:

```text
script-src 'self' https://analytics.example.com;
connect-src 'self' https://analytics.example.com;
```

The tracker does not use cookies for collection (`credentials: "omit"` by default), so no `cookie` directive changes are needed for tracking. The dashboard itself uses an HttpOnly session cookie and is normally served from the same origin.

## Verification

1. Open the site with the tracker installed.
2. In the browser developer tools, confirm `GET /script.js` returns JavaScript and `POST /api/send` returns `200`.
3. Open the Trickle dashboard and check **Realtime**. Events usually appear within a second; cached analytics queries may take up to 30 seconds to refresh.
4. Check the response body of `/api/send`; it should contain `cache` and usually `sessionId` / `visitId`.

```bash
curl -fsS https://analytics.example.com/healthz
curl -fsS -o /dev/null -w '%{http_code}\n' https://analytics.example.com/script.js
```

## Troubleshooting

| Symptom | Likely cause |
|---|---|
| `400 website not found` | No `data-website-id`, and the page hostname does not match any website domain. |
| No requests in the browser | Ad blocker, CSP blocking the script, or `data-domains` not matching. |
| Events arrive but the dashboard is empty | Wrong website selected, time range excludes the events, or the query cache has not expired. |
| No events when DNT is enabled | Expected when `data-do-not-track="true"`; remove it to ignore DNT. |
| SPA route changes are missing | Router uses hash-only changes, or `data-auto-pageview="false"`. |
| Every visitor has the proxy IP | `TRICKLE_TRUSTED_PROXIES` does not include the proxy, or the proxy does not set `X-Forwarded-For`. |
| Events from localhost are missing | `TRICKLE_IGNORE_LOCALHOST=true` is set. |

The tracker is intentionally silent on collection failures so it never breaks the host page. Use the browser network panel and server logs when debugging.
