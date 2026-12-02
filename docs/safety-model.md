# Safety model

## Threats and failure modes

- A host uses a different resolver manager than expected.
- A generated or manually maintained file is overwritten.
- IPv6 is configured on a host without working IPv6 DNS connectivity.
- A resolver is reachable at the socket level but does not return a valid DNS response.
- The service restart fails or the resulting system resolver cannot resolve names.
- An administrator changes the managed file after V4Dns applies it.

## Controls

- Read-only detection before provider selection.
- No mutation for unknown or unsupported resolver ownership.
- Direct DNS query probes rather than relying on an IP route or UDP dial alone.
- IPv6 resolver entries are omitted unless direct IPv6 DNS probes succeed.
- Explicit `--yes` required for mutation; default command behavior is preview-only.
- Dedicated drop-in rather than rewriting the main configuration file.
- Existing unmanaged drop-ins are never overwritten.
- Atomic file replacement and timestamped backup.
- Post-restart system resolver lookup.
- Automatic rollback after restart or DNS verification failure.
- Manual rollback checks the current file hash before restoring, preventing silent overwrite of later edits.

## Explicit non-goals

V4Dns does not alter Hiddify panel settings, VPN protocols, firewall rules, routing, Netplan, Cloud-init, or unrelated application configuration. Future providers must preserve this boundary unless a separate feature is explicitly designed and reviewed.

## Operational guidance

- Run `v4dns doctor` before any change.
- Review `v4dns plan` and the generated configuration.
- Keep an out-of-band console or provider recovery path for remote server changes.
- Do not use an unverified `curl | sudo sh` installer. Release installation must verify artifact integrity before installing a privileged binary.
