# Safety model

## Threats and failure modes

- A host uses a different resolver manager than expected.
- A generated or manually maintained file is overwritten.
- IPv6 is configured on a host without working IPv6 DNS connectivity.
- A resolver is reachable at the socket level but does not return a valid DNS response.
- The service/device reapply fails or the resulting system resolver cannot resolve names.
- An administrator changes the managed file or connection profile after V4Dns applies it.
- A NetworkManager host has multiple active connections with VPN or split-DNS behavior.

## Controls

- Read-only detection before provider selection.
- Inspect systemd-resolved per-link DNS and refuse global-only changes when link-specific resolvers are active or cannot be inspected.
- No mutation for unknown or unsupported resolver ownership.
- Direct DNS query probes rather than relying on an IP route or UDP dial alone.
- IPv6 resolver entries are omitted unless direct IPv6 DNS probes succeed.
- Explicit `--yes` required for mutation; default command behavior is preview-only.
- Dedicated systemd drop-in rather than rewriting the main configuration file.
- NetworkManager changes require an explicit active connection UUID and are limited to one active Ethernet/Wi-Fi profile.
- NetworkManager changes touch only manual DNS properties; DHCP DNS policy, priorities, search domains, addressing, and routes are preserved.
- A host-wide lock serializes confirmed applies and rollbacks across providers.
- Atomic file replacement or native NetworkManager profile mutation with a root-owned backup state.
- Post-change system resolver lookup.
- Automatic rollback after restart, reapply, or DNS verification failure where the provider can safely restore state.
- Manual rollback checks that current configuration still matches V4Dns-applied values before overwriting or removing it.

## Explicit non-goals

V4Dns does not alter Hiddify panel settings, VPN protocols, firewall rules, routing, Netplan, Cloud-init, NetworkManager global settings, or unrelated application configuration. Future providers must preserve this boundary unless a separate feature is explicitly designed and reviewed.

## Operational guidance

- Run `v4dns doctor` before any change.
- Review `v4dns plan` and the generated configuration.
- On NetworkManager hosts, identify the active connection UUID and inspect it with `v4dns plan --connection UUID`.
- Keep an out-of-band console or provider recovery path for remote server changes.
- Do not use an unverified `curl | sudo sh` installer.
- Do not force connection reactivation automatically on a remote server; a reactivation may interrupt SSH and VPN sessions.
