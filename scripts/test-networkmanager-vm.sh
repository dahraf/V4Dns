#!/usr/bin/env bash
# Run only on a fresh hosted runner; the fixture owns a dedicated veth pair.
set -euo pipefail
export LC_ALL=C
if [[ ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted ]]; then
  echo 'Refusing to configure NetworkManager outside a disposable GitHub runner.' >&2
  exit 1
fi

client=v4dnsnm
server=v4dnsnmsrv
profile=v4dns-ci-ethernet
config=/etc/NetworkManager/conf.d/99-v4dns-ci.conf
for link in "$client" "$server"; do
  if ip link show dev "$link" >/dev/null 2>&1; then
    echo "Test link already exists: $link" >&2
    exit 1
  fi
done
if command -v nmcli >/dev/null || systemctl is-active --quiet NetworkManager ||
    [[ -e "$config" || -L "$config" ]]; then
  echo 'The fixture needs a fresh runner without NetworkManager.' >&2
  exit 1
fi
systemctl is-active --quiet systemd-resolved

work=$(mktemp -d)
main_default=$(ip -4 route show default)
cleanup() {
  local result=$?
  trap - EXIT
  if (( result != 0 )); then
    nmcli device status || true
    nmcli connection show --active || true
    resolvectl dns || true
    sudo journalctl -u NetworkManager -n 40 --no-pager || true
  fi
  if [[ -s "$work/dnsmasq.pid" ]]; then
    sudo kill "$(cat "$work/dnsmasq.pid")" || true
  fi
  sudo systemctl stop NetworkManager.service || true
  sudo ip link delete "$client" 2>/dev/null || true
  sudo rm -f -- "$config" /var/lib/v4dns/networkmanager-state.json
  rm -rf -- "$work"
  if [[ "$(ip -4 route show default)" != "$main_default" ]]; then
    echo 'Main table default changed during isolated fixture.' >&2
    exit 1
  fi
  exit "$result"
}
for path in /var/lib/v4dns/networkmanager-state.json /var/lib/v4dns/state.json /etc/systemd/resolved.conf.d/60-v4dns.conf; do
  if [[ -e "$path" || -L "$path" ]]; then
    echo "Existing configuration or state: $path" >&2
    rm -rf -- "$work"
    exit 1
  fi
done
trap cleanup EXIT

go build -o "$work/v4dns" ./cmd/v4dns
go test -c -o "$work/networkmanager.test" ./internal/provider

# Prevent package installation from starting NetworkManager before the
# uplink has been excluded. Use a runtime mask on the disposable VM.
sudo systemctl mask --runtime NetworkManager.service
sudo apt-get update -qq
sudo apt-get install -y --no-install-recommends network-manager dnsmasq-base
sudo install -d "$(dirname "$config")"
sudo tee "$config" >/dev/null <<CONFIG
[main]
dns=systemd-resolved
rc-manager=unmanaged
dhcp=internal
no-auto-default=*
[keyfile]
unmanaged-devices=*,except:interface-name:$client
CONFIG

sudo ip link add "$client" type veth peer name "$server"
for address in 192.0.2.1 192.0.2.2 192.0.2.3; do
  sudo ip addr add "$address/24" dev "$server"
done
sudo ip link set "$server" up
sudo ip link set "$client" up
sudo dnsmasq --conf-file=/dev/null --port=0 --interface="$server" --bind-interfaces \
  --pid-file="$work/dnsmasq.pid" --dhcp-leasefile="$work/dnsmasq.leases" \
  --dhcp-range=192.0.2.20,192.0.2.25,255.255.255.0,1h \
  --dhcp-option=option:router --dhcp-option=option:dns-server,192.0.2.1

sudo systemctl unmask --runtime NetworkManager.service
sudo systemctl start NetworkManager.service
sudo nmcli connection add type ethernet ifname "$client" con-name "$profile" \
  connection.autoconnect no ipv4.method auto ipv4.never-default yes \
  ipv4.dns 192.0.2.2 ipv4.dns-search '~example.com' ipv4.dns-priority 75 ipv6.method disabled
uuid=$(nmcli -g connection.uuid connection show "$profile")
sudo nmcli --wait 25 connection up uuid "$uuid" ifname "$client"
[[ "$(ip -4 route show default)" == "$main_default" ]]

"$work/v4dns" doctor
sudo env V4DNS_VM_BIN="$work/v4dns" V4DNS_NM_UUID="$uuid" V4DNS_NETWORKMANAGER_VM=1 GITHUB_ACTIONS=true RUNNER_ENVIRONMENT=github-hosted \
  "$work/networkmanager.test" -test.v -test.run '^TestNetworkManagerHostedVM$' -test.timeout=75s
