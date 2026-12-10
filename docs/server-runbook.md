# Linux server runbook

Use the same workflow on Hetzner, the Turkey server, and other providers.
The actual resolver stack and network policy determine whether the host
can use the managed systemd-resolved drop-in. First exercise the procedure
on a disposable server with provider console access.

## Install a packaged release

Run this in Bash on an interactive Linux server with curl and root or
sudo access. The link downloads the installer of the latest release from
GitHub over HTTPS and opens the menu. DNS changes require
selecting **Install** and approving the preview.

```bash
bash <(curl -fsSL https://github.com/dahraf/V4Dns/releases/latest/download/install.sh)
```

To pin a specific version, run the following from a writable directory.

```sh
curl -fsSLo v4dns-install.sh https://github.com/dahraf/V4Dns/releases/download/v0.2.0/install.sh && V4DNS_VERSION=v0.2.0 bash v4dns-install.sh
```

The launcher selects the Linux executable for this CPU and checks its
SHA-256 against the release manifest over HTTPS before installation. It
stages the replacement binary beside `/usr/local/bin/v4dns` and renames it
atomically. For upgrades, use the matching versioned download URL and
`V4DNS_VERSION=vX.Y.Z` from the target release. Upgrading the binary preserves the DNS backup store.
The DNS review still requires an explicit confirmation.

Maintainers can prepare the assets without publishing a release by running
`bash scripts/package.sh vX.Y.Z`. Releases are published by the manual
**Release** workflow from the current `main` commit: it tests, packages,
creates the tagged prerelease with all binaries, `SHA256SUMS` and
`install.sh`, then installs it from the public URL on amd64 and arm64 and
opens and closes the menu without applying DNS. Only after that check
passes does it mark the release as Latest, which moves the one-line install
link to it. The manual **Mark latest release** workflow does the same for an
existing release.
For a review build before publication, use the source path below.

## Install from a reviewed commit

On a Linux host with Go 1.24.2 or newer, build as an unprivileged user. Pin the
checkout to the reviewed commit before running these commands.

```sh
go test ./...
mkdir -p bin
revision=$(git rev-parse --verify HEAD)
CGO_ENABLED=0 go build -trimpath -ldflags "-X main.commit=$revision" -o bin/v4dns ./cmd/v4dns
./bin/v4dns version
./bin/v4dns doctor
```

For cross-builds, set `GOOS=linux` and `GOARCH` to the target architecture
(`amd64`, `arm64`, `arm`, or `386`) on the build command. The target needs
the native resolver commands for its provider and a trusted CA store for
authenticated DoT. It can run the packaged binary without Go.

For a first install, stage and rename the binary on the same filesystem.

```sh
sudo install -m 0755 bin/v4dns /usr/local/bin/v4dns.new
sudo mv -fT /usr/local/bin/v4dns.new /usr/local/bin/v4dns
/usr/local/bin/v4dns version
```

## Set up DNS in the server terminal

With an installed binary, run this inside an interactive shell on the server:

```sh
sudo v4dns setup
```

From a reviewed V4Dns source checkout, run this instead:

```sh
bash scripts/setup.sh
```

The launcher identifies V4Dns and shows the destination before building
the binary and opening the terminal menu in the same shell. On amd64, arm64, ARMv6/v7 and 386 Linux it can fetch a pinned Go
toolchain and verify its SHA-256 checksum when Go is absent or older than
1.24.2. The build downloads checksum-pinned Go modules from the Go module
proxy. The compiler stays in temporary storage and the binary remains in
the checkout at `bin/v4dns` for future use and rollback.

The source and packaged launchers open the main menu when run without
arguments. Choose **Install / review DNS configuration**, then select
Google, Cloudflare, both, custom DNS, or the current resolver addresses.
The selection sets the primary resolver addresses. IPv6, security and
fallback policies stay as configured. Run `v4dns setup --review` to
review the current selection directly.
To return to the menu from an existing
installation, use `sudo v4dns` from an interactive terminal. For a
read-only report, run `v4dns status`.

The menu includes:

- **Install / review DNS configuration** checks resolver ownership,
  reachability and policy. The review shows current and proposed DNS side
  by side on wide terminals and in one column on narrow terminals.
  Press `d` for the exact drop-ins, resolver probes and backup path.
  Press `Tab` to move between controls and the menu. **Back** is selected
  by default.
- **Backups and restore** lists the time, ID and targeted files for each
  install backup. Restore the latest active backup first. You can then
  restore earlier active backups in order. A restore refuses to overwrite
  administrator changes made after installation.
- **Advanced settings** changes the DNS servers, DoT, DNSSEC, IPv6 and
  supported resolved.conf options before reviewing the installation.
- **DNS status and live test** reads the active resolver and runs an
  uncached lookup.

Before approval, the terminal shows the effective DNS, resolver
ownership, link addresses, default routes and a baseline lookup.
Candidate resolvers show their protocol and individual probe outcomes.
An IPv6 DNS probe uses IPv6 transport. It is separate from looking
up an AAAA record. With IPv6 set to Auto, candidates without a usable
default route or a successful DNS probe are omitted. Required IPv6
blocks the install if it cannot be verified.

After approval, the terminal logs the saved backup path before any DNS
write, then shows reload and verification progress. The final screen
compares the old and live DNS and security policy. The Backups menu
remains available from the main menu for restoration.

Before writing any drop-in, V4Dns saves the previous contents and modes
of the targeted files, the resolv.conf link and DNS data, effective DNS
diagnostics and resolved policy. On a networkd installation the backup
also captures the active network file, assigned addresses and default
routes for comparison. Backups are root-only under
`/var/lib/v4dns/installs/<id>/backup.json`. This is a DNS backup.

On a supported networkd server with one DNS-supplying default-route link
and an exact name match in the network configuration, the reviewed plan
can add a separate DNS-only networkd drop-in. It clears link DNS and
disables DNS received from DHCP and router advertisements so the global
profile can take effect. Install checks the interface addresses and
default routes after reload. Keep console access available during
installation on a remote server because networkd can reconfigure the
link briefly. Existing route domains, multiple DNS-supplying links,
conflicting files and ambiguous ownership require manual review.

Failed verification triggers automatic restoration. A temporary systemd
timer also retries a pending operation if the terminal process exits
unexpectedly during the current boot. If the machine reboots with a
pending operation, use **Backups and restore** or `v4dns rollback` to
resume recovery. From a source checkout, run `sudo ./bin/v4dns rollback`
or reopen `sudo ./bin/v4dns setup` to use the Backups menu. Keep the
launcher-built binary until you have finished validating DNS.

The networkd workflow requires `networkctl cat` (systemd 254 or newer)
to inspect the active link configuration. For a minimal terminal or
explicit text-only workflow, `v4dns setup --plain` retains the basic
resolved-only confirmation.

## Use the temporary browser panel

From your own computer, open the SSH session and forward the local port
to the server's loopback listener:

```sh
ssh -t -L 8765:127.0.0.1:8765 user@SERVER 'sudo v4dns setup --web'
```

From a reviewed source checkout on the server, the equivalent command is
`bash scripts/setup.sh --web` inside that same SSH tunnel. Replace the port
in both the forwarding rule and `--port` if 8765 is already in use.

Open the full `http://127.0.0.1:8765/#…` URL printed in the terminal.
The listener is available only on the server loopback interface. The
session token is required for API access, and the panel stops after 15
minutes, when you close the session in the panel, or when the process
receives an interrupt.

New setups preselect Google and Cloudflare, automatic IPv6, strict DoT
and strict DNSSEC. The advanced section includes fallback DNS, domain
routing, LLMNR, mDNS, cache, the stub listeners, hosts-file lookups,
single-label lookups, stale retention and record-type filtering.
The default option leaves that setting to systemd or the host's other
administrator-managed configuration. Support is checked against the
installed systemd version. Additional listeners accept loopback addresses
and explicit ports of 1024 or higher. Turning off primary UDP is blocked
when the host's resolv.conf points to the stub.

The panel checks the initial profile automatically and shows the exact
drop-in for confirmation. After editing options, click **Review** again.
Any change to the form invalidates the displayed review. The
server also rejects a stale review when the managed file or resolver
ownership has changed. Applying updates only the V4Dns drop-in. Existing
per-link DNS on stock Hetzner images still blocks apply until the
administrator resolves that ownership conflict. See the
[systemd configuration reference](https://www.freedesktop.org/software/systemd/man/latest/resolved.conf.html).

## Preview and apply the secure profile manually

```sh
v4dns doctor --json
v4dns plan --secure
v4dns apply --secure --dry-run
```

The dry run prints the drop-in. With `--ipv6 auto`, IPv6 appears as a
candidate and is included at apply time only when a default route and the
required probes succeed. Use `--ipv6 off` for IPv4 only or `--ipv6 on` to
require IPv6. Carry the same flags into the final command.

Confirm that `doctor` reports systemd-resolved ownership, and that
`plan` reports no per-link DNS. When it shows per-link DNS, inspect
`resolvectl dns` and, on networkd hosts, `networkctl status <interface>`.
Any decision to change the link's DHCP or static DNS policy belongs to
the administrator of that host.

If you previously configured DNS in `/etc/systemd/resolved.conf` by hand,
inspect the existing configuration and snippets before adopting V4Dns.

```sh
systemd-analyze cat-config systemd/resolved.conf
resolvectl dns
```

Global DNS lists can merge. If the effective resolvers or security policy
differ from the requested configuration, V4Dns attempts rollback. Keep a
copy of any previous manual configuration if you decide to migrate it
out of the main file during a separate maintenance step.

Once reviewed, apply and inspect the active result.

```sh
sudo v4dns apply --secure --yes
v4dns doctor
resolvectl query example.com
```

The secure profile requires authenticated TCP/853 reachability and strict
DNSSEC validation. If the provider blocks DoT or a private resolver cannot
answer the DNSSEC test queries, the secure configuration fails closed.
Keep the provider console available while applying. Repeat the diagnostics
after reboot to check persistence on a new server image.

## Roll back DNS or upgrade the tool

For DNS recovery, use `sudo v4dns rollback`. This restores the configuration
immediately preceding the last changed apply. A repeated identical apply
preserves the rollback point. Existing manual changes to the managed file
or profile may cause rollback to refuse. Keep `/var/lib/v4dns/` and inspect
the error before taking further recovery action. If restarting
systemd-resolved fails after the file has been restored, resolve the service
issue and retry rollback. Check `systemctl status systemd-resolved` and
`journalctl -u systemd-resolved -b` from the provider console when needed.

To upgrade the program, build and test another reviewed commit, then save
the installed executable before staging its replacement. Coordinate the
upgrade with other administrators so no DNS transaction is in progress.

```sh
sudo install -m 0755 /usr/local/bin/v4dns /usr/local/bin/v4dns.previous
sudo install -m 0755 bin/v4dns /usr/local/bin/v4dns.new
sudo mv -fT /usr/local/bin/v4dns.new /usr/local/bin/v4dns
/usr/local/bin/v4dns version
/usr/local/bin/v4dns doctor
```

Replacing the executable leaves DNS configuration and rollback state in
place. If the new executable fails its smoke checks, stage
`v4dns.previous` as `v4dns.new` and rename it over `v4dns` using the same
install sequence. Use a binary compatible with the on-disk state for
DNS rollback. Retain the previous binary and backups until the new version
has passed your host checks.
