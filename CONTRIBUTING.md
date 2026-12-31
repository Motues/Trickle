# Contributing

Thanks for taking the time to improve Trickle. This project is a small, single-maintainer codebase, so the most useful contributions are focused bug reports, tests, documentation fixes, and small patches.

## Development setup

Requirements:

- Go 1.26.12+
- Node.js 24+ and pnpm 11+ (`corepack enable` uses the pinned version)
- `make` is optional; the development runner is a Node script

```bash
git clone https://github.com/Motues/Trickle.git
cd Trickle

pnpm --dir web install
node scripts/dev.mjs
```

`scripts/dev.mjs` builds a temporary Go binary, starts the API on <http://127.0.0.1:3000>, and starts Vite with HMR on <http://127.0.0.1:5173>. The Vite server proxies `/api`, `/healthz`, and `/script.js` to the API.

To run a production-like build:

```bash
pnpm --dir web run build
go build -trimpath -ldflags "-s -w" -o bin/trickle ./cmd/trickle
./bin/trickle -db /tmp/trickle-dev.db
```

## Before opening a pull request

CI runs on pull requests and pushes to `main` (documentation-only changes skip the heavier jobs), while release tags run the Release workflow. Run the same checks locally before opening a pull request:

```bash
gofmt -w $(git ls-files '*.go')   # or gofmt -w on the files you changed
go vet ./...
go test ./... -race -count=1
go build ./...

pnpm --dir web run format:check
pnpm --dir web run lint
pnpm --dir web run typecheck
pnpm --dir web run test
pnpm --dir web run check:i18n
pnpm --dir web run build
```

`pnpm --dir web run format` rewrites files with Prettier, and `pnpm --dir web run test:watch` runs Vitest in watch mode.

If your change touches the tracker, rebuild it and commit the generated script:

```bash
make tracker
```

The read-only HTTP contract lives in `docs/openapi.yaml` and its Go client in `client/`. Regenerate the committed client and verify the contract after changing it:

```bash
make openapi-client
make openapi-check
```

`make openapi-check` also compares the documented paths with the `readRoutes` registered in `internal/httpapi/server.go`.

If it touches the Dockerfile or Compose file, build the image and check the health endpoint. The image embeds `web/dist` instead of building the dashboard itself, so build the dashboard first (`make docker` does both):

```bash
pnpm --dir web run build
docker build -t trickle:test .
docker run --rm -d --name trickle-test -p 3000:3000 \
  -e TRICKLE_ADMIN_PASSWORD=test-only trickle:test
curl -fsS http://127.0.0.1:3000/healthz
docker rm -f trickle-test
```

To check the release packaging (the same script the release workflow runs):

```bash
make dist   # Linux and Windows archives in ./dist
```

Browser tests are opt-in because they need Chrome or Edge:

```bash
make e2e
```

The README images are generated from a seeded demo instance with the same browser setup. Regenerating them overwrites `docs/screenshots/`:

```bash
make screenshots
```

## Code guidelines

- Keep the runtime dependency-free where possible. The backend uses the Go standard library plus chi, goose, and the pure-Go SQLite driver.
- Put SQL in `internal/store` or `internal/analytics`; do not open database connections elsewhere.
- Keep the public HTTP contract in sync with `docs/en/api.md` and `docs/zh-CN/api.md`. If a field or status code changes, update both.
- Add tests for behavior changes. Store and analytics tests use temporary SQLite files; HTTP tests use `httptest`.
- Keep the dashboard accessible: labels for form controls, keyboard-operable menus, and visible focus states.
- Do not commit databases, binaries, `web/dist`, `dist`, or `node_modules`.

## Documentation

User-facing documentation is maintained in English and Chinese:

- `README.md` and `README.zh-CN.md`
- `docs/en/` and `docs/zh-CN/`

When changing configuration, deployment, tracking, or the HTTP API, update both language versions. New user-facing material belongs in the `docs/en` and `docs/zh-CN` trees.

Keep each prose paragraph and list item on a single line in the Markdown source. Do not hard-wrap sentences at a fixed column; leave wrapping to the editor or renderer. Fenced code blocks and tables are exempt.

## Reporting bugs

Include:

- the Trickle version (`trickle -version` or the image tag);
- how it is deployed (Docker Compose, binary, reverse proxy);
- the relevant log lines and the failing request/response;
- whether the problem reproduces with the default configuration.

For security issues, follow [SECURITY.md](SECURITY.md) instead of opening a public issue.

## License

By contributing, you agree that your contribution is licensed under the [MIT License](LICENSE).
