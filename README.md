# V4Dns

[English](#v4dns) · [فارسی](#fa)

**Safe, repeatable DNS configuration and verification for Linux servers.**

V4Dns is a small Go-based host utility designed to detect the active DNS stack, select a compatible configuration provider, validate resolver reachability, apply changes transactionally, and roll back when verification fails.

> **Development status:** early development. Writable providers are available for `systemd-resolved` and a deliberately constrained NetworkManager mode. `resolvconf/openresolv` and direct `resolv.conf` management are detected but not modified.

## First preview

The first preview targets **Linux on `amd64` and `arm64`** with an active
`systemd-resolved` host resolver. The packaged installer selects the
matching executable, verifies its SHA-256 against the release manifest,
and opens the terminal menu. The menu shows the current DNS and proposed
changes, asks for confirmation, saves a backup, verifies the active DNS
after applying, and supports restoring the previous configuration.
A new guided setup uses authenticated DNS-over-TLS and strict DNSSEC by
default. IPv6 resolvers are included when reachability checks pass.

| Environment | Verified behavior |
| --- | --- |
| Ubuntu 24.04 GitHub-hosted VMs, `amd64` and `arm64` | Packaged installer with test assets, terminal menu, authenticated DoT, strict DNSSEC, resolver checks, and rollback |
| Hetzner Helsinki, Ubuntu 26.04.1 LTS, `amd64` | Earlier guided build with Google and Cloudflare over IPv4 and IPv6, effective DoT and DNSSEC, and terminal restore of provider DNS |
| Other CPU architectures | Some binaries can be built, but this preview targets the two architectures tested end to end |

The first public release is pending. See the [server runbook](docs/server-runbook.md)
for the current source path and [Linux compatibility](docs/compatibility.md)
for provider-specific constraints and test details.

### Which applications use these settings?

Host applications that use the system resolver follow its effective DNS
configuration. Applications, containers, and VPN clients can choose a
different resolver, including their own DoH or DNS proxy. If [Cloudflare WARP is running in a mode that manages DNS](https://developers.cloudflare.com/cloudflare-one/team-and-resources/devices/cloudflare-one-client/configure/modes/), queries handled by WARP do not use the system DNS configured by V4Dns.

## Goals

- One small executable with builds for common CPU architectures (`amd64`, `arm64`, and more where supported by Go).
- Detect the Linux distribution, architecture, init system, resolver manager, current resolver configuration, and IPv6 default-route state.
- Keep DNS configuration separate from VPN-panel configuration. V4Dns manages host-level DNS only; it does not configure Hiddify or any other application panel.
- Prefer native resolver managers over editing generated files.
- Never overwrite an unmanaged configuration file.
- Make changes idempotent and transactional, with backups, post-change verification, and guarded rollback.
- Default to preview-only behavior. Applying changes requires an explicit `--yes` flag.
- Avoid external runtime dependencies: the CLI is implemented with the Go standard library.

## Current capabilities

| Capability | Current status |
|---|---|
| `doctor` host inspection | Implemented |
| JSON diagnostics | Implemented (`doctor --json`) |
| DNS plan preview | Implemented for supported providers |
| Guided terminal setup | One command checks, previews and applies only after confirmation inside the server terminal |
| Direct IPv4/IPv6 DNS reachability probe | Implemented |
| Authenticated DNS-over-TLS and strict DNSSEC | Opt-in on systemd-resolved via `--secure` |
| Custom provider/private resolver lists | IPv4 or dual-stack; IPv6-only with systemd-resolved |
| `systemd-resolved` managed drop-in | Implemented; guarded backup, verification and rollback |
| systemd-resolved per-link DNS | Guided terminal setup supports a single unambiguous default-route link managed by networkd |
| NetworkManager profile provider | Implemented for exactly one active non-loopback Ethernet/Wi-Fi connection |
| NetworkManager DHCP DNS policy | Preserved; `ignore-auto-dns` and DNS priority are not modified |
| NetworkManager profile rollback | Implemented with conflict detection |
| resolvconf/openresolv provider | Detected; not yet modified |
| Static `/etc/resolv.conf` provider | Detected; not yet modified |
| Packaged installer | Selects the Linux binary and verifies its SHA-256 against the release manifest |
| Temporary browser setup | Loopback-only UI over SSH with one reviewed confirmation |

## Quick start (source)

Requirements: Go 1.22 or newer.

```bash
git clone https://github.com/dahraf/V4Dns.git
cd V4Dns
go test ./...
go run ./cmd/v4dns doctor
```

Build a local binary:

```bash
mkdir -p ./bin
go build -o ./bin/v4dns ./cmd/v4dns
./bin/v4dns doctor
```

For server installation, secure apply, recovery, and pinned source upgrades,
see the [Linux server runbook](docs/server-runbook.md).

## Guided terminal setup

Run inside an interactive terminal on a supported Linux server:

```bash
sudo v4dns setup
```

From a reviewed V4Dns source checkout, `bash scripts/setup.sh` builds the
binary and opens the same setup flow. It can download a checksum-verified,
temporary Go toolchain when a supported Go installation is absent.

The terminal shows the current DNS and network, the result of each
resolver probe, and the exact proposed drop-ins. Approval starts
backup, apply and runtime verification with progress messages. The
summary compares before and after and offers a live DNS test and
installation log. The main menu includes backup restoration and
advanced systemd settings. New setups default to Google and Cloudflare
with strict DoT and DNSSEC and IPv6 when reachable. Use `v4dns status`
for a read-only check or `--plain` for a text-only confirmation prompt.
See the [server runbook](docs/server-runbook.md).

### Which DNS servers will be set?

Downloading the launcher does not run it. Running the launcher installs or builds the binary and opens the menu. It does not change DNS. Choose **Install / review DNS configuration** to run the checks and review the exact configuration. Only your approval starts the backup and apply.

| Resolver | IPv4 | IPv6 (Auto includes it only when usable) |
| --- | --- | --- |
| Google | `8.8.8.8#dns.google` | `2001:4860:4860::8888#dns.google` |
| Cloudflare | `1.1.1.1#one.one.one.one` | `2606:4700:4700::1111#one.one.one.one` |

A fresh guided setup on systemd-resolved proposes both providers, with Google listed first in each family. That order is not a permanent primary/backup assignment: systemd-resolved can switch servers in response to failures. Strict DoT and DNSSEC are on by default. In IPv6 Auto mode, a usable IPv6 default route and a successful DNS probe over IPv6 are required; an AAAA answer alone is not enough.

To choose, go to **Advanced settings → Edit resolvers, DoT, DNSSEC and IPv6**. Edit the comma-separated **IPv4 resolvers** and **IPv6 resolvers** lists to keep one provider, reorder both, or set your own resolvers. Keep the matching `#certificate-hostname` on each address when using strict DoT. Return to the main menu and review again. The preview, not the table above, is what you approve.

### What changes on the server? Why not edit Netplan?

In a manual setup, you might edit Netplan to remove static DNS or stop accepting DNS from DHCP, then configure the system resolver. Guided V4Dns setup achieves that DNS result on supported hosts at a different layer: it leaves the Netplan YAML and the main `resolved.conf` untouched.

If you manage the host by hand and own its Netplan configuration, keeping the link's DNS policy in Netplan is simpler. Removing static DNS alone does not stop DHCP from supplying DNS; turn off acceptance of DHCP-provided DNS, not DHCP itself. V4Dns uses a separate drop-in so it can preview and restore its own changes without rewriting your configuration. That adds a layer: review the setup again if the link or network manager changes.

1. **Inspect first.** V4Dns identifies the active DNS manager and reads the effective global and per-link DNS settings, policy, addresses and routes. It probes the proposed resolvers directly, including certificate-validated TLS on TCP 853 in strict mode.
2. **Preview, confirm, then back up.** If the guided terminal finds a supported, unambiguous single default-route link managed by `systemd-networkd`, the preview can include a separate DNS-only networkd drop-in. That drop-in clears link-level DNS and stops taking DNS from DHCP or router advertisements without turning off DHCP or editing the link's addressing or routes. If the link configuration is ambiguous or conflicts, V4Dns refuses to apply. The browser and plain/manual resolved flows do not make that link change.
3. **Apply and verify.** After approval and backup, V4Dns writes `/etc/systemd/resolved.conf.d/60-v4dns.conf` with the reviewed resolvers and policy. In strict mode it checks the effective DoT and DNSSEC policy, verifies a signed DNS answer and rejection of an invalid signature, and checks that link addresses and default routes have not changed when the networkd override is used. If verification fails, it attempts to restore the previous settings.

**Which files does V4Dns manage?** On the guided systemd-resolved path there are two separate jobs:

| File | When used | What it does |
| --- | --- | --- |
| `/etc/systemd/resolved.conf.d/60-v4dns.conf` | On a successful systemd-resolved apply | Sets the approved host DNS servers and, in strict mode, DoT and DNSSEC. |
| Separate `systemd-networkd` drop-in for the detected link | Only if the guided terminal finds active per-link DNS it can safely override | Stops that link from supplying DNS without changing IP addressing or disabling DHCP. |

If no link is supplying DNS, V4Dns does not need the second file. That can already be true on a manually configured host, even if it still uses DHCP for addresses. Removing static DNS from Netplan alone does not establish this: the decision is based on the active DNS state. These files configure host DNS, not the DNS settings of Hiddify or another application.

### Browser setup over SSH

If the binary is installed, start a temporary browser session with one
command from your computer:

```bash
ssh -t -L 8765:127.0.0.1:8765 user@SERVER 'sudo v4dns setup --web'
```

Open the private URL printed by the command. V4Dns defaults to the tested
secure profile and offers advanced controls for the settings available on
your version of systemd. The browser reviews the exact drop-in before
the apply button becomes available. The session closes after 15 minutes
or when you choose to close it. See the [server runbook](docs/server-runbook.md).

## Commands

```text
v4dns setup [--ipv6 auto|on|off]
v4dns setup --review
v4dns setup --plain
v4dns setup --web [--port 8765]
v4dns status
v4dns doctor [--json]
v4dns plan [--ipv6 auto|on|off]
v4dns plan --connection UUID
v4dns apply [--ipv6 auto|on|off]
v4dns apply --yes [--ipv6 auto|on|off]
v4dns apply --connection UUID --yes [--ipv6 auto|on|off]
v4dns rollback
v4dns version
```

`apply` is preview-only unless `--yes` is explicitly supplied. The default profile uses Google and Cloudflare DNS. IPv6 resolvers are included only when a direct DNS query succeeds and an IPv6 default route is detected. `--ipv6 off` disables IPv6 resolver entries for systemd-resolved; for NetworkManager it leaves the existing IPv6 DNS property unchanged. `--ipv6 on` requires confirmed IPv6 DNS reachability.

### Strict DNS-over-TLS and DNSSEC

On a supported `systemd-resolved` host, preview and confirm explicitly:

```sh
v4dns plan --secure
sudo v4dns apply --secure --yes
```

This profile uses the Google and Cloudflare certificate names on TCP 853,
requires `DNSOverTLS=yes` and `DNSSEC=yes`, and does not fall back to plaintext.
For custom resolvers, supply `--dns-v4` or `--dns-v6` with
`'IP#certificate-hostname'` entries; every endpoint must present a trusted
certificate for its hostname. The check uses authenticated DNS-over-TLS
before writing, then asks the active system resolver to validate a signed
public record and reject a deliberately invalid DNSSEC record. Restricted
private resolvers that cannot resolve those two public test zones fail closed.
If verification fails, the previous managed settings are restored.

Without `--secure`, the generated drop-in has no DNS-over-TLS or DNSSEC
settings. Reapplying without the flag removes settings from an earlier
V4Dns secure apply, leaving other system policy sources in effect. The manual secure command does not edit Netplan, Cloud-init or Hiddify, and refuses global apply while per-link DNS is active. The guided terminal flow can review a separate DNS-only networkd drop-in for a supported single default-route link, without editing Netplan. The browser and plain/manual flows do not make that link change.

### Datacenter-provided or private resolvers

Use the same explicit addresses for preview and apply. These are example
addresses; replace them with the DNS IPs documented by your own provider:

```sh
v4dns plan --dns-v4 192.0.2.53,192.0.2.54 --ipv6 off
sudo v4dns apply --dns-v4 192.0.2.53,192.0.2.54 --ipv6 off --yes
```

Add `--dns-v6` for dual-stack; a custom profile never injects Google or
Cloudflare addresses. For a systemd-resolved host with a usable IPv6 default
route and no IPv4 DNS, supply only `--dns-v6 <address>` (optionally with
`--ipv6 on`). NetworkManager still requires IPv4 and preserves the existing
DHCP-DNS policy; selecting a custom profile does not disable DHCP-provided DNS.
The managed systemd-resolved drop-in does not replace other administrator
configuration.

See the [compatibility matrix](docs/compatibility.md) before applying on an unfamiliar server.

## NetworkManager

The NetworkManager provider is intentionally conservative:

1. Run `v4dns doctor` and copy the active connection UUID.
2. Inspect the exact profile before applying:
   ```bash
   v4dns plan --connection YOUR-CONNECTION-UUID
   ```
3. Preview the changes, then explicitly apply:
   ```bash
   sudo v4dns apply --connection YOUR-CONNECTION-UUID --yes
   ```
4. Restore the previous DNS properties if needed:
   ```bash
   sudo v4dns rollback
   ```

The provider currently refuses to modify a host with multiple active non-loopback NetworkManager connections, a VPN connection, or a connection type other than Ethernet/Wi-Fi. Loopback-only entries are ignored. This avoids silently changing split-DNS or VPN resolver behavior. NetworkManager detection uses `nmcli general` where available, with systemd service detection as a fallback. It updates only the selected profile's `ipv4.dns` and, when IPv6 probes succeed, `ipv6.dns`. It does not change `ignore-auto-dns`, DNS priorities, search domains, addresses, gateways, routes, or the active connection itself.

When `ignore-auto-dns` is false, DNS servers supplied by DHCP may remain active alongside the manually configured resolvers. The tool reports this in the preview; it does not silently disable DHCP-provided DNS. The provider asks NetworkManager to reapply the active device. Reapply can trigger DHCP lease renewal even for DNS-only changes, so use a provider console when testing it remotely. If reapply or post-change DNS verification fails, it attempts to restore the previous DNS properties. It does not automatically reactivate the connection, because doing so can interrupt remote access.

NetworkManager documents `nmcli connection modify` for profile properties and `nmcli device reapply` for applying changes to an active device. Some settings cannot be reapplied while connected; V4Dns treats a failed reapply as a failure and attempts rollback rather than forcing a reconnect. See the [NetworkManager nmcli reference](https://networkmanager.pages.freedesktop.org/NetworkManager/NetworkManager/nmcli.html) and [connection DNS settings](https://networkmanager.pages.freedesktop.org/NetworkManager/NetworkManager/nm-settings-nmcli.html).

## systemd-resolved

The current `systemd-resolved` provider:

1. Requires root, an active `systemd-resolved` service, and an `/etc/resolv.conf` symlink pointing into `/systemd/resolve/`.
2. Refuses to run when NetworkManager is active, because per-connection DNS can take precedence over global resolver settings.
3. Inspects `resolvectl dns` and refuses to apply global DNS while any per-link DNS servers are active or cannot be inspected. This is intentional: systemd-resolved can send queries to global and suitable per-link DNS servers in parallel.
4. Writes only `/etc/systemd/resolved.conf.d/60-v4dns.conf`.
5. Refuses to overwrite that path if it exists and is not marked as V4Dns-managed.
6. Saves a timestamped backup and rollback state under `/var/lib/v4dns/`.
7. Restarts `systemd-resolved`, checks that the effective global DNS list matches the plan and that no per-link DNS appeared, then verifies a system DNS lookup. On failure it attempts automatic rollback without discarding the previous rollback record.
8. Checks that the managed file has not changed since V4Dns applied it before manual rollback.

For `systemd-resolved`, `DNS=` configures global DNS servers that are used alongside suitable per-link DNS servers. Other global `DNS=` entries can also be merged into the effective list. V4Dns leaves those administrator-managed files alone; an unexpected effective DNS list causes the change to be rolled back. `FallbackDNS=` is used only when no other DNS server information is known; it is **not** a conventional failover list that is automatically tried whenever a primary server stops responding. See the [official systemd resolved.conf documentation](https://www.freedesktop.org/software/systemd/man/latest/resolved.conf.html).

## Safety boundaries

V4Dns does **not** edit Netplan, Cloud-init, NetworkManager global configuration, `/etc/resolv.conf`, firewall rules, VPN configuration, or Hiddify panel settings. Unsupported or ambiguous resolver ownership results in a refusal to apply changes. On systemd-resolved, the guided terminal is the only setup path that can review a supported networkd per-link override. It refuses ambiguous or conflicting link configurations rather than silently combining them with global DNS.

## Architecture

```text
CLI
 ├─ doctor / plan / apply / rollback
 ├─ Host detection (OS, architecture, init, resolver manager)
 ├─ Policy and DNS profiles
 └─ Providers
     ├─ systemd-resolved  [supported]
     ├─ NetworkManager    [constrained support]
     ├─ resolvconf        [planned]
     └─ static resolv.conf [planned, explicit opt-in only]
```

Provider selection is based on the active resolver stack, not only the distribution name. Two servers running the same Linux distribution can use different network managers and resolver configurations.

## Development

```bash
gofmt -w ./cmd ./internal
go test ./...
go vet ./...
GOOS=linux GOARCH=arm64 go build ./cmd/v4dns
```

See [Architecture](docs/architecture.md), [Safety model](docs/safety-model.md), and [Roadmap](docs/roadmap.md).

## License

No license has been selected yet. Until a license is added, standard copyright restrictions apply; do not assume the repository is open for reuse or redistribution.

---

<a name="fa"></a>

## راهنمای فارسی V4Dns

[English](#v4dns)

**V4Dns ابزار بررسی و تنظیم DNS خودِ سرور لینوکسی است.** تشخیص می‌دهد چه سرویسی DNS را مدیریت می‌کند، دسترسی واقعی به DNSهای پیشنهادی را می‌سنجد و تنظیمات را قبل از تغییر نشان می‌دهد. بعد از تأیید، از تنظیمات قبلی بکاپ می‌گیرد و نتیجهٔ واقعی را بررسی می‌کند. اگر بررسی موفق نشود، تلاش می‌کند تنظیمات قبلی را برگرداند.

### شروع کار

نسخهٔ عمومی هنوز منتشر نشده. برای امتحان روی یک سرور آزمایشی، ابتدا شاخهٔ پیش‌نویس را دانلود کن. دستور دوم را جداگانه، فقط وقتی آماده‌ای منو را باز کنی، اجرا کن:

```bash
git clone --branch fix/resolved-apply-safety https://github.com/dahraf/V4Dns.git
bash V4Dns/scripts/setup.sh
```

این شاخه ممکن است تغییر کند؛ برای تست قابل تکرار از کامیت بررسی‌شده استفاده کن. دستور دوم ابزار را می‌سازد و منو را باز می‌کند، اما DNS را تغییر نمی‌دهد. اگر ابزار از قبل نصب است، برای باز کردن منو `sudo v4dns setup` را بزن. بعد از انتشار، روش نصب بستهٔ آماده هم در [راهنمای سرور](docs/server-runbook.md) در دسترس است.

1. برای تغییر DNSها یا سیاست امنیتی، اول **Advanced settings** را باز کن.
2. **Install / review DNS configuration** وضعیت فعلی، IPv4 و IPv6، مسیرهای پیش‌فرض، نتیجهٔ تست هر DNS و متن دقیق تغییرات را نشان می‌دهد. گزینهٔ پیش‌فرض خروج بدون اعمال است.
3. فقط بعد از تأیید تو، ابزار بکاپ را ذخیره می‌کند، تغییر را اعمال می‌کند و مرحله‌های کار را نشان می‌دهد. پایان کار، DNS قبل و بعد، وضعیت امنیتی، مسیر بکاپ و نتیجهٔ تست زنده را می‌بینی.
4. برای بررسی بدون تغییر از **DNS status and live test** یا `v4dns status` استفاده کن. برای برگشت از **Backups and restore** استفاده کن.

### کدام DNS روی سرور ست می‌شود؟

در تنظیم اولیهٔ منوی `systemd-resolved`، **هر دو سرویس گوگل و کلادفلر** پیشنهاد می‌شوند. گوگل در هر فهرست اول است، ولی این ترتیب به معنی «گوگل همیشه اصلی، کلادفلر همیشه پشتیبان» نیست؛ سیستم می‌تواند در صورت خطا سرور را عوض کند.

| سرویس | IPv4 | IPv6 (در حالت خودکار فقط اگر قابل استفاده باشد) |
| --- | --- | --- |
| گوگل | `8.8.8.8#dns.google` | `2001:4860:4860::8888#dns.google` |
| کلادفلر | `1.1.1.1#one.one.one.one` | `2606:4700:4700::1111#one.one.one.one` |

پیش‌فرض امن، `DNSOverTLS=yes` و `DNSSEC=yes` است. در حالت خودکار IPv6، داشتن مسیر پیش‌فرض و موفق شدن پرس‌وجوی DNS **از طریق IPv6** لازم است. گرفتن پاسخ AAAA به‌تنهایی دسترسی IPv6 را ثابت نمی‌کند. می‌توانی IPv6 را اجباری یا خاموش کنی.

برای انتخاب، برو به **Advanced settings → Edit resolvers, DoT, DNSSEC and IPv6**. در **IPv4 resolvers** و **IPv6 resolvers** می‌توانی فقط گوگل، فقط کلادفلر، هر دو با ترتیب دلخواه یا DNS دیتاسنتر/دلخواه خودت را وارد کنی. نشانی‌ها را با کاما جدا کن. برای DoT سخت‌گیرانه، نام گواهی را با قالب `IP#certificate-hostname` کنار هر نشانی نگه دار. برگرد و دوباره پیش‌نمایش بگیر؛ فهرست نهایی همان چیزی است که قبل از تأیید در پیش‌نمایش می‌بینی.

### دقیقاً چه چیزی تغییر می‌کند و چرا Netplan دست‌نخورده می‌ماند؟

در روش دستی ممکن بود DNS ثابت را از Netplan حذف کنیم یا جلوی گرفتن DNS از DHCP را همان‌جا بگیریم، بعد DNS امن را در تنظیمات سیستم بگذاریم. V4Dns در حالت ترمینال روی سرورهای پشتیبانی‌شده به همان نتیجهٔ DNS می‌رسد، اما فایل‌های Netplan و فایل اصلی `resolved.conf` را تغییر نمی‌دهد.

اگر سرور را دستی اداره می‌کنی و تنظیمات Netplan هم دست خودت است، ساده‌تر است سیاست DNS رابط را همان‌جا مشخص کنی. حذف DNS ثابت به‌تنهایی جلوی DNS دریافتی از DHCP را نمی‌گیرد؛ دریافت DNS را غیرفعال کن، نه خود DHCP را. V4Dns از فایل تکمیلی جدا استفاده می‌کند تا بتواند تغییر خودش را نشان دهد و برگرداند، بدون بازنویسی تنظیمات تو. این روش یک لایه اضافه می‌کند: اگر رابط یا مدیر شبکه عوض شد، تنظیم را دوباره بررسی کن.

1. **اول بررسی:** تشخیص می‌دهد چه سرویسی DNS را مدیریت می‌کند و DNS سراسری، DNS هر رابط، سیاست امنیتی، آدرس‌ها و مسیرهای فعال را می‌خواند. DNSهای پیشنهادی را مستقیم امتحان می‌کند؛ در حالت سخت‌گیرانه، اتصال TLS روی پورت ۸۵۳ و اعتبار گواهی را هم می‌سنجد.
2. **پیش‌نمایش، تأیید و بکاپ:** اگر فقط یک رابطِ مسیر پیش‌فرضِ مشخص و پشتیبانی‌شده زیر نظر `systemd-networkd` باشد، پیش‌نمایش می‌تواند یک فایل تکمیلیِ مخصوص DNS برای همان رابط داشته باشد. آن فایل DNS ثابتِ رابط را کنار می‌گذارد و جلوی دریافت DNS از DHCP یا اعلان روتر را می‌گیرد، اما خود DHCP را خاموش نمی‌کند و تنظیم IP یا مسیرها را تغییر نمی‌دهد. اگر وضعیت رابط مبهم یا متداخل باشد، ابزار اعمال نمی‌کند. حالت مرورگر و مسیر ساده یا دستی این تغییرِ رابط را انجام نمی‌دهند.
3. **اعمال و بررسی نتیجه:** بعد از تأیید و بکاپ، DNS و سیاست امنیتی تأییدشده را در `/etc/systemd/resolved.conf.d/60-v4dns.conf` می‌نویسد. در حالت امن، روشن بودن واقعی DoT و DNSSEC، پذیرش پاسخ با امضای معتبر و رد امضای خراب را بررسی می‌کند. اگر فایل تکمیلیِ رابط اعمال شده باشد، آدرس‌ها و مسیرهای پیش‌فرض را هم با قبل مقایسه می‌کند. اگر بررسی شکست بخورد، برای بازیابی تنظیمات قبلی اقدام می‌کند.

**V4Dns کدام فایل‌ها را می‌سازد؟** در مسیر تنظیم `systemd-resolved`، این دو فایل دو کار متفاوت دارند:

| فایل | چه زمانی لازم است؟ | چه کاری انجام می‌دهد؟ |
| --- | --- | --- |
| `/etc/systemd/resolved.conf.d/60-v4dns.conf` | هنگام اعمال تنظیمات `systemd-resolved` | DNSهای تأییدشدهٔ سرور و در حالت امن، DoT و DNSSEC را تنظیم می‌کند. |
| فایل تکمیلی جداگانهٔ `systemd-networkd` برای رابط شناسایی‌شده | فقط اگر رابط هنوز DNS بدهد و ابزار بتواند آن را با اطمینان مدیریت کند | جلوی اعمال DNS آن رابط را می‌گیرد، بدون تغییر تنظیم IP یا خاموش‌کردن DHCP. |

اگر هیچ رابطی DNS ندهد، فایل دوم لازم نیست؛ حتی اگر سرور هنوز برای گرفتن IP از DHCP استفاده کند. صرف حذف DNS ثابت از Netplan این وضعیت را تضمین نمی‌کند. ابزار بر اساس DNS فعال تصمیم می‌گیرد، نه فقط متن فایل Netplan. این تنظیمات برای DNS خودِ سرور است، نه تنظیم DNS پنل Hiddify یا برنامه‌های دیگر.

### سازگاری و محدودهٔ تغییرات

- **systemd-resolved:** ابزار از فایل جداگانهٔ تنظیمات استفاده می‌کند و فایل اصلی را دست نمی‌زند. حالت ترمینال برای بعضی سرورهای `systemd-networkd` با یک رابط پیش‌فرضِ مشخص می‌تواند یک تنظیم DNS جداگانه برای همان رابط هم پیشنهاد کند؛ این مسیر Netplan را ویرایش نمی‌کند. حالت مرورگر یا دستور دستی وقتی DNS روی رابط فعال باشد، تغییر را متوقف می‌کند. در سرور راه‌دور، کنسول دیتاسنتر را در دسترس نگه دار.
- **NetworkManager:** پشتیبانی محدود به یک اتصال فعال اترنت یا وای‌فای است. تنظیم DNS دریافتی از DHCP سر جایش می‌ماند و ممکن است همچنان مؤثر باشد. برای پیش‌نمایش از `v4dns plan --connection UUID` استفاده کن.
- **resolvconf/openresolv یا فایل ثابت `resolv.conf`:** ابزار تشخیص می‌دهد، ولی تغییر نمی‌دهد. Netplan، Cloud-init، فایروال، تنظیمات VPN و پنل Hiddify هم خارج از محدوده‌اند.
- برنامه‌هایی که از DNS سیستم استفاده می‌کنند، این تنظیمات را می‌بینند. اگر [WARP در حالتی باشد که خودش DNS را مدیریت می‌کند](https://developers.cloudflare.com/cloudflare-one/team-and-resources/devices/cloudflare-one-client/configure/modes/)، درخواست‌هایی که WARP مدیریت می‌کند از DNS تنظیم‌شده توسط V4Dns پیروی نمی‌کنند.

### ابزارهای بررسی و بازیابی

| دستور یا بخش | کاربرد |
| --- | --- |
| `v4dns doctor` یا `v4dns doctor --json` | تشخیص مدیر DNS و گزارش وضعیت سرور |
| `v4dns status` | وضعیت واقعی DNS و تست زنده، بدون تغییر |
| `v4dns plan --secure` | پیش‌نمایش حالت امن در مسیر دستی |
| `sudo v4dns apply --secure --yes` | اعمال دستیِ تنظیم امن، فقط بعد از بررسی پیش‌نمایش |
| `sudo v4dns rollback` | بازیابی آخرین تغییر، با بررسی تداخل با تغییرهای دستی |
| `v4dns setup --web` | پنل موقت مرورگر از طریق تونل SSH؛ روش اتصال در راهنمای سرور |
| `v4dns version` | نمایش نسخه و مشخصات ساخت |

مسیر کامل نصب، فعال‌سازی، بررسی و بازیابی در [راهنمای سرور](docs/server-runbook.md) آمده است. [جدول سازگاری](docs/compatibility.md) فرق بین محیط‌های تست‌شده و موارد تأییدنشده را نشان می‌دهد. پیش‌نمایش کامل روی ماشین‌های Ubuntu با معماری amd64 و arm64 آزمایش شده؛ نصب و بازیابی روی Hetzner با یک نسخهٔ پیشین از منوی ترمینال تأیید شده است. این به معنی سازگاری تضمینی با هر دیتاسنتر نیست.
