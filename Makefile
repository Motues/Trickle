BINARY  := trickle
DB      ?= data.db
GO      ?= go
IMAGE   ?= motues/trickle
PNPM    ?= pnpm
VERSION ?= dev

.PHONY: all build release dist test race vet fmt tidy run dev smoke tracker tracker-test e2e screenshots bench bench-large web-install web-build dashboard typecheck docker geoip world-map openapi-client openapi-check clean

all: vet test build

## build: compile the single binary into ./bin (embeds web/dist if it exists)
build:
	$(GO) build -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o bin/$(BINARY) ./cmd/trickle

## release: build the dashboard assets, then the single binary
release: web-build build

## dashboard: install the dashboard dependencies and build web/dist
dashboard: web-install web-build

## dist: package Linux and Windows release archives into ./dist (builds web/dist first)
dist: dashboard
	VERSION=$(VERSION) GO=$(GO) GOOS=linux GOARCH=amd64 OUTDIR=dist bash scripts/package-release.sh
	VERSION=$(VERSION) GO=$(GO) GOOS=linux GOARCH=arm64 OUTDIR=dist bash scripts/package-release.sh
	VERSION=$(VERSION) GO=$(GO) GOOS=windows GOARCH=amd64 OUTDIR=dist bash scripts/package-release.sh
	VERSION=$(VERSION) GO=$(GO) GOOS=windows GOARCH=arm64 OUTDIR=dist bash scripts/package-release.sh

## test: unit + integration tests against temporary SQLite files
test:
	$(GO) test ./... -count=1

## race: same tests under the race detector (needs cgo, i.e. a C toolchain)
race:
	$(GO) test ./... -race -count=1

vet:
	$(GO) vet ./...

fmt:
	$(GO) fmt ./...

tidy:
	$(GO) mod tidy

## run: start the server (creates and migrates $(DB) on first run)
run:
	$(GO) run ./cmd/trickle -db $(DB)

## dev: build the API and run it together with the Vite dev server
dev:
	node scripts/dev.mjs

## smoke: build and create a smoke website in $(DB)
smoke: build
	./bin/$(BINARY) -db $(DB) -create-website "Smoke Site"

## tracker: rebuild the vendored Umami tracker into tracker/dist/script.js
tracker:
	$(PNPM) --dir tracker install --frozen-lockfile
	$(PNPM) --dir tracker run build

## tracker-test: run the tracker unit tests
tracker-test:
	$(PNPM) --dir tracker install --frozen-lockfile
	$(PNPM) --dir tracker run test

## e2e: real browser + real tracker + dashboard (needs Chrome or Edge, and web/dist)
e2e:
	$(GO) test -tags e2e ./e2e -count=1 -v

## screenshots: regenerate the README images in docs/screenshots (needs Chrome or Edge, and web/dist)
screenshots:
	TRICKLE_DOCS_SCREENSHOTS=1 $(GO) test -tags e2e ./e2e -run TestDocsScreenshots -count=1 -v

## bench: analytics query benchmarks over a 10k-event / 30-day fixture
bench:
	$(GO) test ./internal/analytics -run '^$$' -bench . -benchtime 10x

## bench-large: 1M-event / 365-day keyset pagination benchmarks (slow fixture setup)
bench-large:
	TRICKLE_BENCH_LARGE=1 $(GO) test ./internal/analytics -run '^$$' -bench BenchmarkLargeEvents365d -benchtime 1x

web-install:
	$(PNPM) --dir web install --frozen-lockfile

web-build:
	$(PNPM) --dir web run build

typecheck:
	$(PNPM) --dir web run typecheck

## docker: build the container image as $(IMAGE):dev (builds web/dist first)
docker: dashboard
	docker build --build-arg VERSION=$(VERSION) -t $(IMAGE):dev .

## geoip: refresh the country database embedded in the binary (needs network)
geoip:
	node scripts/fetch-geoip.mjs

## world-map: regenerate web/src/assets/world-map.ts from Natural Earth data
world-map:
	node scripts/build-world-map.mjs

## openapi-client: regenerate client/types.gen.go and client/client.gen.go from docs/openapi.yaml
openapi-client:
	cd scripts/openapigen && $(GO) run . -spec ../../docs/openapi.yaml -out ../../client

## openapi-check: verify the committed OpenAPI client is up to date and run the contract tests
openapi-check:
	cd scripts/openapigen && $(GO) run . -spec ../../docs/openapi.yaml -out ../../client -check
	$(GO) test ./client/... -count=1
	$(GO) test ./internal/httpapi -run TestOpenAPIReadRouteCoverage -count=1

clean:
	$(GO) clean
	rm -rf bin dist web/dist
	node -e "require('node:fs').mkdirSync('web/dist',{recursive:true}); require('node:fs').writeFileSync('web/dist/.gitkeep','')"
