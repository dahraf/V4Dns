# Linux host compatibility

V4Dns chooses by resolver ownership and the active network stack, not by
datacenter, VPS brand or Linux distribution name. A stock image, a provider
image and a custom install of the same distro can use different stacks.

| Host configuration | Current behavior | Verification |
| --- | --- | --- |
| Active systemd-resolved, standard generated symlink, no per-link DNS | Writes its own global drop-in; verifies the effective DNS list and a real lookup; guarded rollback | Ubuntu 24.04 amd64 and arm64 hosted VMs with controlled IPv4 and IPv6-only upstream profiles |
| Hetzner Cloud Helsinki, stock Ubuntu 26.04.1 amd64 | The terminal review can add a DNS-only override for the stock networkd link and apply the global profile | Live dual-stack DoT and DNSSEC, terminal backup and restore, and restoration of provider DNS. A later Hetzner test verified the managed override across reboot and DHCP renewal. |
| systemd-resolved with multiple or ambiguous per-link DNS sources | Reports the link DNS and blocks automatic changes | Native networkd fixture with DHCPv4 and static DNS on Ubuntu 24.04 |
| NetworkManager, one active Ethernet or Wi-Fi profile | Requires its UUID and a reachable IPv4 DNS; changes only manual DNS properties and preserves DHCP/DNS priority | Ubuntu 24.04 amd64 hosted VM, Ethernet DHCP fixture with systemd-resolved integration |
| systemd-networkd owns per-link DNS on one supported default-route link | Terminal setup can add a separate networkd drop-in and verify addresses and default routes after reload | Tested on stock Hetzner Helsinki; generated network files remain intact |
| resolvconf/openresolv, plain static file, generated container file or ambiguous owner | Diagnostics only; no automatic edits | Read-only and refusal paths covered with fixtures; no writable provider |
| Non-Linux hosts | Out of scope | — |

To validate a new datacenter, first save `v4dns doctor --json` and review
`v4dns plan` with the intended resolver addresses. A disposable instance with
a console should pass DNS apply, a controlled mismatch with automatic
recovery, manual rollback, and a reboot followed by the same checks. Repeat
with native DHCP DNS present; the global provider must refuse without writing.
Test IPv4-only, dual-stack and IPv6-only separately when the datacenter offers
them. The IPv6-only upstream test exercises DNS over IPv6 end to end on a
dedicated link. It does not remove IPv4 from the VM or validate an
IPv6-only provider image. The NetworkManager test covers one Ethernet
profile with DHCPv4 and the systemd-resolved DNS backend. Other
NetworkManager DNS backends, Wi-Fi, and other provider images remain
unverified for writes.

See the [hosted resolver tests](https://github.com/dahraf/V4Dns/actions/runs/47822969741).

The [Hetzner runner test](https://github.com/dahraf/V4Dns/actions/runs/47838932380)
used a disposable VPS and a temporary networkd drop-in to suppress both
DHCPv4 and static per-link DNS for the test. The later guided installer
test used V4Dns to create and restore its own networkd override.

The [Google profile reboot test](https://github.com/dahraf/V4Dns/actions/runs/48079450685)
selected Google from the terminal menu on a disposable Hetzner VPS.
It verified the IPv4 and IPv6 resolvers, DoT, and DNSSEC before reboot,
after a new kernel boot, and after DHCP renewal. Menu restore returned
the original DNS, interface addresses and default routes.
