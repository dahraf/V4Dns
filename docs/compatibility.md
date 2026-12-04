# Linux host compatibility

V4Dns chooses by resolver ownership and the active network stack, not by
datacenter, VPS brand or Linux distribution name. A stock image, a provider
image and a custom install of the same distro can use different stacks.

| Host configuration | Current behavior | Verification |
| --- | --- | --- |
| Active systemd-resolved, standard generated symlink, no per-link DNS | Writes its own global drop-in; verifies the effective DNS list and a real lookup; guarded rollback | Ubuntu 24.04 GitHub-hosted VM with controlled IPv4 upstreams; IPv6 paths unit tested |
| systemd-resolved with DNS supplied per interface by DHCP, RA or a network manager | Reports per-link DNS and refuses global writes | Observed on the Ubuntu hosted runner before isolating its lease state |
| NetworkManager, one active Ethernet or Wi-Fi profile | Requires its UUID and a reachable IPv4 DNS; changes only manual DNS properties and preserves DHCP/DNS priority | Simulated command tests; real VM validation still pending |
| systemd-networkd, Netplan or Cloud-init owns per-link DNS | Diagnoses the stack; does not rewrite generated network files or reconfigure the link | Persistent provider is not implemented |
| resolvconf/openresolv, plain static file, generated container file or ambiguous owner | Diagnostics only; no automatic edits | Read-only and refusal paths covered with fixtures; no writable provider |
| Non-Linux hosts | Out of scope | — |

To validate a new datacenter, first save `v4dns doctor --json` and review
`v4dns plan` with the intended resolver addresses. A disposable instance with
a console should pass DNS apply, a controlled mismatch with automatic
recovery, manual rollback, and a reboot followed by the same checks. Repeat
with native DHCP DNS present; the global provider must refuse without writing.
Test IPv4-only, dual-stack and IPv6-only separately when the datacenter offers
them. The GitHub VM is intentionally not evidence of Hetzner, other provider
images, Debian, RPM distributions, NetworkManager, or IPv6-only VM behavior.
