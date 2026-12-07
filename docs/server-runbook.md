# Linux server runbook

Use the same workflow on Hetzner, the Turkey server, and other providers.
The actual resolver stack and network policy determine whether the host
can use the managed systemd-resolved drop-in. First exercise the procedure
on a disposable server with provider console access.

## Install from a reviewed commit

On a Linux host with Go 1.22 or newer, build as an unprivileged user. Pin the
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
1.22. The build downloads checksum-pinned Go modules from the Go module
proxy. The compiler stays in temporary storage and the binary remains in
the checkout at `bin/v4dns` for future use and rollback.

The menu checks systemd-resolved ownership, competing DNS sources and
resolver reachability, then displays the exact drop-in. Use arrow keys
and Enter to choose an action. **Exit without applying** is the safe
default. Resolver settings, DoT, DNSSEC, IPv6 and the advanced options are
editable in the menu. A change runs a new review. The existing managed
settings are loaded when available, so you can also reopen the menu to
change a working setup. Applying requires selecting the reviewed
configuration and uses the same verification and rollback as the manual
apply command.

If a provider owns per-link DNS, the guided flow displays the conflicting
entries and withholds apply. The guided tool cannot assume a global
profile is safe on an unsupported or ambiguous resolver stack. Use
`v4dns doctor` for read-only inspection. For a minimal terminal or a
terminal that exposes only basic input, V4Dns uses the text-only prompt
automatically when the terminal type is absent or `dumb`. You can also
request it with `sudo v4dns setup --plain`.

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
