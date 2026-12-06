#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 2 || $# -gt 3 || $(go env GOHOSTOS) != linux ]]; then
  printf 'Usage on Linux: %s OUTPUT_DIR X.Y.Z [PREVIOUS_OUTPUT_DIR]\n' "$0" >&2
  exit 2
fi
version=$2
if [[ ! $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  printf 'Invalid build version\n' >&2
  exit 2
fi
root=$(cd "$(dirname "$0")/.." && pwd)
output=$(mkdir -p "$1" && cd "$1" && pwd)
previous=''
if [[ $# -eq 3 ]]; then
  previous=$(mkdir -p "$3" && cd "$3" && pwd)
fi
case "$(go env GOHOSTARCH)" in
  amd64) image='quay.io/pypa/manylinux2014_x86_64@sha256:e41a4e96b1e908740d0664bcaba34455a81c7219f0c0b3e093abdc058a52f551' ;;
  arm64) image='quay.io/pypa/manylinux2014_aarch64@sha256:d89ab181c09f5a25372e3c4afa0e2d08e17f0a9feb5d94d94194b5fd9f5dcace' ;;
  *) printf 'Unsupported Linux architecture\n' >&2; exit 2 ;;
esac
cd "$root"
go mod download
docker_args=(
  --rm --network none --user "$(id -u):$(id -g)"
  -v "$root:/src:ro" -v "$output:/out"
  -v "$(go env GOROOT):/go-toolchain:ro" -v "$(go env GOMODCACHE):/modcache:ro"
  -e GOMODCACHE=/modcache -e GOCACHE=/tmp/go-build
  -e GOTOOLCHAIN=local -e GOPROXY=off -e GOSUMDB=off -e CGO_ENABLED=1
  -w /src
)
directories=("$output")
if [[ -n $previous ]]; then
  docker_args+=(-v "$previous:/previous")
  directories+=("$previous")
fi
docker run "${docker_args[@]}" "$image" /bin/bash -ec '
  build() {
    /go-toolchain/bin/go build -mod=readonly -buildvcs=false -trimpath -buildmode=c-shared \
      -ldflags "-s -w -X main.version=$1" -o "$2/cpa-codex-bps-bridge.so" ./cmd/bridge
    rm "$2/cpa-codex-bps-bridge.h"
  }
  build "$1" /out
  if [[ -d /previous ]]; then
    build 0.0.0 /previous
  fi
' bash "$version"

for directory in "${directories[@]}"; do
  library="$directory/cpa-codex-bps-bridge.so"
  glibc_required=$(readelf --version-info "$library" | sed -nE 's/.*Name: GLIBC_([0-9.]+).*/\1/p' | sort -V | tail -1)
  if [[ -z $glibc_required || $(printf '%s\n' "$glibc_required" 2.17 | sort -V | tail -1) != 2.17 ]]; then
    printf 'Unexpected GLIBC requirement for %s: %s\n' "$library" "$glibc_required" >&2
    exit 1
  fi
  printf 'GLIBC requirement for %s: %s\n' "$library" "$glibc_required"
done
