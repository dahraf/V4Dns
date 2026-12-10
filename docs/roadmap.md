# Roadmap

## Phase 1 — Safe core

- [x] Go CLI and cross-compile-friendly layout
- [x] Read-only host and resolver detection
- [x] DNS profiles and configuration preview
- [x] Direct IPv4/IPv6 DNS probes
- [x] Guarded systemd-resolved provider
- [x] Detect per-link DNS and block conflicting global-only changes
- [x] Backups, verification, automatic/manual rollback
- [x] Constrained NetworkManager provider for a single active non-loopback Ethernet/Wi-Fi profile
- [x] NetworkManager state backup and guarded rollback
- [x] Verify systemd-resolved apply and rollback on amd64 and arm64 Ubuntu VMs, including an IPv6-only upstream profile
- [x] Verify NetworkManager with DHCPv4 and systemd-resolved on an Ubuntu VM
- [ ] Verify writes on Debian and provider images, including an IPv6-only host
- [x] Publish first tagged release with SHA-256 checksums ([v0.1.0 preview](https://github.com/dahraf/V4Dns/releases/tag/v0.1.0), 2026-12-07)
- [ ] Add signed build provenance to releases

## Phase 2 — Resolver coverage

- [x] Detect NetworkManager through nmcli on non-systemd hosts
- [x] Add a reversible systemd-networkd DNS-only override for one supported default-route link (live-tested on Hetzner Ubuntu 26.04)
- [x] Confirm reboot and DHCP-renewal persistence of the networkd override ([#2](https://github.com/dahraf/V4Dns/pull/2), live Hetzner test)
- [ ] Improve resolver-manager ownership detection and systemd-networkd diagnostics
- [ ] resolvconf/openresolv provider
- [ ] Explicit static `/etc/resolv.conf` provider with immutable-file checks
- [ ] Add safe support for multiple NetworkManager connections only after route and split-DNS modeling
- [ ] Support matrix validated on representative distributions

## Phase 3 — Distribution and operations

- [x] One-line installer that downloads the latest release and verifies its SHA-256 checksums (`bash <(curl -fsSL https://github.com/dahraf/V4Dns/releases/latest/download/install.sh)`)
- [ ] Verify a release signature in the installer once releases are signed
- [ ] Upgrade and uninstall commands
- [ ] Structured logs and machine-readable plan output (`status --json` exists; plan output does not)
- [x] Custom DNS endpoints on the command line (`--dns-v4`, `--dns-v6`)
- [x] Choose Google, Cloudflare, both or custom resolvers from the terminal menu ([#2](https://github.com/dahraf/V4Dns/pull/2))
- [x] Responsive terminal review dashboard ([#3](https://github.com/dahraf/V4Dns/pull/3))
- [x] Full-screen terminal UI with live progress, resolver latency and backup list
- [x] Publish a release that includes the terminal presets and full-screen UI ([v0.2.0 preview](https://github.com/dahraf/V4Dns/releases/tag/v0.2.0), 2026-12-10)
- [ ] Recovery mode and backup inspection

## Phase 4 — Optional interface

- [ ] Evaluate whether a local-only web UI materially improves administration
- [ ] Keep UI optional; retain CLI as the automation and recovery interface
