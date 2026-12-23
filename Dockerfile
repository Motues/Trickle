# syntax=docker/dockerfile:1.7

# Build stage: CGO is not needed because the SQLite driver is pure Go, so the
# image can be cross-compiled for every target platform on the build platform.
#
# The dashboard is not built here. CI builds it once and shares web/dist with
# both the container image and the native release archives; locally, run
# `make web-build` (or `pnpm --dir web run build`) before `docker build`.
# Building it inside the image as well would duplicate that work.
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine AS build
WORKDIR /src

# Cache the module download separately from the source.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY migrations/ ./migrations/
COPY tracker/ ./tracker/
COPY web/embed.go ./web/
COPY web/dist ./web/dist

# Fail early instead of shipping an image whose dashboard is missing.
RUN test -f web/dist/index.html || { \
      echo "error: web/dist/index.html is missing." >&2; \
      echo "Build the dashboard first: make web-build" >&2; \
      echo "(or: pnpm --dir web run build)" >&2; \
      exit 1; \
    }

ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/trickle ./cmd/trickle

# Runtime stage. ca-certificates and tzdata are required for outbound TLS and
# for time.LoadLocation() when a website uses a non-UTC IANA timezone.
FROM alpine:3.22

# hadolint ignore=DL3018
RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 10001 trickle \
 && adduser -S -u 10001 -G trickle trickle \
 && mkdir -p /data \
 && chown trickle:trickle /data

ARG VERSION=dev
LABEL org.opencontainers.image.title="Trickle" \
      org.opencontainers.image.description="A lightweight, self-hosted web analytics platform in a single binary" \
      org.opencontainers.image.source="https://github.com/Motues/Trickle" \
      org.opencontainers.image.url="https://github.com/Motues/Trickle" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="${VERSION}"

COPY --from=build /out/trickle /usr/local/bin/trickle
COPY LICENSE NOTICE.md /usr/share/doc/trickle/

USER 10001:10001
VOLUME ["/data"]
EXPOSE 3000
STOPSIGNAL SIGTERM

ENV TRICKLE_DB=/data/data.db \
    TRICKLE_ADDR=:3000 \
    TRICKLE_LOG_LEVEL=info

# Use readiness for container health: it checks SQLite, the schema version and
# the ingest queue, so a database outage is visible as unhealthy. /healthz is
# the minimal liveness probe for orchestrators that must not restart the
# process on dependency hiccups.
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
    CMD ["wget", "-q", "--spider", "http://127.0.0.1:3000/readyz"]

ENTRYPOINT ["/usr/local/bin/trickle"]
