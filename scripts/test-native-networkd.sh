#!/usr/bin/env bash
# Native networkd fixture: never use the VM's uplink or edit Netplan.
set -euo pipefail
if [[ ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted ]]; then
  echo 'Refusing to configure test links outside a disposable GitHub runner.' >&2
  exit 1
fi
binary=$1
cli=$2
network=/run/systemd/network
dhcp=v4dnsdhcp
server=v4dnssrv
static=v4dnsstat
dhcpfile="$network/01-v4dns-ci-dhcp.network"
serverfile="$network/01-v4dns-ci-server.network"
staticfile="$network/01-v4dns-ci-static.network"
dhcpdrop="$dhcpfile.d/90-v4dns-ci.conf"
staticdrop="$staticfile.d/90-v4dns-ci.conf"
for link in "$dhcp" "$server" "$static"; do
  if ip link show dev "$link" >/dev/null 2>&1; then
    echo "Test link already exists: $link" >&2
    exit 1
  fi
done
for path in "$dhcpfile" "$serverfile" "$staticfile" "$dhcpfile.d" "$staticfile.d"; do
  if [[ -e "$path" || -L "$path" ]]; then
    echo "Test file already exists: $path" >&2
    exit 1
  fi
done
if ! systemctl is-active --quiet systemd-networkd; then
  echo 'Native fixture requires active systemd-networkd.' >&2
  exit 1
fi

main_default=$(ip -4 route show default)
cleanup_native() {
  local result=$?
  trap - EXIT
  if (( result != 0 )); then
    resolvectl dns || true
    ip -4 route show table 17455 || true
    ip -4 route show table 17456 || true
    sudo journalctl -u systemd-networkd -n 25 --no-pager || true
  fi
  sudo ip link delete "$dhcp" 2>/dev/null || true
  sudo ip link delete "$static" 2>/dev/null || true
  sudo rm -f -- "$dhcpfile" "$serverfile" "$staticfile" "$dhcpdrop" "$staticdrop"
  sudo rmdir -- "$dhcpfile.d" "$staticfile.d" 2>/dev/null || true
  sudo networkctl reload
  [[ "$(ip -4 route show default)" == "$main_default" ]] || {
    echo 'Main table default changed during isolated fixture.' >&2
    exit 1
  }
  exit "$result"
}
trap cleanup_native EXIT

sudo tee "$serverfile" >/dev/null <<CONFIG
[Match]
Name=$server
[Network]
Address=192.0.2.1/24
LinkLocalAddressing=no
IPv6AcceptRA=no
DHCPServer=yes
[DHCPServer]
PoolOffset=20
PoolSize=1
EmitDNS=yes
DNS=203.0.113.53
EmitRouter=yes
Router=192.0.2.1
CONFIG
sudo tee "$dhcpfile" >/dev/null <<CONFIG
[Match]
Name=$dhcp
[Network]
DHCP=ipv4
LinkLocalAddressing=no
IPv6AcceptRA=no
[DHCPv4]
UseDNS=yes
UseRoutes=yes
UseGateway=yes
RouteTable=17455
CONFIG
sudo tee "$staticfile" >/dev/null <<CONFIG
[Match]
Name=$static
[Network]
Address=198.51.100.10/24
DNS=198.51.100.53
LinkLocalAddressing=no
IPv6AcceptRA=no
ConfigureWithoutCarrier=yes
[Route]
Destination=0.0.0.0/0
Gateway=198.51.100.1
GatewayOnLink=yes
Table=17456
CONFIG
sudo networkctl reload
sudo ip link add "$dhcp" type veth peer name "$server"
sudo ip link add "$static" type dummy
sudo ip link set "$server" up
sudo ip link set "$dhcp" up
sudo ip link set "$static" up

wait_for() {
  for (( attempt=0; attempt<40; attempt++ )); do
    if "$@"; then return 0; fi
    sleep 0.5
  done
  printf 'Timed out waiting for %s\n' "$*" >&2
  return 1
}
has_dns() { resolvectl dns "$1" | grep -Fq -- "$2"; }
has_no_dns() { resolvectl dns "$1" | grep -Eq '^Link [0-9]+ \([^)]*\):[[:space:]]*$'; }
has_address() { ip -o -4 addr show dev "$1" | grep -Fq -- "$2"; }
has_route() { ip -4 route show table "$1" default | grep -Fq -- "default via $2 dev $3"; }
fixture_network_ok() {
  wait_for has_address "$dhcp" 192.0.2.20/24
  wait_for has_route 17455 192.0.2.1 "$dhcp"
  wait_for has_address "$static" 198.51.100.10/24
  wait_for has_route 17456 198.51.100.1 "$static"
  [[ "$(ip -4 route show default)" == "$main_default" ]]
}
fixture_network_ok
wait_for has_dns "$dhcp" 203.0.113.53
wait_for has_dns "$static" 198.51.100.53

# Real per-link entries must block a write, before the secure test later
# hides lease files for deterministic global-only TLS verification.
sudo env V4DNS_VM_BIN="$cli" V4DNS_RESOLVED_VM=1 GITHUB_ACTIONS=true RUNNER_ENVIRONMENT=github-hosted \
  "$binary" -test.v -test.run '^TestResolvedNativeLinkGuard$' -test.timeout=20s

# Test candidate overrides only on dedicated interfaces, not the VM uplink.
sudo install -d "$dhcpfile.d" "$staticfile.d"
printf '[DHCPv4]\nUseDNS=no\n' | sudo tee "$dhcpdrop" >/dev/null
printf '[Network]\nDNS=\n' | sudo tee "$staticdrop" >/dev/null
sudo networkctl reload
wait_for has_no_dns "$dhcp"
wait_for has_no_dns "$static"
fixture_network_ok
sudo networkctl renew "$dhcp"
fixture_network_ok
wait_for has_no_dns "$dhcp"
echo 'Native DHCP and static DNS suppressed; fixture addresses and routing-table defaults verified after reload and DHCP renewal.'

sudo rm -- "$dhcpdrop" "$staticdrop"
sudo networkctl reload
fixture_network_ok
wait_for has_dns "$dhcp" 203.0.113.53
wait_for has_dns "$static" 198.51.100.53
echo 'Removing DNS-only drop-ins restored both original DNS sources.'
