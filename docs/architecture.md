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
  -> backup + atomic write
  -> native service reload/restart
  -> system resolver verification
  -> success OR guarded rollback
```

## Provider model

Each provider should expose equivalent operations:

- `Detect`: determine whether it owns the effective resolver path.
- `Plan`: produce a deterministic change plan without mutation.
- `Apply`: validate preconditions, back up owned state, apply atomically, and verify.
- `Rollback`: restore only when the current state still matches the state V4Dns applied.
- `Status`: report effective and configured resolver state separately where possible.

The initial implementation contains the `systemd-resolved` provider. NetworkManager, resolvconf/openresolv, and static-file providers must be added independently and covered by fixture-based tests before being enabled.

## Portability

The CLI is pure Go and can be cross-compiled for supported operating-system/CPU combinations. DNS provider behavior is currently Linux-specific. CPU portability does not imply that every operating system or resolver manager is supported.

## Graphical interface decision

The first release is CLI-first. A mandatory GUI would increase the runtime footprint, introduce a local web-server attack surface, and complicate remote/headless server installation. If a GUI is later justified, it should be an optional local-only interface bound to loopback, with no public listener and no independent privileged API. The CLI remains the source of truth.
