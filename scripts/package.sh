#!/usr/bin/env bash
# Prepare the binary assets and manifest consumed by install.sh.
set -euo pipefail

version=${1:-dev}
destination=${2:-dist}
[[ $version == dev || $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || exit 1
revision=$(git rev-parse --verify HEAD)
mkdir -p "$destination"
destination=$(cd "$destination" && pwd -P)
export CGO_ENABLED=0 GOOS=linux
assets=()
for arch in amd64 arm64 arm armv6 386; do
  asset="v4dns-linux-$arch"
  case $arch in
    arm) export GOARCH=arm GOARM=7 ;;
    armv6) export GOARCH=arm GOARM=6 ;;
    *) export GOARCH=$arch; unset GOARM ;;
  esac
  go build -mod=readonly -trimpath -buildvcs=false -ldflags "-X main.version=$version -X main.commit=$revision" \
    -o "$destination/$asset" ./cmd/v4dns
  assets+=("$asset")
done
cp install.sh "$destination/"
(cd "$destination" && sha256sum "${assets[@]}" > SHA256SUMS && sha256sum -c SHA256SUMS)
