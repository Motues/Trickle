#!/usr/bin/env bash
#
# Package one release archive: a single static Go binary with the dashboard,
# tracker and migrations embedded, plus LICENSE, NOTICE.md and README.md.
#
# The binary embeds web/dist, so build the dashboard first:
#
#   make web-build
#
# Required environment:
#   VERSION  version stamped into the binary, for example v0.1.0
#   GOOS     linux or windows
#   GOARCH   amd64 or arm64
#
# Optional environment:
#   OUTDIR   directory for the archive (default: dist)
#   GO       Go tool to run (default: go)
#
# Example:
#   VERSION=v0.1.0 GOOS=windows GOARCH=amd64 OUTDIR=dist \
#     bash scripts/package-release.sh
set -euo pipefail

: "${VERSION:?VERSION is required, for example VERSION=v0.1.0}"
: "${GOOS:?GOOS is required, for example GOOS=linux}"
: "${GOARCH:?GOARCH is required, for example GOARCH=amd64}"

go_bin="${GO:-go}"
outdir="${OUTDIR:-dist}"

# Archive names use trickle_<version>_<os>_<arch> without the leading "v"; the
# binary itself keeps the full version string.
label="${VERSION#v}"
name="trickle_${label}_${GOOS}_${GOARCH}"

suffix=""
if [ "$GOOS" = "windows" ]; then
  suffix=".exe"
fi

mkdir -p "$outdir"
outdir="$(cd "$outdir" && pwd)"

stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT

root="$stage/$name"
mkdir -p "$root"

echo "==> building $name$suffix (VERSION=$VERSION, $GOOS/$GOARCH)"
CGO_ENABLED=0 GOOS="$GOOS" GOARCH="$GOARCH" "$go_bin" build \
  -trimpath \
  -buildvcs=false \
  -ldflags "-s -w -X main.version=$VERSION" \
  -o "$root/trickle$suffix" \
  ./cmd/trickle

cp LICENSE NOTICE.md README.md "$root/"

# Normalise permissions so the archive does not depend on the checkout's umask.
chmod 0755 "$root/trickle$suffix"
chmod 0644 "$root/LICENSE" "$root/NOTICE.md" "$root/README.md"

# Reproducible archives: pin every timestamp to the commit time, or to
# SOURCE_DATE_EPOCH when the workflow sets one.
epoch="${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || date +%s)}"
find "$root" -exec touch -d "@$epoch" {} +

if [ "$GOOS" = "windows" ]; then
  if ! command -v zip >/dev/null 2>&1; then
    echo "error: zip is required to package Windows archives" >&2
    exit 1
  fi
  archive="$outdir/$name.zip"
  (cd "$stage" && zip -X -9 -q -r "$archive" "$name")
  echo "==> packaged $archive"
  if command -v unzip >/dev/null 2>&1; then
    unzip -l "$archive"
  fi
else
  archive="$outdir/$name.tar.gz"
  # `gzip -n` keeps the compressed stream free of the current time.
  tar --sort=name --mtime="@$epoch" --owner=0 --group=0 --numeric-owner \
    -cf - -C "$stage" "$name" | gzip -9 -n > "$archive"
  echo "==> packaged $archive"
  tar -tzvf "$archive"
fi

sha256sum "$archive"
