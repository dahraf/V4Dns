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
  sudo rmdir -- "$empty_netif/links" "$empty_netif" 2>/dev/null || true
  rm -rf -- "$work"
  exit "$result"
}
trap cleanup EXIT

go build -o "$work/v4dns" ./cmd/v4dns
go test -c -o "$work/resolved.test" ./internal/provider
systemctl --version | head -n 1
"$work/v4dns" doctor
systemctl is-active --quiet systemd-resolved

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
