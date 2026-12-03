#!/usr/bin/env bash
# This test deliberately changes the resolver on a disposable GitHub VM.
set -euo pipefail
if [[ ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted ]]; then
  echo 'Refusing to alter DNS outside a disposable GitHub-hosted runner.' >&2
  exit 1
fi

work=$(mktemp -d)
baseline=/run/systemd/resolved.conf.d/01-v4dns-ci.conf
frozen=0
cleanup() {
  local result=$?
  trap - EXIT
  if (( result != 0 )); then
    sudo resolvectl dns || true
    sudo journalctl -u systemd-resolved -n 25 --no-pager || true
  fi
  sudo rm -f -- "$baseline"
  sudo systemctl restart systemd-resolved || true
  if (( frozen )); then
    sudo systemctl thaw systemd-networkd
  fi
  rm -rf -- "$work"
  exit "$result"
}
trap cleanup EXIT

go build -o "$work/v4dns" ./cmd/v4dns
go test -c -o "$work/resolved.test" ./internal/provider
systemctl --version | head -n 1
"$work/v4dns" doctor
systemctl is-active --quiet systemd-resolved

# Prevent DHCP from repopulating per-link resolvers while we exercise the
# global-only provider. Freezing the daemon leaves the kernel routes untouched.
if systemctl is-active --quiet systemd-networkd; then
  sudo systemctl freeze systemd-networkd
  frozen=1
fi
sudo install -d /run/systemd/resolved.conf.d
printf '[Resolve]\nDNS=\nFallbackDNS=\nDNSSEC=no\nDNSOverTLS=no\n' | sudo tee "$baseline" >/dev/null
sudo systemctl restart systemd-resolved
"$work/v4dns" plan --ipv6 off
sudo env V4DNS_RESOLVED_VM=1 GITHUB_ACTIONS=true RUNNER_ENVIRONMENT=github-hosted "$work/resolved.test" -test.v -test.run '^TestResolvedHostedVM$' -test.timeout=90s
