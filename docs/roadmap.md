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
- [ ] Publish first tagged release with checksums and signed provenance

## Phase 2 — Resolver coverage

- [x] Detect NetworkManager through nmcli on non-systemd hosts
- [ ] Add systemd-networkd per-link DNS provider with persistent, reversible configuration
- [ ] Improve resolver-manager ownership detection and systemd-networkd diagnostics
- [ ] resolvconf/openresolv provider
- [ ] Explicit static `/etc/resolv.conf` provider with immutable-file checks
- [ ] Add safe support for multiple NetworkManager connections only after route and split-DNS modeling
- [ ] Support matrix validated on representative distributions

## Phase 3 — Distribution and operations

- [ ] One-line installer that downloads a pinned release and verifies checksums/signature
- [ ] Upgrade and uninstall commands
- [ ] Structured logs and machine-readable plan output
- [ ] Configurable resolver profiles and custom DNS endpoints
- [ ] Recovery mode and backup inspection

## Phase 4 — Optional interface

- [ ] Evaluate whether a local-only web UI materially improves administration
- [ ] Keep UI optional; retain CLI as the automation and recovery interface
