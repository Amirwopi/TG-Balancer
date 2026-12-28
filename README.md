<div align="center">

# ⚡ TG-Balancer

**بالانسر دوپورت فوق‌سریع و هوشمند پروکسی — تلگرام MTProto (`:1080`) + وب و برنامه‌ها (`:1081`) + داشبورد زنده (`:9090`) + اپلیکیشن اندروید با حالت VPN**

*High-Performance Dual-Port Proxy Load Balancer in Go — Telegram MTProto (`:1080`) · Mixed Web HTTP/SOCKS5/SOCKS4 (`:1081`) · Real-Time Bilingual Dashboard (`:9090`) · Android Split-Tunnel VPN App*

[![Build & Release](https://github.com/Amirwopi/TG-Balancer/actions/workflows/build.yml/badge.svg)](https://github.com/Amirwopi/TG-Balancer/actions/workflows/build.yml)
[![Latest Release](https://img.shields.io/github/v/release/Amirwopi/TG-Balancer?color=00e5a0&label=Release)](https://github.com/Amirwopi/TG-Balancer/releases/latest)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?logo=go&logoColor=white)](go.mod)
[![Platforms](https://img.shields.io/badge/Platforms-Windows%20%7C%20Linux%20%7C%20Android%20APK-22d3ee)](#نصب-و-اجرا-quick-start)
[![License: MIT](https://img.shields.io/badge/License-MIT-818cf8.svg)](LICENSE)

[ویژگی‌ها](#ویژگی‌های-کلیدی) • [اسکرین‌شات‌ها](#اسکرین‌شات‌های-داشبورد) • [معماری](#معماری-سیستم) • [نصب و اجرا](#نصب-و-اجرا-quick-start) • [اپلیکیشن اندروید (APK)](#اپلیکیشن-اندروید-apk--حالت-vpn) • [تنظیمات و CLI](#فلگ‌های-cli-و-کانفیگ) • [REST API](#rest-api-و-sse)

</div>

---

## اسکرین‌شات‌های داشبورد

### 1. استخر پروکسی تلگرام — MTProto (`127.0.0.1:1080`) · نمای فارسی (RTL)
نمایش زنده مسیر فعال با کمترین پینگ، تعداد پروکسی‌های سالم، نوار پینگ و Jitter، انتخابگر کشور (GeoIP)، نشانگر آپدیت خودکار `↻ 6h` و استریم رخدادهای لحظه‌ای (SSE):

![داشبورد تلگرام MTProto فارسی](docs/screenshots/dashboard-telegram-fa.png)

### 2. استخر جداگانه وب و سایر برنامه‌ها — HTTP / SOCKS5 / SOCKS4 (`127.0.0.1:1081`) + نوار پیشرفت زنده تست
پورت مستقل **Mixed Proxy** (پشتیبانی هم‌زمان از کلاینت‌های HTTP/HTTPS و SOCKS5 روی یک پورت) همراه با **نوار پیشرفت زنده تست همگانی** (درصد پیشرفت، تعداد تست‌شده و باقی‌مانده، آمار سالم/خراب و تخمین زمان باقی‌مانده ETA):

![داشبورد وب و برنامه‌ها پورت 1081](docs/screenshots/dashboard-web-fa.png)

### 3. نمای انگلیسی (LTR)، نسخه ریسپانسیو موبایل / اندروید و پنجره منابع ۶ ساعته
پشتیبانی کامل دوزبانه (فارسی RTL / انگلیسی LTR)، طراحی کاملاً ریسپانسیو برای موبایل و WebView اپلیکیشن اندروید، مدیریت ۱۰ کانال پیش‌فرض تلگرام، لیست وب [`Amirwopi/Proxy-Pulse`](https://github.com/Amirwopi/Proxy-Pulse/blob/main/all.txt) و تنظیم فاصله آپدیت خودکار:

| نمای انگلیسی (English LTR) | نمای ریسپانسیو موبایل / Android WebView |
| :---: | :---: |
| ![English LTR Dashboard](docs/screenshots/dashboard-en.png) | <img src="docs/screenshots/dashboard-mobile.png" alt="Mobile Responsive Dashboard" width="260" /> |

| پنجره دریافت منابع و آپدیت خودکار ۶ ساعته |
| :---: |
| ![Fetch Sources & Auto-Update Modal](docs/screenshots/fetch-modal.png) |

---

## ویژگی‌های کلیدی

### 1. بالانسر هوشمند MTProto تلگرام روی پورت `127.0.0.1:1080`
- **پشتیبانی کامل از تمام انواع سکرت MTProto:**
  - `plain` (۳۲ کاراکتر Hex)
  - `dd` Secure / Random Padding (۳۴ کاراکتر Hex)
  - `ee` Fake-TLS (فرمت‌های Hex، Base64 و Base64URL، با ساخت Chrome-like TLS 1.3 ClientHello شامل X25519، GREASE و SNI، حتی سکرت‌های ۴۲/۴۳ کاراکتری zero-padded)
- **تبدیل شفاف MTProto → SOCKS5 (RFC 1928):**
  - سازگار با **Telegram Desktop**، **TDLib**، **Telethon**، **Pyrogram** و کلاینت‌های موبایل
  - ترنسکد دقیق فریم‌بندی بین Abridged (`0xef`) / Intermediate (`0xee`) و Padded Intermediate (`0xdd`) با Unpad دقیق ریاضی MTProto 2.0
  - تشخیص دقیق `DC ID` از هدر `obfuscated2` (شامل مدیا DCهای منفی مثل `-2` و `-4`) و جدول رسمی IPv4/IPv6 دیتاسنترهای تلگرام
- **تست سلامت واقعی End-to-End (نه صرفاً TCP Ping):**
  - ارسال درخواست واقعی `req_pq_multi#be7e8ef1` به دیتاسنتر تلگرام و تایید رمزنگاری‌شده پاسخ `resPQ#05162463` با `nonce`
  - اندازه‌گیری ۳ مرحله‌ای **MTProto RTT**، **Jitter** و **ConnectMs (TCP + Handshake)**

### 2. بالانسر جداگانه وب و سایر برنامه‌ها روی پورت `127.0.0.1:1081` (Mixed Proxy)
- **یک پورت واحد برای همه برنامه‌ها:** با بررسی بایت اول هر اتصال، هم کلاینت‌های **SOCKS5** و هم **HTTP / HTTPS (`CONNECT`)** را روی `127.0.0.1:1081` هندل می‌کند (قابل استفاده در Chrome، Firefox، Edge، تنظیمات پروکسی ویندوز/لینوکس، `curl`، `git` و...).
- **پشتیبانی از ۳ پروتکل بالادستی:**
  - **`SOCKS5`** (RFC 1928 / RFC 1929 با احراز هویت اختیاری)
  - **`SOCKS4` / `SOCKS4a`** (اولویت SOCKS4a با رزولوشن DNS سمت پروکسی + Fallback هوشمند به SOCKS4 کلاسیک IPv4)
  - **`HTTP` / `HTTPS CONNECT`** (با پشتیبانی از `Proxy-Authorization`)
- **تست سلامت واقعی اینترنتی:** ارسال `GET /generate_204` به `cp.cloudflare.com` (با Fallback به `connectivitycheck.gstatic.com`) برای تایید عبور واقعی ترافیک اینترنت.

### 3. موتور بالانس پرسرعت و هوشمند (مشترک در هر دو پورت)
- **مسابقه موازی Happy-Eyeballs (`race_delay_ms = 300ms`):** اگر مسیر اول سریع پاسخ ندهد، کاندید بعدی به‌صورت موازی استارت می‌خورد و اولین اتصال موفق بلافاصله برنده می‌شود.
- **امتیازدهی ترکیبی پینگ + سرعت (هدف `≥ 2.0 MB/s`):**
  - ترکیب `RTT + 0.45×ConnectMs + 0.8×Jitter` همراه با ضریب پایداری پروب و پایش لحظه‌ای سرعت Download / Upload (پروکسی‌های سریع‌تر از هدف امتیاز تشویقی و پروکسی‌های کند جریمه می‌شوند).
  - دو استراتژی قابل سوییچ زنده: **`lowest-ping`** (کمترین پینگ + Hysteresis + Failover فوری) و **`top-n-weighted`** (توزیع وزن‌دار بین `N` سرور برتر).
  - **Circuit Breaker** خودکار با Backoff برای سرورهای خطادار.

### 4. استخراج هوشمند، منابع پیش‌فرض و آپدیت خودکار هر ۶ ساعت
- **۱۰ کانال پیش‌فرض پروکسی تلگرام:** استخراج خودکار لینک‌های `tg://proxy`، `t.me/proxy`، بلوک‌های فارسی/انگلیسی (`سرور/پورت/سکرت`)، صفحه‌بندی خودکار `?before=` و دسته‌بندی هوشمند پروکسی‌های `tg://socks` / `socks5://` / `socks4://` / `http://` موجود در پیام‌ها به پورت `1081`.
- **منبع پیش‌فرض وب (`HTTP` / `SOCKS5` / `SOCKS4`):** [`https://github.com/Amirwopi/Proxy-Pulse/blob/main/all.txt`](https://github.com/Amirwopi/Proxy-Pulse/blob/main/all.txt) با تبدیل خودکار لینک‌های GitHub `blob` به `raw.githubusercontent.com` و Fallback مستقیم در صورت خاموش بودن پروکسی دریافت.
- **آپدیت خودکار هر ۶ ساعت (`auto_fetch_interval_min: 360`):** هم کانال‌های تلگرام (`:1080`) و هم لینک‌های وب (`:1081`) هر ۶ ساعت به‌صورت خودکار به‌روزرسانی می‌شوند و با بررسی زمان آخرین تغییر فایل‌های `proxies.txt` و `web_proxies.txt` حتی پس از ری‌استارت نیز برنامه زمان‌بندی ۶ ساعته حفظ می‌شود.
- **تشخیص کشور (GeoIP) مستقل برای هر پورت:** کش محلی `geoip_cache.json`، اولویت‌دهی GeoIP برای پروکسی‌های سالم در لیست‌های بزرگ (1000+ پروکسی) و انتخابگر چندکشوره با گزینه Strict یا Fallback.

---

## معماری سیستم

```mermaid
flowchart LR
    subgraph Sources["منابع خودکار (آپدیت هر ۶ ساعت)"]
        CH["10 کانال عمومی تلگرام<br/>(MTProto + SOCKS)"]
        PP["Amirwopi/Proxy-Pulse<br/>(HTTP / SOCKS5 / SOCKS4)"]
        FILES["proxies.txt & web_proxies.txt<br/>(Hot-Reload)"]
    end

    subgraph Core["هسته Go (TG-Balancer)"]
        B1["MTProto Balancer<br/>Happy-Eyeballs · GeoIP · Speed"]
        B2["Web Proxy Balancer<br/>Happy-Eyeballs · GeoIP · Speed"]
        S1["SOCKS5 Bridge<br/>127.0.0.1:1080"]
        S2["Mixed SOCKS5 + HTTP<br/>127.0.0.1:1081"]
        UI["Embedded Web UI + SSE<br/>http://127.0.0.1:9090"]
        VPN["Android-Only gVisor TUN<br/>(-tags androidvpn)"]
    end

    subgraph Clients["کلاینت‌ها"]
        TG["Telegram Desktop / Mobile<br/>Telethon / Pyrogram"]
        WEB["Chrome / Firefox / System<br/>curl / git / Apps"]
        AND["Android Phone<br/>Split-Tunnel VPN"]
    end

    CH -->|MTProto| B1
    CH -->|SOCKS/HTTP| B2
    PP -->|HTTP/SOCKS5/SOCKS4| B2
    FILES --> B1
    FILES --> B2

    B1 --> S1
    B1 --> VPN
    B2 --> S2
    B1 --> UI
    B2 --> UI

    TG --> S1
    WEB --> S2
    AND --> VPN
```

---

## نصب و اجرا (Quick Start)

فایل آماده سیستم‌عامل خود را از بخش [**Latest Release**](https://github.com/Amirwopi/TG-Balancer/releases/latest) دانلود کنید:

### ویندوز (Windows)
1. فایل `tgbalancer-<version>-windows-amd64.zip` را دانلود و اکسترکت کنید.
2. برنامه `tgbalancer.exe` را اجرا کنید:
   ```powershell
   .\tgbalancer.exe
   ```
3. داشبورد وب را در مرورگر باز کنید: `http://127.0.0.1:9090`

### لینوکس (Linux — سرور یا دسکتاپ)
```bash
tar -xzf tgbalancer-<version>-linux-amd64.tar.gz
chmod +x tgbalancer
./tgbalancer
```
برای نصب دائمی به‌عنوان سرویس `systemd`:
```bash
sudo ./install-linux.sh ./tgbalancer
journalctl -u tgbalancer -f
```

### اتصال برنامه‌ها به خروجی‌های دوپورت
- **تلگرام (پورت `1080`):**
  - در Telegram Desktop: `Settings → Advanced → Connection type → Use custom proxy → SOCKS5` ← آدرس `127.0.0.1` و پورت `1080` (یا کلیک روی دکمه **«اتصال به تلگرام»** در داشبورد `http://127.0.0.1:9090`).
- **مرورگر و سایر برنامه‌ها (پورت `1081` — هم HTTP/HTTPS و هم SOCKS5):**
  - در Chrome / Firefox / SwitchyOmega / FoxyProxy / تنظیمات پروکسی ویندوز یا لینوکس: آدرس `127.0.0.1` و پورت `1081`.
  - در ترمینال:
    ```bash
    curl --proxy socks5h://127.0.0.1:1081 https://ifconfig.me
    curl --proxy http://127.0.0.1:1081 https://ifconfig.me
    ```

---

## اپلیکیشن اندروید (APK) + حالت VPN

اپلیکیشن بومی اندروید (`tgbalancer-<version>-android.apk` شامل معماری‌های `arm64-v8a`، `armeabi-v7a` و `x86_64`) در پوشه [`android/`](android/) و بخش [Releases](https://github.com/Amirwopi/TG-Balancer/releases/latest) قرار دارد.

> **توجه:** حالت VPN (`TgVpnService` + gVisor Netstack با build tag `-tags androidvpn`) **منحصراً برای نسخه اندروید** کامپایل می‌شود و در باینری‌های ویندوز و لینوکس وجود ندارد.

- **حالت VPN خودکار (Split-Tunnel):**
  - بدون نیاز به تنظیم دستی پروکسی داخل تلگرام!
  - فقط رنج IPv4/IPv6 دیتاسنترهای رسمی تلگرام (و در صورت تیک زدن گزینه Split-App، فقط اپ‌های تلگرام نصب‌شده روی گوشی) وارد تونل می‌شوند؛ بنابراین اپلیکیشن‌های بانکی، وب‌گردی و سرویس‌های داخلی کاملاً مستقیم و بدون افت سرعت باقی می‌مانند.
- **حالت SOCKS5 / Mixed محلی:**
  - اجرای دوپورت `127.0.0.1:1080` (تلگرام) و `127.0.0.1:1081` (وب) بدون آیکون VPN، همراه با دکمه اتصال سریع `tg://socks`.
- **داشبورد کامل داخلی:** تمام امکانات داشبورد زنده (انتخاب کشور، پینگ، سرعت، مدیریت منابع و آپدیت ۶ ساعته) داخل خود اپلیکیشن در دسترس است.
- **اجرا در Termux (بدون APK):**
  ```sh
  tar -xzf tgbalancer-<version>-android-arm64.tar.gz
  sh run-android-termux.sh
  ```

---

## فلگ‌های CLI و کانفیگ

نمونه کامل فایل تنظیمات در [`config.example.json`](config.example.json) قرار دارد. تمام مقادیر قابل Override از طریق CLI هستند:

| فلگ | پیش‌فرض | توضیح |
|---|---|---|
| `-config` | `config.json` | مسیر فایل کانفیگ JSON |
| `-listen` | `127.0.0.1:1080` | آدرس خروجی SOCKS5 مخصوص تلگرام (MTProto Pool) |
| `-web-listen` | `127.0.0.1:1081` | آدرس خروجی Mixed SOCKS5/HTTP مخصوص وب و برنامه‌ها |
| `-proxies` | `proxies.txt` | مسیر فایل لیست پروکسی‌های MTProto (Hot-Reload هر ۲ ثانیه) |
| `-web-proxies` | `web_proxies.txt` | مسیر فایل لیست پروکسی‌های HTTP/SOCKS5/SOCKS4 (Hot-Reload هر ۲ ثانیه) |
| `-no-web-proxy` | `false` | غیرفعال کردن استخر و پورت وب (`1081`) |
| `-webui` | `127.0.0.1:9090` | آدرس داشبورد وب و REST API |
| `-no-webui` | `false` | غیرفعال کردن داشبورد وب |
| `-strategy` | `lowest-ping` | استراتژی انتخاب: `lowest-ping` یا `top-n-weighted` |
| `-top-n` | `3` | تعداد پروکسی‌های برتر در حالت `top-n-weighted` |
| `-target-speed` | `2.0` | هدف سرعت دانلود/آپلود (MB/s) برای امتیازدهی |
| `-countries` | _(همه)_ | فیلتر کشورها با کد ISO-2 (مثلاً `DE,NL,FI`) |
| `-fetch-proxy` | `127.0.0.1:10808` | پروکسی محلی SOCKS5/HTTP برای دریافت کانال‌ها و GeoIP |
| `-fetch` | _(خالی)_ | لیست کانال‌ها یا URLها برای دریافت در شروع اجرا |
| `-auto-fetch-hours` | `6` | فاصله آپدیت خودکار منابع (ساعت، برای کانال‌ها و لینک‌ها؛ `0` = خاموش) |

---

## REST API و SSE

داشبورد وب بر پایه API محلی امن (محافظت‌شده با CSRF Same-Origin Guard و هدرهای امنیتی) روی `http://127.0.0.1:9090` کار می‌کند:

| متد و مسیر | کاربرد |
|---|---|
| `GET /api/snapshot` / `GET /api/web/snapshot` | دریافت وضعیت کامل استخر تلگرام (`:1080`) یا وب (`:1081`) |
| `GET /api/events` | استریم زنده SSE (`snapshot`، `web_snapshot`، `history`، `log`) |
| `POST /api/proxies/import` / `POST /api/web/proxies/import` | افزودن متن/لینک با تفکیک هوشمند خودکار به `:1080` و `:1081` |
| `POST /api/proxies/fetch` / `POST /api/web/proxies/fetch` | دریافت فوری از کانال‌ها یا لینک‌های GitHub/متن + ذخیره منابع |
| `POST /api/proxies/check-all` / `POST /api/web/proxies/check-all` | تست هم‌زمان تمام پروکسی‌ها |
| `GET /api/proxies/export` / `GET /api/web/proxies/export` | دانلود لیست پروکسی‌های سالم |
| `PUT /api/config` / `PUT /api/web/config` | تغییر زنده استراتژی، کشورها، هدف سرعت و بازه آپدیت خودکار |

---

## ساخت از سورس و GitHub Actions

- **نیازمندی‌ها:** Go `1.26+` (ساخت دسکتاپ/لینوکس بدون نیاز به CGO)
- **اجرای تست‌ها و بررسی همزمانی:**
  ```powershell
  go vet ./...
  go test -v -race ./...
  ```
- **بیلد یکجای همه ۸ تارگت + تولید `android/app/src/main/jniLibs/`:**
  - ویندوز: `.\scripts\build.ps1 -Version 1.0.0`
  - لینوکس/مک: `./scripts/build.sh 1.0.0`
- **CI/CD خودکار ([`.github/workflows/build.yml`](.github/workflows/build.yml)):**
  - در هر Push و PR، بررسی `gofmt`، اجرای `go vet` کراس‌پلتفرم (از جمله `-tags androidvpn`) و `go test -race ./...`.
  - بیلد هم‌زمان ۸ تارگت باینری + بیلد **Android Signed Release APK** + تولید `SHA256SUMS.txt`.
  - با پوش کردن تگ `v*`، انتشار خودکار **GitHub Release** همراه با تمام فایل‌ها و Release Notes.

---

## ساختار پروژه

```text
cmd/tgbalancer/          # نقطه ورود CLI، فلگ‌ها و Graceful Shutdown
internal/
  config/                # مدیریت، اعتبارسنجی و ذخیره اتمیک config.json (کانال‌ها و منابع وب پیش‌فرض)
  mtproto/               # پارسر سکرت (plain/dd/ee/base64)، Fake-TLS، Obfuscated2، کُدک ترنسکد، DC Map و پروب req_pq_multi
  fetcher/               # دریافت موازی t.me/s/ و لینک‌ها، تبدیل خودکار GitHub blob→raw، پروکسی SOCKS5/HTTP با Fallback
  geoip/                 # تشخیص دسته‌ای کشورها (ip-api batch) + کش محلی geoip_cache.json
  balancer/              # بالانسر MTProto (:1080)، Happy Eyeballs، امتیازدهی پینگ+سرعت، آپدیت ۶ ساعته و EventBus
  socks5/                # سرور RFC 1928 SOCKS5 (:1080) و پل تمام‌دوطرفه تلگرام با سنجش زنده سرعت
  webproxy/              # پارسر و دایلر HTTP/SOCKS5/SOCKS4a، پروب 204، بالانسر جداگانه و سرور Mixed (:1081)
  androidvpn/            # موتور VPN مخصوص اندروید (-tags androidvpn با gVisor Netstack و تحویل TUN FD)
  netutil/               # ریزالور DNS خالص Go برای اندروید
  webui/                 # REST API دوگانه + SSE + داشبورد وب embed شده (FA RTL / EN LTR)
android/                 # پروژه کامل اپلیکیشن اندروید (Kotlin + Gradle + TgVpnService + WebView Dashboard)
deploy/                  # سرویس systemd لینوکس و اسکریپت‌های نصب/اجرای Termux
scripts/                 # اسکریپت‌های کراس‌بیلد محلی (PowerShell و Bash)
```

---

## لایسنس

این پروژه تحت لایسنس [**MIT**](LICENSE) منتشر شده است.
