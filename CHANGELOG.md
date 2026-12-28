# Changelog

All notable changes to **TG-Balancer** are documented in this file.

## [v1.0.1] - 2026-12-28

### Added
- **Real-Time Bulk Probe Progress Bar & ETA:** Clicking **Check All / تست همه** (or running large sweeps) now streams live progress every `500ms` via SSE, displaying completion percentage, tested/remaining counts, healthy/failed totals, and dynamic ETA countdown for both `:1080` and `:1081`.
- **Full Responsive Mobile & Android WebView Card Mode:** Proxy tables automatically transform into touch-friendly mobile cards on viewports `≤ 680px` with zero horizontal overflow.

### Fixed
- **Desktop Table Column Clipping:** Optimized `.workspace-grid` and table spacing so all 8 columns and all 5 row action buttons (`★ ↻ ⧉ ⏸ ✕`) stay 100% visible with zero horizontal scrolling on desktop (`1280px`–`1440px+`).
- **Cross-Platform Country Badges:** Replaced broken Windows flag emoji rendering (`IR IR`, `DE DE`) with crisp monospace ISO-2 badges (`DE`, `IR`, `NL`, `US`) across all platforms.
- **2-Tier Header, Symmetrical Pool Tabs & Single-Row Controls:** Rebalanced header, dual pool cards, compact scrollable country selector (hiding 0-healthy countries behind a toggle), and localized RTL/LTR KPI strings.

## [v1.0.0] - 2026-12-28

### Added
- **Dual-Port Architecture (`:1080` + `:1081`)**
  - **Port `127.0.0.1:1080` (Telegram MTProto Pool):** Full MTProto proxy protocol bridge (`plain`, `dd` Random Padding, `ee` Fake-TLS with Chrome-like TLS 1.3 ClientHello + X25519 + GREASE + SNI) exposing a fast RFC 1928 local SOCKS5 endpoint.
  - **Port `127.0.0.1:1081` (Web & Apps Mixed Proxy Pool):** Dedicated balancer & single-port **Mixed SOCKS5 + HTTP/HTTPS (`CONNECT`)** listener supporting upstream **HTTP**, **SOCKS5**, and **SOCKS4 / SOCKS4a** proxies.
- **Real End-to-End Health Probing & Happy-Eyeballs Racing**
  - Authentic Telegram DC handshakes (`req_pq_multi#be7e8ef1` -> verified `resPQ#05162463`) and real internet `HTTP 204` probes (`cp.cloudflare.com/generate_204` with fallback).
  - Staggered parallel Happy-Eyeballs dial racing (`race_delay_ms: 300ms`), composite scoring (`RTT + ConnectMs + Jitter + Reliability + ≥2.0 MB/s Speed Target`), circuit breaker, and `lowest-ping` / `top-n-weighted` strategies.
- **Smart Sources & 6-Hour Auto-Update**
  - Built-in 10 default public Telegram proxy channels + [`Amirwopi/Proxy-Pulse`](https://github.com/Amirwopi/Proxy-Pulse/blob/main/all.txt) (`http`, `socks5`, `socks4`), automatic GitHub `blob -> raw` conversion, EN/FA key-value extraction, and restart-safe **6-hour automatic updates** (`auto_fetch_interval_min: 360`).
- **GeoIP Country Routing & Embedded Bilingual Web Dashboard (`http://127.0.0.1:9090`)**
  - Live SSE telemetry stream, Persian RTL & English LTR UI, independent pool tabs (`:1080` and `:1081`), interactive country selectors, pin/disable/test/export/import controls, and strict same-origin CSRF protection.
- **Cross-Platform & Android-Only VPN App**
  - Static binaries for Windows (`amd64`, `arm64`), Linux (`amd64`, `arm64`, `armv7`) with `systemd` installer, Android Termux launcher, and full **Android APK** (`arm64-v8a`, `armeabi-v7a`, `x86_64`) featuring Android-only split-tunnel `TgVpnService` + gVisor Netstack (`-tags androidvpn`).
