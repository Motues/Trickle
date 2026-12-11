# Vendored Umami tracker

`src/` contains the tracker from **Umami v3.5.1**, copied verbatim from:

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

One behavioural patch, in `src/index.ts`:

- `data-website-id` is optional. Upstream disables tracking when the website
  ID is missing (`!website` in `trackingDisabled`) and always sends an
  `x-umami-website-id` header. Trickle removes that check and only sends the
  header when an ID is configured, so the server can resolve the website from
  the page hostname instead. The public type declarations mark `website` as
  optional, and `getSession().website` returns `null` rather than `undefined`
  in that mode.

Everything else stays Umami's. The protocol (`POST /api/send`,
`x-umami-cache`, `{cache, disabled}` response) remains compatible, which is
what `internal/collect` implements.

## Rebuilding

```bash
cd tracker
pnpm install
pnpm run build     # writes dist/script.js (committed, embedded by Go)
```

`dist/script.js` is committed so that `go build` does not require Node.
Re-run the build whenever `src/` is updated, and update `Version` in
`embed.go` together with the source tag.

## Upgrading

1. Replace `src/*.ts` with the files from the new Umami tag.
2. `pnpm run build`.
3. Run `go test ./internal/...` (contract tests) and the browser smoke test.
4. Update the tag here and in `embed.go`.
