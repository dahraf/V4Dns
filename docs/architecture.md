# Architecture

## Design principles

1. **Detect before selecting a provider.** Distribution names are not reliable proxies for the active DNS manager.
2. **Use native configuration interfaces.** Do not edit generated files when a manager owns them.
3. **Fail closed.** Unknown or conflicting resolver ownership means no mutation.
4. **Separate planning from mutation.** `doctor` and `plan` are read-only; `apply` requires explicit confirmation.
5. **Make every mutation reversible.** Preserve previous state and verify the resulting resolver behavior.
6. **Keep the core portable.** Use Go's standard library where practical; isolate OS-specific operations behind provider packages.

## Execution flow

```text
CLI input
  -> host detection
  -> resolver ownership decision
  -> profile selection
  -> direct resolver reachability probes
  -> preview
  -> explicit confirmation
  -> provider preflight
  -> backup + atomic or native-manager update
  -> native device/service reconfiguration
  -> system resolver verification
  -> success OR guarded rollback
```

## Providers

### systemd-resolved

- Uses a dedicated drop-in under `/etc/systemd/resolved.conf.d/`.
- Requires a verified systemd-resolved symlink for `/etc/resolv.conf`.
- Refuses to write when NetworkManager is active.
- Inspects `resolvectl dns` and refuses global-only changes while per-link DNS is active or cannot be inspected; global and per-link DNS servers may be queried in parallel.
- Backs up the previous V4Dns-owned drop-in, restarts the resolver, verifies DNS, and supports guarded rollback.

### NetworkManager

- Uses `nmcli`; never edits keyfiles or NetworkManager global configuration directly.
- Requires an explicit active connection UUID.
- Initial support is limited to exactly one active non-loopback Ethernet or Wi-Fi profile. Loopback entries are ignored; multiple other active profiles are rejected to avoid changing VPN and split-DNS behavior without a complete route/DNS model. NetworkManager is detected through `nmcli general` where available, including hosts that do not use systemd.
- Changes only `ipv4.dns` and, when requested and reachable, `ipv6.dns`.
- Preserves DHCP DNS policy, DNS priorities, search domains, addressing, gateways, and routes.
- Calls `nmcli device reapply`; it does not force connection reactivation. A failed reapply or system DNS verification triggers a guarded restore attempt.
- Stores the previous DNS properties in a root-owned state file and refuses rollback if an administrator has changed the profile since V4Dns applied it.

### Planned providers

- resolvconf/openresolv: use native resolver update semantics and verify the owning network hook.
- Static `resolv.conf`: explicit opt-in only, with manager ownership checks and immutable-file detection.

## Provider contract

Each provider should expose equivalent operations:

- `Detect`: determine whether it owns the effective resolver path.
- `Inspect`: report current settings and ownership boundaries without mutation.
- `Plan`: produce a deterministic change plan without mutation.
- `Apply`: validate preconditions, back up owned state, apply atomically/native-manager, and verify.
- `Rollback`: restore only when current state still matches what V4Dns applied.
- `Status`: report effective and configured resolver state separately where possible.

## Portability

The CLI is pure Go and can be cross-compiled for supported operating-system/CPU combinations. Provider behavior is currently Linux-specific. CPU portability does not imply that every operating system or resolver manager is supported.

## Graphical interface decision

The first release is CLI-first. A mandatory GUI would increase the runtime footprint, introduce a local web-server attack surface, and complicate remote/headless server installation. If a GUI is later justified, it should be an optional local-only interface bound to loopback, with no public listener and no independent privileged API. The CLI remains the source of truth.
