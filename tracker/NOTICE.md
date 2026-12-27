# Vendored Umami tracker

`src/` is based on the tracker from **Umami v3.5.1**, originally copied from:

- https://github.com/umami-software/umami/tree/v3.5.1/src/tracker
  - `index.ts`
  - `errors.ts`
  - `error-utils.ts`
- License: MIT, Copyright (c) 2022 Umami Software, Inc. See `LICENSE.umami`.

## What we change

Build-time constants that upstream substitutes with `@rollup/plugin-replace`:

| constant | value | meaning |
|---|---|---|
| `__COLLECT_API_HOST__` | empty | post to the origin the script is served from |
| `__COLLECT_API_ENDPOINT__` | `/api/send` | same endpoint path as Umami |

The files under `src/` are no longer verbatim upstream copies. Trickle adds `src/data.ts` and `src/fetch.ts`, plus these behavioural changes:

- `data-website-id` is optional. Upstream disables tracking when the website ID is missing (`!website` in `trackingDisabled`) and always sends an `x-umami-website-id` header. Trickle removes that check and only sends the header when an ID is configured, so the server can resolve the website from the page hostname instead. The public type declarations mark `website` as optional, and `getSession().website` returns `null` rather than `undefined` in that mode.
- Pageviews initialize on DOM ready instead of waiting for the window `load` event. SPA route changes are debounced as one pending pageview, referrers use the last committed page, and pending pageviews are flushed on `pagehide`. bfcache restores count as a new pageview and restart performance sampling.
- A second copy of the script exits early instead of installing duplicate listeners. Failed responses keep the existing cache token, and `beforeSend` errors are swallowed rather than rejecting `track()`.
- Collection requests and error reports have a timeout. Declarative click navigation waits for an async `beforeSend` only when the browser's default is not already prevented and the link is a normal same-tab navigation.
- Error reports include the page hostname so domain-mode websites can resolve their site even without `data-website-id`.
- `data-auto-track`, `data-auto-pageview`, and `data-performance` are independent switches. Event data is normalized to the documented limits (including the server's 8 KB property budget) before sending.
- Performance events contain Core Web Vitals only. The unused `duration` field and page-dwell-time claims were removed.

The protocol (`POST /api/send`, `x-umami-cache`, `{cache, disabled}` response) remains compatible, which is what `internal/collect` implements. Unit tests live in `test/` and are not part of upstream.

## Rebuilding

```bash
cd tracker
pnpm install
pnpm run build     # writes dist/script.js (committed, embedded by Go)
pnpm run test      # unit tests for the tracker
```

`dist/script.js` is committed so that `go build` does not require Node. Re-run the build whenever `src/` is updated, and update `Version` in `embed.go` together with the source tag.

## Upgrading

1. Replace `src/*.ts` with the files from the new Umami tag.
2. `pnpm run build`.
3. Run `go test ./internal/...` (contract tests) and the browser smoke test.
4. Update the tag here and in `embed.go`.
