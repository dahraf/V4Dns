# Roadmap

## Phase 1 — Safe core (in progress)

- [x] Go CLI and cross-compile-friendly layout
- [x] Read-only host and resolver detection
- [x] DNS profiles and configuration preview
- [x] Direct IPv4/IPv6 resolver probes
- [x] Guarded systemd-resolved provider
- [x] Backups, verification, automatic/manual rollback
- [ ] Run integration verification on clean Ubuntu and Debian VMs
- [ ] Publish first tagged release with checksums and signed provenance

## Phase 2 — Resolver coverage

- [ ] NetworkManager provider with per-connection ownership detection
- [ ] resolvconf/openresolv provider
- [ ] Explicit static `/etc/resolv.conf` provider with immutable-file checks
- [ ] Additional init/service-manager support where required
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
