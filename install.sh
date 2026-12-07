#!/usr/bin/env bash
# Install a V4Dns release binary and open the server review.
set -euo pipefail

if [[ ${1:-} == --help ]]; then
  echo 'Usage: bash install.sh [setup flags]'
  echo 'Set V4DNS_VERSION=vX.Y.Z to install a specific release.'
  exit 0
fi

[[ $(uname -s) == Linux ]] || { echo 'V4Dns requires Linux.' >&2; exit 1; }
case $(uname -m) in
  x86_64) arch=amd64 ;;
  aarch64) arch=arm64 ;;
  armv7l|armv8l) arch=arm ;;
  armv6l) arch=armv6 ;;
  i386|i486|i586|i686) arch=386 ;;
  *) echo 'No V4Dns release binary for this CPU.' >&2; exit 1 ;;
esac
for dependency in curl sha256sum awk; do
  command -v "$dependency" >/dev/null || { echo "Install $dependency before running V4Dns." >&2; exit 1; }
done
privilege=()
if (( EUID != 0 )); then
  command -v sudo >/dev/null || { echo 'Run from a root terminal or use sudo.' >&2; exit 1; }
  privilege=(sudo --)
fi

release=${V4DNS_VERSION:-latest}
base=https://github.com/dahraf/V4Dns/releases
if [[ $release == latest ]]; then
  url="$base/latest/download"
elif [[ $release =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  url="$base/download/$release"
else
  echo 'Expected a stable version such as v1.2.3.' >&2
  exit 1
fi

asset="v4dns-linux-$arch"
workspace=$(mktemp -d)
staged=
cleanup() {
  rm -rf -- "$workspace"
  if [[ -n $staged ]]; then "${privilege[@]}" rm -f -- "$staged"; fi
}
trap cleanup EXIT
fetch=(curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 --connect-timeout 10 --max-time 120)
printf 'V4Dns / Install\nDownloading %s from %s…\n' "$asset" "$release"
if ! "${fetch[@]}" "$url/SHA256SUMS" -o "$workspace/SHA256SUMS"; then
  echo 'The release manifest is unavailable. For a draft build, use the reviewed source launcher.' >&2
  exit 1
fi
expected=$(awk -v asset="$asset" '$2 == asset { print $1 }' "$workspace/SHA256SUMS")
[[ $expected =~ ^[0-9a-f]{64}$ ]] || { echo "Invalid checksum for $asset." >&2; exit 1; }
"${fetch[@]}" "$url/$asset" -o "$workspace/$asset"
(cd "$workspace" && printf '%s  %s\n' "$expected" "$asset" | sha256sum -c -)
chmod 0755 "$workspace/$asset"
"$workspace/$asset" version

destination=/usr/local/bin/v4dns
if [[ ! -d /usr/local/bin ]]; then
  "${privilege[@]}" install -d -m 0755 /usr/local/bin
fi
staged=$("${privilege[@]}" mktemp /usr/local/bin/.v4dns-XXXXXXXX)
"${privilege[@]}" install -m 0755 "$workspace/$asset" "$staged"
"${privilege[@]}" mv -fT -- "$staged" "$destination"
staged=
printf 'Installed %s\nDNS settings are reviewed before applying.\n' "$destination"
if (( $# == 0 )); then set -- --review; fi
"${privilege[@]}" "$destination" setup "$@"
