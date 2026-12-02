# V4Dns

**Safe, repeatable DNS configuration and verification for Linux servers.**

V4Dns is a small Go-based host utility designed to detect the active DNS stack, select a compatible configuration provider, validate resolver reachability, apply changes transactionally, and roll back when verification fails.

> **Development status:** early development. The first implementation supports read-only host inspection and a guarded `systemd-resolved` provider. NetworkManager, resolvconf/openresolv, and direct `resolv.conf` management are detected but intentionally not modified yet.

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
| DNS plan preview | Implemented for `systemd-resolved` |
| IPv4 DNS reachability probe | Implemented |
| IPv6 DNS reachability probe and automatic inclusion | Implemented in apply planning |
| `systemd-resolved` managed drop-in | Implemented; requires root and an active systemd-resolved symlink |
| Backup and guarded rollback | Implemented for the managed drop-in |
| NetworkManager provider | Detected; not yet modified |
| resolvconf/openresolv provider | Detected; not yet modified |
| Static `/etc/resolv.conf` provider | Detected; not yet modified |
| One-line installer and signed release verification | Planned; do not pipe an unverified installer into a root shell |
| Local graphical interface | Not planned for the initial release; CLI is the primary interface |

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

## Commands

```text
v4dns doctor [--json]
v4dns plan [--ipv6 auto|on|off]
v4dns apply [--ipv6 auto|on|off]
v4dns apply --yes [--ipv6 auto|on|off]
v4dns rollback
v4dns version
```

`apply` is preview-only unless `--yes` is explicitly supplied. The current provider uses Google and Cloudflare DNS over the host's normal resolver transport. IPv6 resolvers are included only when direct DNS probes succeed; `--ipv6 off` disables IPv6 resolver entries, while `--ipv6 on` requires confirmed IPv6 DNS reachability.

For `systemd-resolved`, `DNS=` configures global DNS servers that are used alongside suitable per-link DNS servers. `FallbackDNS=` is used only when no other DNS server information is known; it is **not** a conventional failover list that is automatically tried whenever a primary server stops responding. See the [official systemd resolved.conf documentation](https://www.freedesktop.org/software/systemd/man/latest/resolved.conf.html).

### Safety boundaries

The current `systemd-resolved` provider:

1. Requires root, an active `systemd-resolved` service, and an `/etc/resolv.conf` symlink pointing into `/systemd/resolve/`.
2. Refuses to run when NetworkManager is active, because per-connection DNS can take precedence over global resolver settings.
3. Writes only `/etc/systemd/resolved.conf.d/60-v4dns.conf`.
4. Refuses to overwrite that path if it exists and is not marked as V4Dns-managed.
5. Saves a timestamped backup and rollback state under `/var/lib/v4dns/`.
6. Restarts `systemd-resolved`, verifies a system DNS lookup, and attempts automatic rollback if verification fails.
7. Checks that the managed file has not changed since apply before a manual rollback can overwrite or remove it.

V4Dns does **not** edit Netplan, Cloud-init, NetworkManager profiles, `/etc/resolv.conf`, firewall rules, VPN configuration, or Hiddify panel settings.

## Architecture

```text
CLI
 ├─ doctor / plan / apply / rollback
 ├─ Host detection (OS, architecture, init, resolver manager)
 ├─ Policy and DNS profiles
 └─ Provider interface (incremental implementation)
     ├─ systemd-resolved  [current]
     ├─ NetworkManager    [planned]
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
