# V4Dns

[English](#v4dns) · [فارسی](#fa)

**Review, apply and verify the operating system's DNS on a Linux server.** V4Dns identifies the active DNS manager, probes the proposed resolvers, previews exact changes, backs up the current settings before applying, and attempts to restore them if verification fails.

## Try the current preview

[v0.2.0](https://github.com/dahraf/V4Dns/releases/tag/v0.2.0) is the current release. It adds the full-screen terminal menu, Google/Cloudflare/custom resolver presets, the responsive review dashboard and a reboot-persistent systemd-networkd override. The end-to-end tested targets are `amd64` and `arm64`. Run the following in Bash on a disposable Linux server with curl and root or sudo access. It installs V4Dns and opens the menu. DNS changes require selecting **Install** and approving the preview.

```bash
bash <(curl -fsSL https://github.com/dahraf/V4Dns/releases/latest/download/install.sh)
```

This link always installs the latest release, and the installer checks each binary's SHA-256 against the release manifest. The [server runbook](docs/server-runbook.md#install-a-packaged-release) shows how to install a specific version. To build from source, download the `v0.2.0` tag on a server with Git.

```bash
git clone --branch v0.2.0 --depth 1 https://github.com/dahraf/V4Dns.git
```

Open the terminal menu when you're ready, with this one command:

```bash
bash V4Dns/scripts/setup.sh
```

The launcher builds the local binary and can fetch a checksum-verified temporary Go toolchain if needed. Running it does **not** change DNS. With an already installed binary, the equivalent is `sudo v4dns setup`.

1. Choose **Install / review DNS configuration**, then select Google, Cloudflare, both, or custom resolvers. You can keep the current addresses. The preview shows current DNS, addresses and default routes, the direct probe for each proposed resolver, and the exact files and changes. You can exit without applying.
2. Confirm only if the preview matches what you want. V4Dns saves the backup before writing, reports progress, and shows the before/after state and a live verification result.
3. Use **DNS status and live test** for a read-only check, or **Backups and restore** to undo the change.

The menu runs full-screen with a section sidebar on wide terminals and tabs on narrow ones (phone SSH apps included); press Tab on any menu to jump between sections. The home screen shows the current DNS, DoT/DNSSEC, the active backup and what the next install will propose, including Advanced changes; checks and apply steps appear live, a failed apply stays on screen and says whether the previous DNS was restored; and **DNS status and live test** times each resolver over UDP/53 and DoT. When the menu closes, the result and apply log stay in the terminal. `--plain` still gives a basic line prompt.

See the [server runbook](docs/server-runbook.md) for installation, upgrade and recovery.

## Default DNS and how to change it

A fresh guided setup on `systemd-resolved` proposes both providers. Google is listed first in each family, not permanently assigned as primary.

| Resolver | IPv4 | IPv6 |
| --- | --- | --- |
| Google | `8.8.8.8#dns.google` | `2001:4860:4860::8888#dns.google` |
| Cloudflare | `1.1.1.1#one.one.one.one` | `2606:4700:4700::1111#one.one.one.one` |

Strict DNS-over-TLS and DNSSEC are on by default. IPv6 Auto requires a usable default route and a successful DNS probe over IPv6; an AAAA answer alone is not enough. You can require IPv6 or turn it off.

In **Advanced settings → Edit resolvers, DoT, DNSSEC and IPv6**, edit the comma-separated **IPv4 resolvers** and **IPv6 resolvers** lists to keep one provider, reorder them, or use your own DNS. With strict DoT, use `IP#certificate-hostname` for each entry. Return to the menu and review again. The preview is the configuration you approve.

## What changes on the server?

Netplan and `systemd-resolved` do different jobs. On a supported Netplan-and-networkd host, DNS supplied by the interface can remain active alongside global DNS. V4Dns checks the effective configuration and manages only its own files:

| File | When used | Purpose |
| --- | --- | --- |
| `/etc/systemd/resolved.conf.d/60-v4dns.conf` | On a supported systemd-resolved apply | Configures the approved host DNS list and security policy. |
| Separate `systemd-networkd` drop-in | Only in the guided terminal, if one supported default-route link is supplying DNS | Suppresses that link's DNS without turning off DHCP or rewriting its IP or route settings. |

If no link supplies DNS, the second file is unnecessary. Deleting static DNS from Netplan does not by itself stop DNS from DHCP or router advertisements. When you administer Netplan manually, keeping the link policy there can be simpler. V4Dns deliberately leaves Netplan and the main `resolved.conf` untouched so it can preview and restore its own changes. If you change the interface or network manager later, review the setup again.

Strict mode checks that the proposed resolvers answer real queries over authenticated TLS on port 853 before applying. After apply, it verifies the effective policy, accepts a signed DNS answer and rejects an invalid signature. When it changes a networkd link's DNS policy, it also compares addresses and default routes before and after reload. Failed verification triggers a restoration attempt.

## Compatibility and operating limits

- **systemd-resolved:** recommended for guided setup. The temporary browser and plain/manual flows do not override active per-link DNS. Ambiguous or conflicting link configurations are not changed.
- **NetworkManager:** limited to one eligible active Ethernet/Wi-Fi profile; use CLI preview and an explicit connection UUID. DHCP DNS is preserved and may remain active.
- **resolvconf/openresolv and static resolv.conf:** detected, not modified. V4Dns does not configure firewalls, VPNs or application-level DNS. If [WARP manages DNS in its current mode](https://developers.cloudflare.com/cloudflare-one/team-and-resources/devices/cloudflare-one-client/configure/modes/), the queries it handles do not use the system DNS configured by V4Dns.

[Resolver integration tests](https://github.com/dahraf/V4Dns/actions/runs/47942117519) passed on Ubuntu amd64/arm64 and with a NetworkManager DHCP fixture. An earlier guided build was installed and restored on a disposable Ubuntu Hetzner VPS. Persistence after reboot of the V4Dns-managed link override is not yet verified there. See the [compatibility matrix](docs/compatibility.md) before applying on an unfamiliar server.

## Other ways to use V4Dns

| Command | Purpose |
| --- | --- |
| `v4dns doctor [--json]` | Inspect DNS ownership and host state. |
| `v4dns status` | Check active DNS and run a read-only live lookup. |
| `v4dns plan --secure` | Preview secure configuration without applying. |
| `sudo v4dns apply --secure --yes` | Apply that reviewed profile manually. |
| `sudo v4dns rollback` | Restore the previous managed configuration, subject to conflict checks. |
| `v4dns version` | Show build identity. |

The manual CLI also supports private or datacenter resolvers via `--dns-v4` and `--dns-v6`; a custom list does not inject Google or Cloudflare. Secure mode does not fall back to plaintext. See the [runbook](docs/server-runbook.md) for IPv6 options, previews and the temporary browser panel over SSH.

## Development and license

Run `go test ./...` and `go vet ./...`. See the [architecture](docs/architecture.md), [safety model](docs/safety-model.md) and [roadmap](docs/roadmap.md). V4Dns is released under the [MIT License](LICENSE).

Report security problems privately as described in [SECURITY.md](SECURITY.md).

### Contributors

- [Farhad](https://github.com/dahraf), maintainer
- [Claude](https://claude.com/claude-code) (Anthropic), AI pair programmer: resolver presets, the full-screen terminal interface, tests and documentation. Commits are marked `Co-Authored-By: Claude`.

---

<a name="fa"></a>

## راهنمای فارسی V4Dns

[English](#v4dns)

**V4Dns ابزار بررسی، تنظیم و تست DNS سیستم‌عامل سرور لینوکسی است.** اول مدیر DNS را تشخیص می‌دهد و DNSهای پیشنهادی را امتحان می‌کند. تغییرات دقیق را نشان می‌دهد، پیش از اعمال بکاپ می‌گیرد و اگر تست نهایی موفق نشود، برای بازگرداندن تنظیمات قبلی اقدام می‌کند.

### امتحان نسخهٔ فعلی

[v0.2.0](https://github.com/dahraf/V4Dns/releases/tag/v0.2.0) نسخهٔ فعلی است. منوی تمام‌صفحهٔ ترمینال، انتخاب DNS گوگل، Cloudflare یا دلخواه، داشبورد بررسی تغییرات و تنظیم ماندگار systemd-networkd بعد از ریبوت را اضافه می‌کند. مسیر کامل روی `amd64` و `arm64` تست شده. این دستور را در Bash روی یک سرور آزمایشی لینوکس با curl و دسترسی root یا sudo بزن. V4Dns نصب می‌شود و منو باز می‌شود. DNS فقط بعد از انتخاب **Install** و تأیید پیش‌نمایش تغییر می‌کند.

```bash
bash <(curl -fsSL https://github.com/dahraf/V4Dns/releases/latest/download/install.sh)
```

این لینک همیشه آخرین نسخه را نصب می‌کند و نصب‌کننده چک‌سام SHA-256 هر فایل را با فهرست release مقایسه می‌کند. نصب یک نسخهٔ مشخص در [راهنمای سرور](docs/server-runbook.md#install-a-packaged-release) آمده است. برای ساخت از کد منبع، تگ `v0.2.0` را روی سروری که Git دارد دانلود کن.

```bash
git clone --branch v0.2.0 --depth 1 https://github.com/dahraf/V4Dns.git
```

وقتی خودت آماده بودی، با همین یک خط منو را باز کن:

```bash
bash V4Dns/scripts/setup.sh
```

این دستور ابزار را می‌سازد و اگر لازم باشد نسخهٔ موقت Go را پس از بررسی چک‌سام آماده می‌کند، ولی **DNS را تغییر نمی‌دهد**. اگر ابزار از قبل نصب است، برای باز کردن منو `sudo v4dns setup` را بزن.

۱. **Install / review DNS configuration** را بزن و Google، Cloudflare، ترکیب هر دو یا DNS سفارشی را انتخاب کن. می‌توانی آدرس‌های فعلی را هم نگه داری. پیش‌نمایش، DNS فعلی، آدرس‌ها، مسیرهای پیش‌فرض، تست هر DNS پیشنهادی و متن دقیق تغییرات را نشان می‌دهد. می‌توانی بدون اعمال خارج شوی.
۲. اگر پیش‌نمایش درست بود، تأیید کن. ابزار قبل از نوشتن بکاپ می‌گیرد، پیشرفت را نشان می‌دهد و در پایان وضعیت قبل و بعد و تست زنده را نمایش می‌دهد.  
۳. برای بررسی بدون تغییر از **DNS status and live test** و برای برگشت از **Backups and restore** استفاده کن.

منو تمام‌صفحه است: در ترمینال پهن فهرست بخش‌ها کنار صفحه است و در ترمینال باریک (مثل اپ SSH موبایل) بالای صفحه. در هر منو با Tab می‌توانی بین بخش‌ها جابه‌جا شوی. صفحهٔ اول DNS فعلی، وضعیت DoT/DNSSEC، بکاپ فعال و تنظیمات نصب بعدی (همراه با تغییرات Advanced) را نشان می‌دهد. مراحل بررسی و اعمال زنده نمایش داده می‌شوند، اگر اعمال شکست بخورد صفحه می‌گوید DNS قبلی برگردانده شد یا نه، و **DNS status and live test** زمان پاسخ هر DNS را روی UDP/53 و DoT اندازه می‌گیرد. بعد از بستن منو، نتیجه و گزارش اعمال در ترمینال می‌ماند. گزینهٔ `--plain` هنوز حالت سادهٔ خط‌به‌خط را می‌دهد.

مراحل نصب، به‌روزرسانی و بازیابی در [راهنمای سرور](docs/server-runbook.md) آمده‌اند.

### پیش‌فرض چیست و چطور عوضش کنم؟

در تنظیم تازهٔ `systemd-resolved`، گوگل و کلادفلر هر دو پیشنهاد می‌شوند. گوگل اول فهرست است، نه DNS اصلیِ همیشگی.

| سرویس | IPv4 | IPv6 |
| --- | --- | --- |
| گوگل | `8.8.8.8#dns.google` | `2001:4860:4860::8888#dns.google` |
| کلادفلر | `1.1.1.1#one.one.one.one` | `2606:4700:4700::1111#one.one.one.one` |

پیش‌فرض امن `DNSOverTLS=yes` و `DNSSEC=yes` است. در حالت خودکار IPv6، هم مسیر پیش‌فرض باید قابل استفاده باشد و هم پرس‌وجوی واقعی از طریق IPv6 موفق شود؛ گرفتن پاسخ AAAA به‌تنهایی کافی نیست. می‌توانی IPv6 را اجباری یا خاموش کنی.

از **Advanced settings → Edit resolvers, DoT, DNSSEC and IPv6** فهرست‌های **IPv4 resolvers** و **IPv6 resolvers** را تغییر بده: فقط یکی از دو سرویس، هر دو با ترتیب دلخواه یا DNS خودت. نشانی‌ها را با کاما جدا کن و در DoT سخت‌گیرانه قالب `IP#certificate-hostname` را نگه دار. برگرد و دوباره پیش‌نمایش بگیر؛ همان فهرست نهایی را تأیید می‌کنی.

### روی سرور چه فایل‌هایی تغییر می‌کنند؟

Netplan و `systemd-resolved` کار یکسانی نمی‌کنند. در سرورهای پشتیبانی‌شده‌ای که Netplan و networkd دارند، DNS رابط می‌تواند در کنار DNS سراسری همچنان فعال بماند. V4Dns وضعیت موثر را بررسی می‌کند و فقط فایل‌های خودش را مدیریت می‌کند:

| فایل | چه زمانی؟ | چه کاری؟ |
| --- | --- | --- |
| `/etc/systemd/resolved.conf.d/60-v4dns.conf` | هنگام اعمال روی `systemd-resolved` | فهرست DNS و سیاست امنیتیِ تأییدشده را تنظیم می‌کند. |
| فایل تکمیلی جداگانهٔ `systemd-networkd` | فقط در منوی ترمینال، وقتی یک رابط پشتیبانی‌شده با مسیر پیش‌فرض هنوز DNS می‌دهد | جلوی DNS همان رابط را می‌گیرد، بدون خاموش‌کردن DHCP یا بازنویسی تنظیم IP و مسیرها. |

اگر هیچ رابطی DNS ندهد، فایل دوم لازم نیست. حذف DNS ثابت از Netplan به‌تنهایی جلوی DNS دریافتی از DHCP یا اعلان روتر را نمی‌گیرد. وقتی سرور را دستی اداره می‌کنی و تنظیمات Netplan هم دست خودت است، نگه‌داشتن سیاست DNS رابط در همان فایل ساده‌تر است. V4Dns عمداً Netplan و فایل اصلی `resolved.conf` را دست نمی‌زند تا فقط تغییر خودش را نشان دهد و برگرداند. اگر بعداً رابط یا مدیر شبکه را عوض کردی، تنظیم را دوباره بررسی کن.

در حالت امن، پیش از اعمال از طریق TLS با گواهی معتبر روی پورت ۸۵۳ پرس‌وجوی واقعی انجام می‌دهد. بعد از اعمال، روشن بودن سیاست‌ها، پذیرش پاسخ دارای امضای معتبر و رد امضای خراب را بررسی می‌کند. اگر تنظیم DNS رابط را تغییر داده باشد، آدرس‌ها و مسیرهای پیش‌فرض را هم با قبل مقایسه می‌کند. اگر بررسی شکست بخورد، برای بازیابی تنظیمات قبلی اقدام می‌کند.

### روی چه سرورهایی کار می‌کند؟

- **systemd-resolved:** مسیر پیشنهادی منوی نصب. پنل موقت مرورگر و مسیر ساده یا دستی DNS فعال رابط را تغییر نمی‌دهند. حالت‌های مبهم یا متداخل دست‌نخورده می‌مانند.
- **NetworkManager:** پشتیبانی محدود به یک اتصال فعال اترنت یا وای‌فای است. با UUID همان اتصال پیش‌نمایش بگیر؛ DNS دریافتی از DHCP ممکن است همچنان فعال باشد.
- **resolvconf/openresolv و resolv.conf ثابت:** تشخیص داده می‌شوند، اما تغییر نمی‌کنند. ابزار تنظیمات فایروال، VPN یا DNS برنامه‌ها را تغییر نمی‌دهد. اگر [WARP خودش DNS را مدیریت کند](https://developers.cloudflare.com/cloudflare-one/team-and-resources/devices/cloudflare-one-client/configure/modes/)، درخواست‌هایی که WARP مدیریت می‌کند از DNS سیستم تبعیت نمی‌کنند.

[تست‌های یکپارچه](https://github.com/dahraf/V4Dns/actions/runs/47942117519) روی Ubuntu با amd64 و arm64 و شبکهٔ آزمایشی NetworkManager با DHCP موفق بودند. نصب و بازیابی یک نسخهٔ پیشینِ منو روی VPS آزمایشی هتزنر هم تأیید شده است؛ ماندگاری فایل تکمیلیِ خود V4Dns بعد از ریبوت در همان محیط هنوز تأیید نشده. قبل از اعمال روی سرور ناآشنا، [جدول سازگاری](docs/compatibility.md) را ببین.

### دستورهای بررسی و بازیابی

| دستور | کاربرد |
| --- | --- |
| `v4dns doctor` یا `v4dns doctor --json` | تشخیص مدیر DNS و گزارش وضعیت سرور |
| `v4dns status` | مشاهدهٔ DNS فعال و تست زنده بدون تغییر |
| `v4dns plan --secure` | پیش‌نمایش تنظیم امن در مسیر دستی |
| `sudo v4dns apply --secure --yes` | اعمال دستی فقط بعد از بررسی پیش‌نمایش |
| `sudo v4dns rollback` | برگرداندن تنظیم قبلی با بررسی تداخل |
| `v4dns version` | نمایش مشخصات ساخت |

برای DNS دیتاسنتر، `--dns-v4` و `--dns-v6` فهرست دلخواه می‌گیرند و DNS عمومی اضافه نمی‌کنند. در حالت امن ابزار به DNS بدون رمز برنمی‌گردد. روش پنل موقت مرورگر از طریق SSH و جزئیات نصب در [راهنمای سرور](docs/server-runbook.md) آمده است. V4Dns با [مجوز MIT](LICENSE) منتشر شده است. مشکلات امنیتی را طبق [SECURITY.md](SECURITY.md) به‌صورت خصوصی گزارش کن. مشارکت‌کنندگان: Farhad (نگهدارنده) و Claude از Anthropic (دستیار برنامه‌نویسی هوش مصنوعی).
