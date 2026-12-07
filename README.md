# V4Dns

**Safe, repeatable DNS configuration and verification for Linux servers.**

V4Dns is a small Go-based host utility designed to detect the active DNS stack, select a compatible configuration provider, validate resolver reachability, apply changes transactionally, and roll back when verification fails.

> **Development status:** early development. Writable providers are available for `systemd-resolved` and a deliberately constrained NetworkManager mode. `resolvconf/openresolv` and direct `resolv.conf` management are detected but not modified.

## First preview

The first preview targets **Linux on `amd64` and `arm64`** with an active
`systemd-resolved` host resolver. The packaged installer selects the
matching executable, verifies its SHA-256 against the release manifest,
and opens the terminal menu. The menu shows the current DNS and proposed
changes, asks for confirmation, saves a backup, verifies the active DNS
after applying, and supports restoring the previous configuration.
A new guided setup uses authenticated DNS-over-TLS and strict DNSSEC by
default. IPv6 resolvers are included when reachability checks pass.

| Environment | Verified behavior |
| --- | --- |
| Ubuntu 24.04 GitHub-hosted VMs, `amd64` and `arm64` | Packaged installer with test assets, terminal menu, authenticated DoT, strict DNSSEC, resolver checks, and rollback |
| Hetzner Helsinki, Ubuntu 26.04.1 LTS, `amd64` | Earlier guided build with Google and Cloudflare over IPv4 and IPv6, effective DoT and DNSSEC, and terminal restore of provider DNS |
| Other CPU architectures | Some binaries can be built, but this preview targets the two architectures tested end to end |
| Cloudflare WARP and other applications that manage DNS | See the resolver ownership notes below. WARP coexistence has no end-to-end verification for this preview |

The first public release is pending. See the [server runbook](docs/server-runbook.md)
for the current source path and [Linux compatibility](docs/compatibility.md)
for provider-specific constraints and test details.

### Which applications use these settings?

Host applications that use the system resolver follow its effective DNS
configuration. Applications, containers, and VPN clients can choose a
different resolver, including their own DoH or DNS proxy. For the Cloudflare One Client, Traffic only (`TunnelOnly`) leaves DNS
resolution with the operating system. Traffic and DNS and DNS only send
queries through the client's DNS resolver. Cloudflare also documents
potential IPv6 DNS connectivity issues in Traffic only mode when IPv6 DNS
server addresses are routed through WARP. See
[Cloudflare One Client modes](https://developers.cloudflare.com/cloudflare-one/team-and-resources/devices/cloudflare-one-client/configure/modes/)
and [known IPv6 DNS limitations](https://developers.cloudflare.com/cloudflare-one/team-and-resources/devices/cloudflare-one-client/troubleshooting/known-limitations/#ipv6-dns-resolution-in-traffic-only-mode).

## Goals

- One small executable with builds for common CPU architectures (`amd64`, `arm64`, and more where supported by Go).
- Detect the Linux distribution, architecture, init system, resolver manager, current resolver configuration, and IPv6 default-route state.
- Keep DNS configuration separate from VPN-panel configuration. V4Dns manages host-level DNS only; it does not configure Hiddify or any other application panel.
- Prefer native resolver managers over editing generated files.
- Never overwrite an unmanaged configuration file.
- Make changes idempotent and transactional, with backups, post-change verification, and guarded rollback.
- Default to preview-only behavior. Applying changes requires an explicit `--yes` flag.
- Avoid external runtime dependencies: the CLI is implemented with the Go standard library.

## Current capabilities

| Capability | Current status |
|---|---|
| `doctor` host inspection | Implemented |
| JSON diagnostics | Implemented (`doctor --json`) |
| DNS plan preview | Implemented for supported providers |
| Guided terminal setup | One command checks, previews and applies only after confirmation inside the server terminal |
| Direct IPv4/IPv6 DNS reachability probe | Implemented |
| Authenticated DNS-over-TLS and strict DNSSEC | Opt-in on systemd-resolved via `--secure` |
| Custom provider/private resolver lists | IPv4 or dual-stack; IPv6-only with systemd-resolved |
| `systemd-resolved` managed drop-in | Implemented; guarded backup, verification and rollback |
| systemd-resolved per-link DNS | Guided terminal setup supports a single unambiguous default-route link managed by networkd |
| NetworkManager profile provider | Implemented for exactly one active non-loopback Ethernet/Wi-Fi connection |
| NetworkManager DHCP DNS policy | Preserved; `ignore-auto-dns` and DNS priority are not modified |
| NetworkManager profile rollback | Implemented with conflict detection |
| resolvconf/openresolv provider | Detected; not yet modified |
| Static `/etc/resolv.conf` provider | Detected; not yet modified |
| Packaged installer | Selects the Linux binary and verifies its SHA-256 against the release manifest |
| Temporary browser setup | Loopback-only UI over SSH with one reviewed confirmation |

## Quick start (source)

Requirements: Go 1.22 or newer.

```bash
git clone https://github.com/dahraf/V4Dns.git
cd V4Dns
go test ./...
go run ./cmd/v4dns doctor
```

Build a local binary:

```bash
mkdir -p ./bin
go build -o ./bin/v4dns ./cmd/v4dns
./bin/v4dns doctor
```

For server installation, secure apply, recovery, and pinned source upgrades,
see the [Linux server runbook](docs/server-runbook.md).

## Guided terminal setup

Run inside an interactive terminal on a supported Linux server:

```bash
sudo v4dns setup
```

From a reviewed V4Dns source checkout, `bash scripts/setup.sh` builds the
binary and opens the same setup flow. It can download a checksum-verified,
temporary Go toolchain when a supported Go installation is absent.

The terminal shows the current DNS and network, the result of each
resolver probe, and the exact proposed drop-ins. Approval starts
backup, apply and runtime verification with progress messages. The
summary compares before and after and offers a live DNS test and
installation log. The main menu includes backup restoration and
advanced systemd settings. New setups default to Google and Cloudflare
with strict DoT and DNSSEC and IPv6 when reachable. Use `v4dns status`
for a read-only check or `--plain` for a text-only confirmation prompt.
See the [server runbook](docs/server-runbook.md).

### Browser setup over SSH

If the binary is installed, start a temporary browser session with one
command from your computer:

```bash
ssh -t -L 8765:127.0.0.1:8765 user@SERVER 'sudo v4dns setup --web'
```

Open the private URL printed by the command. V4Dns defaults to the tested
secure profile and offers advanced controls for the settings available on
your version of systemd. The browser reviews the exact drop-in before
the apply button becomes available. The session closes after 15 minutes
or when you choose to close it. See the [server runbook](docs/server-runbook.md).

## Commands

```text
v4dns setup [--ipv6 auto|on|off]
v4dns setup --review
v4dns setup --plain
v4dns setup --web [--port 8765]
v4dns status
v4dns doctor [--json]
v4dns plan [--ipv6 auto|on|off]
v4dns plan --connection UUID
v4dns apply [--ipv6 auto|on|off]
v4dns apply --yes [--ipv6 auto|on|off]
v4dns apply --connection UUID --yes [--ipv6 auto|on|off]
v4dns rollback
v4dns version
```

`apply` is preview-only unless `--yes` is explicitly supplied. The default profile uses Google and Cloudflare DNS. IPv6 resolvers are included only when a direct DNS query succeeds and an IPv6 default route is detected. `--ipv6 off` disables IPv6 resolver entries for systemd-resolved; for NetworkManager it leaves the existing IPv6 DNS property unchanged. `--ipv6 on` requires confirmed IPv6 DNS reachability.

### Strict DNS-over-TLS and DNSSEC

On a supported `systemd-resolved` host, preview and confirm explicitly:

```sh
v4dns plan --secure
sudo v4dns apply --secure --yes
```

This profile uses the Google and Cloudflare certificate names on TCP 853,
requires `DNSOverTLS=yes` and `DNSSEC=yes`, and does not fall back to plaintext.
For custom resolvers, supply `--dns-v4` or `--dns-v6` with
`'IP#certificate-hostname'` entries; every endpoint must present a trusted
certificate for its hostname. The check uses authenticated DNS-over-TLS
before writing, then asks the active system resolver to validate a signed
public record and reject a deliberately invalid DNSSEC record. Restricted
private resolvers that cannot resolve those two public test zones fail closed.
If verification fails, the previous managed settings are restored.

Without `--secure`, the generated drop-in has no DNS-over-TLS or DNSSEC
settings. Reapplying without the flag removes settings from an earlier
V4Dns secure apply, leaving other system policy sources in effect. The secure profile does not make changes to Netplan, DHCP,
Cloud-init or Hiddify. If another manager supplies per-link DNS, V4Dns
refuses the global apply rather than changing the interface.

### Datacenter-provided or private resolvers

Use the same explicit addresses for preview and apply. These are example
addresses; replace them with the DNS IPs documented by your own provider:

```sh
v4dns plan --dns-v4 192.0.2.53,192.0.2.54 --ipv6 off
sudo v4dns apply --dns-v4 192.0.2.53,192.0.2.54 --ipv6 off --yes
```

Add `--dns-v6` for dual-stack; a custom profile never injects Google or
Cloudflare addresses. For a systemd-resolved host with a usable IPv6 default
route and no IPv4 DNS, supply only `--dns-v6 <address>` (optionally with
`--ipv6 on`). NetworkManager still requires IPv4 and preserves the existing
DHCP-DNS policy; selecting a custom profile does not disable DHCP-provided DNS.
The managed systemd-resolved drop-in does not replace other administrator
configuration.

See the [compatibility matrix](docs/compatibility.md) before applying on an unfamiliar server.

## NetworkManager

The NetworkManager provider is intentionally conservative:

1. Run `v4dns doctor` and copy the active connection UUID.
2. Inspect the exact profile before applying:
   ```bash
   v4dns plan --connection YOUR-CONNECTION-UUID
   ```
3. Preview the changes, then explicitly apply:
   ```bash
   sudo v4dns apply --connection YOUR-CONNECTION-UUID --yes
   ```
4. Restore the previous DNS properties if needed:
   ```bash
   sudo v4dns rollback
   ```

The provider currently refuses to modify a host with multiple active non-loopback NetworkManager connections, a VPN connection, or a connection type other than Ethernet/Wi-Fi. Loopback-only entries are ignored. This avoids silently changing split-DNS or VPN resolver behavior. NetworkManager detection uses `nmcli general` where available, with systemd service detection as a fallback. It updates only the selected profile's `ipv4.dns` and, when IPv6 probes succeed, `ipv6.dns`. It does not change `ignore-auto-dns`, DNS priorities, search domains, addresses, gateways, routes, or the active connection itself.

When `ignore-auto-dns` is false, DNS servers supplied by DHCP may remain active alongside the manually configured resolvers. The tool reports this in the preview; it does not silently disable DHCP-provided DNS. The provider asks NetworkManager to reapply the active device. Reapply can trigger DHCP lease renewal even for DNS-only changes, so use a provider console when testing it remotely. If reapply or post-change DNS verification fails, it attempts to restore the previous DNS properties. It does not automatically reactivate the connection, because doing so can interrupt remote access.

NetworkManager documents `nmcli connection modify` for profile properties and `nmcli device reapply` for applying changes to an active device. Some settings cannot be reapplied while connected; V4Dns treats a failed reapply as a failure and attempts rollback rather than forcing a reconnect. See the [NetworkManager nmcli reference](https://networkmanager.pages.freedesktop.org/NetworkManager/NetworkManager/nmcli.html) and [connection DNS settings](https://networkmanager.pages.freedesktop.org/NetworkManager/NetworkManager/nm-settings-nmcli.html).

## systemd-resolved

The current `systemd-resolved` provider:

1. Requires root, an active `systemd-resolved` service, and an `/etc/resolv.conf` symlink pointing into `/systemd/resolve/`.
2. Refuses to run when NetworkManager is active, because per-connection DNS can take precedence over global resolver settings.
3. Inspects `resolvectl dns` and refuses to apply global DNS while any per-link DNS servers are active or cannot be inspected. This is intentional: systemd-resolved can send queries to global and suitable per-link DNS servers in parallel.
4. Writes only `/etc/systemd/resolved.conf.d/60-v4dns.conf`.
5. Refuses to overwrite that path if it exists and is not marked as V4Dns-managed.
6. Saves a timestamped backup and rollback state under `/var/lib/v4dns/`.
7. Restarts `systemd-resolved`, checks that the effective global DNS list matches the plan and that no per-link DNS appeared, then verifies a system DNS lookup. On failure it attempts automatic rollback without discarding the previous rollback record.
8. Checks that the managed file has not changed since V4Dns applied it before manual rollback.

For `systemd-resolved`, `DNS=` configures global DNS servers that are used alongside suitable per-link DNS servers. Other global `DNS=` entries can also be merged into the effective list. V4Dns leaves those administrator-managed files alone; an unexpected effective DNS list causes the change to be rolled back. `FallbackDNS=` is used only when no other DNS server information is known; it is **not** a conventional failover list that is automatically tried whenever a primary server stops responding. See the [official systemd resolved.conf documentation](https://www.freedesktop.org/software/systemd/man/latest/resolved.conf.html).

## Safety boundaries

V4Dns does **not** edit Netplan, Cloud-init, NetworkManager global configuration, `/etc/resolv.conf`, firewall rules, VPN configuration, or Hiddify panel settings. Unsupported or ambiguous resolver ownership results in a refusal to apply changes. Hosts with active per-link DNS need a dedicated network-manager provider or an administrator-reviewed change to the owning network configuration; V4Dns will not silently combine those resolvers with global DNS.

## Architecture

```text
CLI
 ├─ doctor / plan / apply / rollback
 ├─ Host detection (OS, architecture, init, resolver manager)
 ├─ Policy and DNS profiles
 └─ Providers
     ├─ systemd-resolved  [supported]
     ├─ NetworkManager    [constrained support]
     ├─ resolvconf        [planned]
     └─ static resolv.conf [planned, explicit opt-in only]
```

Provider selection is based on the active resolver stack, not only the distribution name. Two servers running the same Linux distribution can use different network managers and resolver configurations.

## Development

```bash
gofmt -w ./cmd ./internal
go test ./...
go vet ./...
GOOS=linux GOARCH=arm64 go build ./cmd/v4dns
```

See [Architecture](docs/architecture.md), [Safety model](docs/safety-model.md), and [Roadmap](docs/roadmap.md).

## License

No license has been selected yet. Until a license is added, standard copyright restrictions apply; do not assume the repository is open for reuse or redistribution.
