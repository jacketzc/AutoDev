#!/usr/bin/env bash
set -euo pipefail

version=${1:-}
number='(0|[1-9][0-9]*)'
if [[ $# -ne 1 || ! "$version" =~ ^v$number\.$number\.$number$ ]]; then
  echo "Usage: $0 vMAJOR.MINOR.PATCH" >&2
  exit 2
fi

cd -- "$(dirname -- "$0")/.."
mkdir -p dist
stage=$(mktemp -d dist/.package-linux-amd64.XXXXXX)
trap 'rm -rf -- "$stage"' EXIT

GOENV=off GOFLAGS= GOEXPERIMENT= GOWORK=off GOTOOLCHAIN=local \
  GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 \
  go build -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w' -o "$stage/autodev" ./cmd/autodev

actual_version=$("$stage/autodev" --version)
if [[ "$actual_version" != "autodev $version" ]]; then
  printf 'Expected autodev %s, got %s\n' "$version" "$actual_version" >&2
  exit 1
fi

archive="autodev-$version-linux-amd64.tar.gz"
(
  cd -- "$stage"
  LC_ALL=C tar --format=ustar --mtime=@0 --owner=0 --group=0 --numeric-owner --mode=0755 \
    -cf - autodev | gzip -n -9 > "$archive"
  sha256sum "$archive" > "$archive.sha256"
)
mv -- "$stage/$archive" "$stage/$archive.sha256" dist/
printf '%s\n' "dist/$archive" "dist/$archive.sha256"
