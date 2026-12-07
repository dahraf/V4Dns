#!/usr/bin/env bash
# This test deliberately changes the resolver on a disposable GitHub VM.
set -euo pipefail
if [[ ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted ]]; then
  echo 'Refusing to alter DNS outside a disposable GitHub-hosted runner.' >&2
  exit 1
fi

work=$(mktemp -d)
baseline=/run/systemd/resolved.conf.d/01-v4dns-ci.conf
service_override=/run/systemd/system/systemd-resolved.service.d/90-v4dns-ci.conf
empty_netif=/run/v4dns-ci-netif
cleanup() {
  local result=$?
  trap - EXIT
  if (( result != 0 )); then
    sudo resolvectl dns || true
    sudo journalctl -u systemd-resolved -n 25 --no-pager || true
  fi
  if [[ ${ipv6_link_created:-false} == true ]]; then
    sudo ip link delete "$ipv6_link" || true
  fi
  sudo rm -f -- "$baseline" "$service_override"
  sudo systemctl daemon-reload || true
  sudo systemctl restart systemd-resolved || true
  if [[ ${resolv_conf_replaced:-false} == true ]]; then
    if ! sudo cp -a --remove-destination -- "$work/runner-resolv.conf" /etc/resolv.conf; then
      echo "Could not restore the runner resolv.conf." >&2
      result=1
    fi
  fi
  sudo rmdir -- "$empty_netif/links" "$empty_netif" 2>/dev/null || true
  rm -rf -- "$work"
  exit "$result"
}
trap cleanup EXIT

revision=$(git rev-parse --verify HEAD)
CGO_ENABLED=0 go build -mod=readonly -trimpath -buildvcs=false \
  -ldflags "-X main.version=v0.0.0 -X main.commit=$revision" -o "$work/v4dns" ./cmd/v4dns

# Exercise the unmodified installer and native binary before changing DNS.
# Only the unpublished GitHub Release downloads are supplied by the fixture.
(
  case $(uname -m) in
    x86_64) asset=v4dns-linux-amd64 ;;
    aarch64) asset=v4dns-linux-arm64 ;;
    *) exit 1 ;;
  esac
  cp "$work/v4dns" "$work/$asset"
  (cd "$work" && sha256sum "$asset" > SHA256SUMS)
  export V4DNS_TEST_ASSETS="$work" V4DNS_TEST_ASSET="$asset"
  export V4DNS_VERSION=v0.0.0 TERM=xterm-256color
  curl() {
    local prefix=https://github.com/dahraf/V4Dns/releases/download/v0.0.0/
    local url=${@: -3:1} output_flag=${@: -2:1} destination=${@: -1}
    [[ $output_flag == -o && $url == "$prefix"* ]] || return 1
    local file=${url#"$prefix"}
    [[ $file == SHA256SUMS || $file == "$V4DNS_TEST_ASSET" ]] || return 1
    cp -- "$V4DNS_TEST_ASSETS/$file" "$destination"
  }
  export -f curl
  [[ ! -e /usr/local/bin/v4dns && ! -L /usr/local/bin/v4dns ]]
  trap 'sudo rm -f /usr/local/bin/v4dns' EXIT
  python3 - <<'PY'
import os
import select
import subprocess
import sys
import time

with subprocess.Popen(
    ["script", "-qec", "stty rows 30 cols 100; bash install.sh", "/dev/null"],
    stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
) as process:
    deadline = time.monotonic() + 30
    output = bytearray()
    menu_seen = False
    try:
        while select.select([process.stdout], [], [], max(0, deadline - time.monotonic()))[0]:
            chunk = os.read(process.stdout.fileno(), 4096)
            if not chunk:
                break
            output.extend(chunk)
            if not menu_seen and b"Install / review DNS configuration" in output and b"Exit" in output:
                menu_seen = True
                process.stdin.write(b"\x1b[B" * 4 + b"\r")
                process.stdin.flush()
        if process.wait(timeout=max(0, deadline - time.monotonic())) or not menu_seen:
            raise RuntimeError("The installed V4Dns menu did not open and exit successfully")
    except Exception:
        process.kill()
        sys.stderr.buffer.write(output)
        raise
    print("Packaged V4Dns installed and opened its terminal menu")
PY
  cmp "$work/v4dns" /usr/local/bin/v4dns
)

go test -c -o "$work/resolved.test" ./internal/provider
systemctl --version | head -n 1
systemctl is-active --quiet systemd-resolved

# Some GitHub VM images use a regular resolv.conf even with resolved running.
# This is a resolved-ownership fixture, so give only the disposable runner
# the stub symlink expected on the target hosts. Production still refuses a
# static file. Save and restore the exact original file or symlink.
if [[ $(readlink -f /etc/resolv.conf) != /run/systemd/resolve/stub-resolv.conf ]]; then
  sudo test -f /run/systemd/resolve/stub-resolv.conf
  sudo cp -a -- /etc/resolv.conf "$work/runner-resolv.conf"
  resolv_conf_replaced=true
  sudo ln -sfn -- /run/systemd/resolve/stub-resolv.conf /etc/resolv.conf
fi
"$work/v4dns" doctor

# Run the native DHCP/static ownership fixture once; TLS still runs on both architectures.
if [[ "$(uname -m)" == x86_64 ]]; then
  bash scripts/test-native-networkd.sh "$work/resolved.test" "$work/v4dns"
fi

# resolved reads systemd-networkd lease DNS from its /run state even when
# networkd is frozen. Hide that state only inside resolved's mount namespace,
# leaving the VM's network daemon, DHCP lease, addresses and routes alone.
sudo install -d /run/systemd/resolved.conf.d "$(dirname "$service_override")" "$empty_netif/links"
printf '[Unit]\nStartLimitIntervalSec=0\n[Service]\nBindReadOnlyPaths=%s:/run/systemd/netif\n' "$empty_netif" | sudo tee "$service_override" >/dev/null
printf '[Resolve]\nDNS=\nFallbackDNS=\nDNSSEC=no\nDNSOverTLS=no\n' | sudo tee "$baseline" >/dev/null
sudo systemctl daemon-reload
sudo systemctl restart systemd-resolved
"$work/v4dns" plan --ipv6 off
sudo env V4DNS_VM_BIN="$work/v4dns" V4DNS_RESOLVED_VM=1 GITHUB_ACTIONS=true RUNNER_ENVIRONMENT=github-hosted "$work/resolved.test" -test.v -test.run '^TestResolved(HostedVM|SecureHostedVM)$' -test.timeout=120s

# Exercise an IPv6-only upstream profile without adding a default to the
# runner's main table or relying on the runner having public IPv6 access.
ipv6_link=v4dnsci6
sudo ip link add "$ipv6_link" type dummy
ipv6_link_created=true
sudo ip link set "$ipv6_link" up
sudo ip -6 addr add fd42:1745:57::53/64 dev "$ipv6_link" nodad
sudo ip -6 route add default dev "$ipv6_link" table 17457
sudo env V4DNS_VM_BIN="$work/v4dns" V4DNS_RESOLVED_VM=1 GITHUB_ACTIONS=true RUNNER_ENVIRONMENT=github-hosted "$work/resolved.test" -test.v -test.run '^TestResolvedIPv6HostedVM$' -test.timeout=55s
