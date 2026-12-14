#!/usr/bin/env bash
set -euo pipefail

version=${1:-}
number='(0|[1-9][0-9]*)'
if [[ $# -lt 1 || $# -gt 2 || ( $# -eq 2 && $2 != --windows ) ||
      ! "$version" =~ ^v$number\.$number\.$number(\.$number)?(-preview)?$ ]]; then
  echo "Usage: $0 vMAJOR.MINOR.PATCH[.REVISION][-preview] [--windows]" >&2
  exit 2
fi

cd -- "$(dirname -- "$0")/.."
umask 022
mkdir -p dist
stage=$(mktemp -d dist/.package-linux-amd64.XXXXXX)
trap 'rm -rf -- "$stage"' EXIT

export GOENV=off GOFLAGS= GOEXPERIMENT= GOWORK=off GOTOOLCHAIN=local
export GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0
go build -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w' -o "$stage/autodev" ./cmd/autodev

actual_version=$("$stage/autodev" --version)
if [[ "$actual_version" != "autodev $version" ]]; then
  printf 'Expected autodev %s, got %s\n' "$version" "$actual_version" >&2
  exit 1
fi

module_dir() {
  local dir
  dir=$(go list -mod=readonly -m -f "{{if and (eq .Version \"$2\") (not .Replace)}}{{.Dir}}{{end}}" "$1") || return
  if [[ -z "$dir" ]]; then
    printf 'Expected downloaded module %s at %s\n' "$1" "$2" >&2
    return 1
  fi
  printf '%s\n' "$dir"
}

append_notice() {
  local component=$1 file=$2
  if [[ ! -s "$file" ]]; then
    printf 'Missing notice for %s at %s\n' "$component" "$file" >&2
    return 1
  fi
  printf '=== %s / %s ===\n\n' "$component" "${file##*/}"
  cat -- "$file"
  printf '\n\n'
}

toml=github.com/BurntSushi/toml
toml_version=v1.4.0
sys=golang.org/x/sys
sys_version=v0.30.0
toml_dir=$(module_dir "$toml" "$toml_version")
sys_dir=$(module_dir "$sys" "$sys_version")
go_root=$(go env GOROOT)
go_version=$(go env GOVERSION)
notices=THIRD_PARTY_NOTICES.txt
{
  append_notice "$toml $toml_version" "$toml_dir/COPYING"
  append_notice "$sys $sys_version" "$sys_dir/LICENSE"
  append_notice "$sys $sys_version" "$sys_dir/PATENTS"
  append_notice "$go_version toolchain" "$go_root/LICENSE"
  append_notice "$go_version toolchain" "$go_root/PATENTS"
} > "$stage/$notices"

cp -- LICENSE "$stage/LICENSE"

archive=autodev-linux-amd64.tar.gz
(
  cd -- "$stage"
  LC_ALL=C tar --format=ustar --mtime=@0 --owner=0 --group=0 --numeric-owner \
    -cf - autodev LICENSE "$notices" | gzip -n -9 > "$archive"
  tar -xOzf "$archive" LICENSE | cmp - LICENSE
  tar -xOzf "$archive" "$notices" | cmp - "$notices"
  sha256sum "$archive" > SHA256SUMS
)
if [[ ${2:-} == --windows ]]; then
  windows=autodev-windows-amd64.zip
  GOOS=windows go build -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w' -o "$stage/autodev.exe" ./cmd/autodev
  cp -- README.md README_EN.md "$stage/"
  (
    cd -- "$stage"
    touch -d '2000-01-01 UTC' autodev.exe LICENSE "$notices" README*.md
    TZ=UTC zip -X -q -9 "$windows" autodev.exe LICENSE "$notices" README.md README_EN.md
    unzip -tq "$windows"
    sha256sum "$windows" >> SHA256SUMS
  )
  mv -- "$stage/$windows" dist/
  printf '%s\n' "dist/$windows"
fi
mv -- "$stage/$archive" "$stage/SHA256SUMS" dist/
printf '%s\n' "dist/$archive" dist/SHA256SUMS
