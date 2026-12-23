# Migrating historical data from Umami or Plausible

Trickle includes an offline importer for event-level exports. It never talks to
a remote API itself, does not need a running Trickle server, and can be run
safely against a copy of the database first.

> Recommended: back up the database with `trickle -backup backup.db` (or stop
> the server) before the first import. Imports use the same SQLite writer as the
> running server; stop the server for very large historical imports.

## Supported inputs

### Umami JSON export

The importer accepts a JSON object with any of these arrays (snake_case and
camelCase keys are both recognised):

```json
{
  "websites": [
    {"id": "u1", "name": "Example", "domain": "example.com", "timezone": "Asia/Shanghai"}
  ],
  "sessions": [
    {
      "session_id": "s1", "website_id": "u1", "browser": "Chrome",
      "os": "Windows", "device": "desktop", "screen": "1920x1080",
      "language": "zh-CN", "country": "CN", "region": "Beijing",
      "city": "Beijing", "created_at": 1700000000
    }
  ],
  "events": [
    {
      "event_id": 101, "website_id": "u1", "session_id": "s1", "visit_id": "v1",
      "created_at": 1700000000, "url_path": "/pricing", "url_query": "plan=pro",
      "page_title": "Pricing", "hostname": "example.com",
      "referrer_domain": "google.com", "referrer_path": "/search",
      "utm_source": "news", "utm_medium": "email", "utm_campaign": "launch",
      "event_name": "", "event_type": 1, "props": {"plan": "pro"}
    }
  ],
  "event_data": [
    {"event_id": 101, "data_key": "source", "data_value": "hero"}
  ],
  "session_data": [
    {"session_id": "s1", "data_key": "tier", "data_value": "pro"}
  ]
}
```

JSON Lines (`.jsonl` / `.ndjson`) files with one event object per line and
multi-line JSON arrays of event objects are also accepted. For a self-hosted
Umami PostgreSQL database you can export the tables to JSON with `psql` and
combine them with `jq`:

```bash
DB="postgres://umami:password@localhost:5432/umami"
psql "$DB" -Atc "SELECT json_agg(row_to_json(t)) FROM (SELECT id, name, domain, timezone FROM website) t" > websites.json
psql "$DB" -Atc "SELECT json_agg(row_to_json(t)) FROM (SELECT session_id, website_id, browser, os, device, screen, language, country, region, city, distinct_id, created_at FROM session) t" > sessions.json
psql "$DB" -Atc "SELECT json_agg(row_to_json(t)) FROM (SELECT event_id, website_id, session_id, visit_id, created_at, url_path, url_query, page_title, hostname, referrer_path, referrer_domain, utm_source, utm_medium, utm_campaign, utm_content, utm_term, event_name, event_type, tag FROM website_event) t" > events.json
psql "$DB" -Atc "SELECT json_agg(row_to_json(t)) FROM (SELECT event_id, data_key, data_value FROM event_data) t" > event_data.json
psql "$DB" -Atc "SELECT json_agg(row_to_json(t)) FROM (SELECT session_id, data_key, data_value FROM session_data) t" > session_data.json
jq -n --slurpfile websites websites.json --slurpfile sessions sessions.json \
  --slurpfile events events.json --slurpfile event_data event_data.json \
  --slurpfile session_data session_data.json \
  '{websites: $websites[0], sessions: $sessions[0], events: $events[0], event_data: $event_data[0], session_data: $session_data[0]}' \
  > umami-export.json
```

Table/column names vary slightly between Umami releases; if yours differ,
export columns into the alias names shown above. Empty JSON arrays are fine.

### Plausible CSV or JSON Lines export

Use an event-level raw export (`timestamp`, `site_id` or domain, `event_name`,
`path`, `referrer`, UTM fields, `session_id`/`visitor_id`, browser/OS/device,
country, `event_props`). Both CSV and one-object-per-line JSONL are accepted.
Plausible Stats API responses are aggregated and cannot be reconstructed into
events; only raw event exports can be imported.

```bash
./trickle -db data.db -import plausible-export.csv -import-format plausible -import-dry-run
```

## How records are mapped

- **Websites:** source website IDs, domains and names are matched against
  existing Trickle websites by ID, hostname (normalised like tracker domains)
  or name. A missing website is created from the export metadata; if only a
  hostname is present, the hostname becomes the name and domain. Use
  `-import-website <website-id>` (exact Trickle website ID) to force every
  record into one existing website. Dry-run lists websites it would create.
- **Sessions:** source `session_id` is mapped to a deterministic Trickle session
  ID. When a session row is absent, client/country attributes are taken from the
  event row and the session timestamp is the event timestamp. If no session ID
  exists, a stable row-derived ID is used and a `missing_session_id` warning is
  emitted.
- **Events:** pageviews, custom events, tags, UTM fields, referrers, hostname,
  properties (`props` plus `event_data`), and Core Web Vitals fields
  (`lcp`, `inp`, `cls`, `fcp`, `ttfb`) are mapped. Umami `event_type` values
  1–5 map to Trickle event types; a missing/blank event name is a pageview,
  a non-empty name is a custom event, and `event_name` values equal to
  `pageview`/`page_view` are treated as pageviews. If `visit_id` is missing it
  falls back to the session ID, so all events in that session form one visit.
- **Timestamps:** Unix seconds, milliseconds (values >= 1e11), microseconds
  (>= 1e14), nanoseconds (>= 1e17), and ISO-8601/RFC3339 strings are accepted and
  stored as UTC Unix seconds. If a string has no timezone offset it is parsed as
  UTC. Analytics buckets and dashboard dates then follow the mapped Trickle
  website's timezone (the export's timezone is used only when creating a new
  website; existing websites keep their configured timezone).
- **Dedup:** each imported event gets a stable `source_key` (Umami `event_id`,
  Plausible/other `event_id`, or a source-row key when no ID exists). A unique
  index on `(website_id, source_key)` makes re-importing the same export
  idempotent. Umami `event_data` rows are merged into the matching event's
  `props`; `session_data` rows are merged into session `props`.
- **Unmappable fields:** raw IP addresses, raw user-agent strings, user/visitor
  identifiers beyond `distinct_id`, `revenue`/`currency` and other fields not
  listed above are not imported. Unknown fields produce `unmapped_field`
  warnings; missing/invalid timestamps and event types produce
  `missing_timestamp`/`invalid_timestamp`/`invalid_event_type` warnings and
  those records are skipped. Raw visits with no session/visit identity become
  per-row sessions as noted above.

## Commands

```bash
# 1. Preview on a copy or the live database (nothing is written).
./trickle -db data.db -import umami-export.json -import-dry-run
./trickle -db data.db -import umami-export.json -import-dry-run -json

# 2. Import. Sites missing in Trickle are created unless -import-website is used.
./trickle -db data.db -import umami-export.json
./trickle -db data.db -import plausible-export.csv -import-format plausible
./trickle -db data.db -import umami-export.json -import-website <website-id>

# 3. If an import was interrupted, rerun the same command: a checkpoint stored
#    in the database resumes after the last committed batch.
#    Use -import-restart to ignore the checkpoint and walk the file from the
#    start; dedup still prevents duplicate events.
./trickle -db data.db -import umami-export.json -import-restart
```

The dry-run reports: detected format, matched and would-be-created websites,
unique sessions, processed events, how many events are new vs. duplicates,
skipped records, the checkpoint position that would be resumed from, and
aggregated warnings with counts. JSON mode emits the same fields under
`-json`.

## Time and retention caveats

- Imported events keep their original `created_at`. They do not get shifted to
  the import time, so date-range charts and exports reflect the original
  history.
- Because retention uses `created_at`, if `TRICKLE_RETENTION_DAYS` is enabled,
  historical events older than the retention window can be deleted by the next
  cleanup run immediately after import. Temporarily increase the retention
  window (or set it to `0`) before importing old history, then restore your
  policy.
- Dedup and checkpoints are based on the source file path/size/modification time
  and event source keys. Copying the same file to a different path starts a new
  checkpoint; event IDs still prevent duplicates. If you replace a file with a
  changed one, rerun with `-import-restart` to process altered records.
- Importing does not rewrite existing events or sites; it only fills in missing
  websites/sessions/events. Review dry-run warnings before writing.

## Verification checklist

1. Run `-import-dry-run` and resolve unexpected `unmapped_website`,
   `missing_timestamp`, `invalid_event_type` or `unmapped_field` warnings.
2. Run the real import and confirm `events_inserted` matches your expectation.
3. Rerun the same file (or with `-import-restart`) and confirm
   `events_inserted` is 0 and duplicates are reported.
4. Open the website dashboard: compare the total pageviews/sessions and date
   range against the source tool, check UTM dimensions, custom event names and
   properties, and visit the imports in the selected website timezone.
5. If retention is enabled, confirm historical events survive the next cleanup
   (adjust `TRICKLE_RETENTION_DAYS` as needed).
