#!/usr/bin/env bash
# Build a reviewed V4Dns source checkout and enter interactive setup.
set -euo pipefail

cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
source_dir=$(pwd -P)
printf 'V4Dns — guided server DNS setup\nBinary: %s/bin/v4dns\nDNS configuration requires approval of the preview.\n' "$source_dir"
if [[ $(uname -s) != Linux ]]; then
  echo 'V4Dns setup requires Linux.' >&2
  exit 1
fi

privilege=()
if (( EUID != 0 )); then
  if ! command -v sudo >/dev/null; then
    echo 'Run setup from a root terminal or use a server with sudo.' >&2
    exit 1
  fi
  privilege=(sudo --)
fi

workspace=$(mktemp -d)
staged=
trap 'rm -rf -- "$workspace"; if [[ -n $staged ]]; then rm -f -- "$staged"; fi' EXIT
export GOENV=off GOWORK=off GOTOOLCHAIN=local CGO_ENABLED=0 GOFLAGS= GOOS=linux
unset GOARCH GOARM
go_binary=$(command -v go || true)
go_version=
if [[ -n $go_binary ]]; then
  go_version=$("$go_binary" version 2>/dev/null || true)
fi
# go.mod requires Go 1.24.2 or newer.
if ! [[ $go_version =~ ^go[[:space:]]version[[:space:]]go([0-9]+)\.([0-9]+)(\.([0-9]+))? ]] ||
   (( BASH_REMATCH[1] < 1 || (BASH_REMATCH[1] == 1 && (BASH_REMATCH[2] < 24 ||
      (BASH_REMATCH[2] == 24 && ${BASH_REMATCH[4]:-0} < 2))) )); then
  # The compiler is unpacked in temporary storage and discarded after setup.
  go_release=go1.26.11
  case $(uname -m) in
    x86_64)
      go_arch=amd64
      digest=9849f4e04ee35303714e34fbc3ac8ab44ea3e448a95aa182f91e3b9b79c710ec ;;
    aarch64)
      go_arch=arm64
      digest=6c2f29b458b5add0835f18b776f69c8881a6d88428f1484a6da55755e620757e ;;
    armv6l|armv7l|armv8l)
      go_arch=armv6l
      digest=257f2826168ae0eb763eff74d83227dcef0ab9ed16fbf32e21c2678c7e436db5 ;;
    i386|i486|i586|i686)
      go_arch=386
      digest=e1d145019e9fef787d1e1aaa089bfd0f211fcc75a47b83253b30355c4e30d64b ;;
    *)
      echo 'No bundled toolchain selection for this CPU. Use an existing supported Go toolchain.' >&2
      exit 1 ;;
  esac
  archive="$workspace/$go_release.linux-$go_arch.tar.gz"
  echo "Downloading the verified temporary Go toolchain ($go_release, $go_arch)."
  curl -fsSL --retry 2 --proto '=https' --proto-redir '=https' --connect-timeout 10 --max-time 180 \
    "https://dl.google.com/go/$go_release.linux-$go_arch.tar.gz" -o "$archive"
  printf '%s  %s\n' "$digest" "$archive" | sha256sum -c -
  tar -xzf "$archive" -C "$workspace"
  unset GOROOT
  go_binary="$workspace/go/bin/go"
fi

revision=${V4DNS_SOURCE_REVISION:-}
if [[ -z $revision && -e .git ]] && command -v git >/dev/null; then
  revision=$(git rev-parse --verify HEAD 2>/dev/null || true)
fi
metadata=()
if [[ $revision =~ ^[0-9a-f]{40}$ ]]; then
  metadata=(-ldflags "-X main.commit=$revision")
fi

mkdir -p "$source_dir/bin"
GOPROXY=https://proxy.golang.org GOSUMDB=sum.golang.org "$go_binary" build -mod=readonly -trimpath -buildvcs=false "${metadata[@]}" -o "$workspace/v4dns" ./cmd/v4dns
binary="$source_dir/bin/v4dns"
staged=$(mktemp "$source_dir/bin/.v4dns-XXXXXXXX")
install -m 0755 "$workspace/v4dns" "$staged"
mv -fT -- "$staged" "$binary"
staged=
printf 'Built %s\n' "$binary"
printf 'Rollback command: sudo %q rollback\n' "$binary"
"${privilege[@]}" "$binary" setup "$@"
