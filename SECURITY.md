# Security policy

V4Dns changes the operating system's DNS on Linux servers and runs as root,
so security reports are welcome and handled privately.

## Reporting a vulnerability

Please do **not** open a public issue for a vulnerability. Use
[GitHub private vulnerability reporting](https://github.com/dahraf/V4Dns/security/advisories/new)
for this repository. Include the V4Dns version (`v4dns version`), the
distribution and DNS manager, the exact command or menu path, and what an
attacker could achieve.

You should receive an acknowledgement within 7 days. Fixes are released as a
new tagged version with checksums, and the advisory credits the reporter
unless you ask otherwise.

## Supported versions

Only the latest published release and `main` receive security fixes. V4Dns
is a preview; use it on servers you can reach through a provider console.

## Scope

In scope:

- Changes V4Dns makes outside its documented files, or a failed rollback
- Privilege or file-permission problems in the binary, backups or logs
- The installer (`install.sh`, the short install link) and release checksums
- The temporary browser setup (`v4dns setup --web`): it must stay
  loopback-only and require its one-time session token

Out of scope: DNS providers' own behaviour, and settings an administrator
applies by hand outside V4Dns.

## Hardening already in place

- Writes only its own drop-ins, after a backup, and verifies DNS live with
  automatic recovery
- Release binaries are built in GitHub Actions and verified against
  `SHA256SUMS` by the installer before installation
- The browser setup listens on 127.0.0.1 only, checks the Host header,
  requires a 256-bit bearer token and the matching Origin for changes
- Workflows run with read-only `contents` permission; pull requests from
  forks do not run the VM integration jobs
