(() => {
  "use strict";

  const I18N = {
    fa: {
      subtitle: "بالانسر هوشمند دوپورت: تلگرام (:1080) + وب و برنامه‌ها (:1081)",
      socks_output: "تلگرام",
      web_output: "وب (HTTP/SOCKS5/4)",
      open_tg: "اتصال به تلگرام",
      fetch_channels: "دریافت از کانال‌ها",
      import_proxies: "+ افزودن پروکسی",
      check_all: "تست همه",
      tab_mtproto: "پروکسی تلگرام · MTProto",
      tab_web: "پروکسی وب · HTTP / SOCKS5 / SOCKS4",
      kpi_active_route: "مسیر فعال فعلی",
      kpi_healthy: "پروکسی‌های سالم",
      kpi_speed: "سرعت لحظه‌ای دانلود / آپلود",
      kpi_traffic: "ترافیک و اتصالات",
      active_unit: "فعال",
      balancer_settings: "تنظیمات بالانسر و کیفیت سرعت",
      mode_label: "استراتژی انتخاب پروکسی",
      mode_lowest: "کمترین پینگ + Failover",
      mode_topn: "توزیع بین N برتر",
      hysteresis_label: "پایداری (ms)",
      target_speed_label: "سرعت (MB/s)",
      apply: "اعمال",
      country_selector: "انتخاب کشور مسیر خروجی",
      strict_country: "فقط کشورهای انتخابی",
      proxy_pool: "لیست پروکسی‌های MTProto (:1080)",
      web_proxy_pool: "لیست پروکسی‌های وب (:1081)",
      filter_all: "همه",
      filter_healthy: "سالم",
      filter_dead: "خراب",
      search_ph: "جستجو IP، کشور، دامنه...",
      export_healthy: "خروجی سالم‌ها",
      purge_dead: "حذف خراب‌ها",
      col_status: "وضعیت",
      col_country: "کشور",
      col_server: "سرور و پورت",
      col_type: "پروتکل / SNI",
      col_type_web: "پروتکل / احراز",
      col_ping: "پینگ MTProto",
      col_ping_web: "پینگ وب (204)",
      col_speed: "سرعت DL / UL",
      col_grade: "امتیاز",
      col_actions: "عملیات",
      empty_proxies: "هنوز پروکسی MTProto اضافه نشده است. روی «افزودن پروکسی» یا «دریافت از کانال‌ها» کلیک کنید.",
      empty_web_proxies: "هنوز پروکسی وب برای پورت 1081 پیدا نشده است. روی «دریافت از کانال‌ها» بزنید یا لیست پروکسی‌ها را اضافه کنید.",
      live_events: "رخدادهای زنده (Telemetry)",
      import_title: "افزودن لیست پروکسی (تشخیص هوشمند تلگرام و وب)",
      import_desc: "لینک‌های tg://proxy و t.me/proxy خودکار وارد پورت 1080 (تلگرام) و لینک‌های tg://socks، socks5://، socks4://، http:// و ip:port (در تب وب) وارد پورت 1081 (وب و برنامه‌ها) می‌شوند.",
      replace_list: "جایگزینی کامل لیست فعلی",
      cancel: "انصراف",
      import_and_test: "ثبت و تست فوری",
      fetch_title: "دریافت خودکار پروکسی از کانال‌های عمومی تلگرام / لینک‌ها",
      fetch_title_web: "دریافت خودکار لیست پروکسی وب (:1081 — HTTP / SOCKS5 / SOCKS4)",
      fetch_desc: "یوزرنیم کانال‌های عمومی پروکسی (مثل @ChannelName یا t.me/s/ChannelName) یا لینک لیست‌های پروکسی را وارد کنید. MTProto ها به پورت 1080 و پروکسی‌های HTTP/SOCKS5/SOCKS4 خودکار به پورت 1081 هدایت می‌شوند.",
      fetch_desc_web: "لینک لیست‌های GitHub (مثل github.com/.../blob/.../all.txt که خودکار به raw تبدیل می‌شود)، لینک مستقیم متن یا کانال‌های تلگرام پروکسی HTTP/SOCKS5/SOCKS4 را در هر خط وارد کنید.",
      fetch_proxy_label: "پروکسی دریافت (SOCKS5 / HTTP — مثلاً 127.0.0.1:10808، خالی = مستقیم)",
      auto_fetch_hours_label: "آپدیت خودکار (ساعت، 0=خاموش)",
      save_channels: "ذخیره لیست منابع در تنظیمات",
      fetch_now: "دریافت و تست پروکسی‌ها",
      all_countries: "همه کشورها",
      no_countries: "پس از تست پروکسی‌ها، کشورها به‌صورت خودکار شناسایی می‌شوند...",
      copied: "کپی شد!",
      saved: "تنظیمات ذخیره و اعمال شد",
    },
    en: {
      subtitle: "Smart Dual-Port Balancer: Telegram (:1080) + Web & Apps (:1081)",
      socks_output: "Telegram",
      web_output: "Web (HTTP/SOCKS5/4)",
      open_tg: "Open in Telegram",
      fetch_channels: "Fetch Sources",
      import_proxies: "+ Add Proxies",
      check_all: "Check All",
      tab_mtproto: "Telegram Pool · MTProto",
      tab_web: "Web Pool · HTTP / SOCKS5 / SOCKS4",
      kpi_active_route: "Active Primary Route",
      kpi_healthy: "Healthy Proxies",
      kpi_speed: "Live Download / Upload",
      kpi_traffic: "Traffic & Sessions",
      active_unit: "active",
      balancer_settings: "Balancer & Throughput Tuning",
      mode_label: "Routing Strategy",
      mode_lowest: "Lowest-Ping + Failover",
      mode_topn: "Top-N Weighted Pool",
      hysteresis_label: "Hysteresis (ms)",
      target_speed_label: "Speed (MB/s)",
      apply: "Apply",
      country_selector: "Route Country Selector",
      strict_country: "Strict Country Match",
      proxy_pool: "MTProto Proxy Pool (:1080)",
      web_proxy_pool: "Web Proxy Pool (:1081)",
      filter_all: "All",
      filter_healthy: "Healthy",
      filter_dead: "Dead",
      search_ph: "Search IP, country, SNI...",
      export_healthy: "Export Healthy",
      purge_dead: "Purge Dead",
      col_status: "Status",
      col_country: "Country",
      col_server: "Server & Port",
      col_type: "Protocol / SNI",
      col_type_web: "Protocol / Auth",
      col_ping: "MTProto Ping",
      col_ping_web: "Web Ping (204)",
      col_speed: "DL / UL Speed",
      col_grade: "Grade",
      col_actions: "Actions",
      empty_proxies: "No MTProto proxies loaded yet. Click '+ Add Proxies' or 'Fetch Sources' to begin.",
      empty_web_proxies: "No HTTP/SOCKS5/SOCKS4 web proxies for port 1081 yet. Click 'Fetch Sources' to pull the default Proxy-Pulse list or paste proxies via '+ Add Proxies'.",
      live_events: "Live Telemetry Stream",
      import_title: "Import Proxies (Auto-Routes Telegram & Web)",
      import_desc: "Paste any mix of tg://proxy / t.me/proxy (routed to :1080 Telegram) and tg://socks / socks5:// / socks4:// / http:// / ip:port (routed to :1081 Web & Apps).",
      replace_list: "Replace active pool's existing list",
      cancel: "Cancel",
      import_and_test: "Import & Probe",
      fetch_title: "Fetch Proxies from Public Telegram Channels / URLs",
      fetch_title_web: "Fetch Web Proxy Sources (:1081 — HTTP / SOCKS5 / SOCKS4)",
      fetch_desc: "Enter public Telegram channels (@ChannelName, t.me/s/ChannelName) or raw URLs. MTProto links route to :1080 and HTTP/SOCKS5/SOCKS4 links automatically route to :1081.",
      fetch_desc_web: "Enter GitHub proxy list URLs (blob links auto-convert to raw), raw text URLs, or Telegram channels carrying HTTP/SOCKS5/SOCKS4 proxies (one per line).",
      fetch_proxy_label: "Fetch Proxy (SOCKS5 / HTTP — e.g. 127.0.0.1:10808, blank = direct)",
      auto_fetch_hours_label: "Auto-Update (hours, 0=off)",
      save_channels: "Save source list in config",
      fetch_now: "Fetch & Probe",
      all_countries: "All Countries",
      no_countries: "Countries appear automatically once proxies are resolved...",
      copied: "Copied!",
      saved: "Routing settings saved",
    },
  };

  let lang = localStorage.getItem("tgbalancer_lang") || "fa";
  let activePool = localStorage.getItem("tgbalancer_pool") === "web" ? "web" : "mtproto";
  let mtState = { stats: null, countries: [], proxies: [] };
  let webState = { stats: null, countries: [], proxies: [] };

  let activeFilter = "all";
  let searchQuery = "";
  let selectedStrategy = "lowest-ping";
  let selectedCountries = new Set();
  let showDeadCountries = false;
  let formHydratedForPool = null;
  let tableRenderLimit = 200;
  let optimisticCheckPool = null;
  let optimisticCheckUntil = 0;
  let events = [];

  const $ = (id) => document.getElementById(id);

  function t(key) {
    return (I18N[lang] && I18N[lang][key]) || I18N.en[key] || key;
  }

  function currentPoolState() {
    return activePool === "web" ? webState : mtState;
  }

  function apiBase() {
    return activePool === "web" ? "/api/web" : "/api";
  }

  function formatETA(sec) {
    const s = Math.max(0, Math.round(Number(sec || 0)));
    if (s <= 0) return lang === "fa" ? "در حال اتمام..." : "finishing...";
    const m = Math.floor(s / 60);
    const r = s % 60;
    if (m > 0) {
      return lang === "fa" ? `حدود ${m} دقیقه و ${r} ثانیه مانده` : `~${m}m ${r}s left`;
    }
    return lang === "fa" ? `حدود ${r} ثانیه مانده` : `~${r}s left`;
  }

  function applyPoolChrome() {
    const isWeb = activePool === "web";
    document.body.setAttribute("data-pool", activePool);

    document.querySelectorAll(".pool-tab").forEach((btn) => {
      const active = btn.dataset.pool === activePool;
      btn.classList.toggle("active", active);
      btn.setAttribute("aria-selected", active ? "true" : "false");
    });

    document.querySelectorAll(".pool-only-mt").forEach((el) => el.classList.toggle("hidden", isWeb));
    document.querySelectorAll(".pool-only-web").forEach((el) => el.classList.toggle("hidden", !isWeb));

    if (isWeb && (activeFilter === "faketls" || activeFilter === "dd")) {
      activeFilter = "all";
    } else if (!isWeb && (activeFilter === "socks5" || activeFilter === "socks4" || activeFilter === "http")) {
      activeFilter = "all";
    }
    document.querySelectorAll(".filter-pill").forEach((b) => {
      b.classList.toggle("active", b.dataset.filter === activeFilter);
    });

    $("poolTableTitle").textContent = isWeb ? t("web_proxy_pool") : t("proxy_pool");
    $("colTypeHeader").textContent = isWeb ? t("col_type_web") : t("col_type");
    $("colPingHeader").textContent = isWeb ? t("col_ping_web") : t("col_ping");
    $("btnExportHealthy").href = isWeb ? "/api/web/proxies/export" : "/api/proxies/export";
  }

  function applyLang() {
    document.documentElement.lang = lang;
    document.documentElement.dir = lang === "fa" ? "rtl" : "ltr";
    $("btnLang").textContent = lang === "fa" ? "EN" : "فا";
    document.querySelectorAll("[data-i18n]").forEach((node) => {
      node.textContent = t(node.getAttribute("data-i18n"));
    });
    document.querySelectorAll("[data-i18n-placeholder]").forEach((node) => {
      node.setAttribute("placeholder", t(node.getAttribute("data-i18n-placeholder")));
    });
    applyPoolChrome();
    renderStats();
    renderCountries();
    renderTable();
  }

  function showToast(msg) {
    const el = $("toast");
    el.textContent = msg;
    el.classList.remove("hidden");
    clearTimeout(showToast._t);
    showToast._t = setTimeout(() => el.classList.add("hidden"), 2800);
  }

  function formatBytes(n) {
    const units = ["B", "KB", "MB", "GB", "TB"];
    let v = Number(n || 0);
    let idx = 0;
    while (v >= 1024 && idx < units.length - 1) {
      v /= 1024;
      idx++;
    }
    return `${v < 10 && idx > 0 ? v.toFixed(2) : v.toFixed(1)} ${units[idx]}`;
  }

  function formatUptime(sec) {
    const s = Math.max(0, Number(sec || 0));
    const h = Math.floor(s / 3600);
    const m = Math.floor((s % 3600) / 60);
    const r = s % 60;
    return [h, m, r].map((x) => String(x).padStart(2, "0")).join(":");
  }

  async function api(url, opts = {}) {
    const res = await fetch(url, {
      headers: { "Content-Type": "application/json", ...(opts.headers || {}) },
      ...opts,
    });
    const text = await res.text();
    let data = {};
    try {
      data = text ? JSON.parse(text) : {};
    } catch {
      data = { raw: text };
    }
    if (!res.ok) {
      throw new Error(data.error || `HTTP ${res.status}`);
    }
    return data;
  }

  function hydrateFormFromStats(st, forceNumeric = false) {
    if (!st) return;
    selectedStrategy = st.strategy || "lowest-ping";
    document.querySelectorAll(".seg-btn").forEach((b) => {
      b.classList.toggle("active", b.dataset.strategy === selectedStrategy);
    });
    selectedCountries = new Set(st.preferred_countries || []);
    $("chkStrictCountry").checked = Boolean(st.strict_country_filter);

    if (forceNumeric || formHydratedForPool !== activePool) {
      $("inputTopN").value = st.top_n || 3;
      $("inputHyst").value = st.hysteresis_ms ?? 15;
      $("inputTargetSpeed").value = st.target_speed_mbps ?? 2.0;
      formHydratedForPool = activePool;
    }
  }

  function renderProbeProgress(st) {
    const card = $("probeProgressCard");
    const btn = $("btnCheckAll");
    const pp = st && st.probe_progress ? st.probe_progress : null;
    const isOptimistic = optimisticCheckPool === activePool && Date.now() < optimisticCheckUntil;

    const hasReal = Boolean(pp && pp.total > 0);
    if (!hasReal && !isOptimistic) {
      card.classList.add("hidden");
      card.classList.remove("completed");
      btn.disabled = false;
      btn.textContent = t("check_all");
      return;
    }

    if (hasReal && pp.active) {
      optimisticCheckPool = null;
    }

    card.classList.remove("hidden");
    const poolLabel = activePool === "web"
      ? (lang === "fa" ? "پروکسی‌های وب (:1081)" : "Web proxies (:1081)")
      : (lang === "fa" ? "پروکسی‌های تلگرام (:1080)" : "Telegram proxies (:1080)");

    if (!hasReal && isOptimistic) {
      card.classList.remove("completed");
      const totalEst = st ? (st.enabled_proxies || st.total_proxies || 0) : 0;
      $("probeProgressTitle").textContent = lang === "fa"
        ? `در حال شروع تست ${poolLabel}...`
        : `Starting probe of ${poolLabel}...`;
      $("probeCountText").textContent = `0 / ${totalEst}`;
      $("probeRemainText").textContent = lang === "fa" ? `${totalEst} باقی‌مانده` : `${totalEst} remaining`;
      $("probeHealthyText").textContent = lang === "fa" ? "✓ 0 سالم" : "✓ 0 healthy";
      $("probeFailedText").textContent = lang === "fa" ? "✕ 0 خراب" : "✕ 0 failed";
      $("probeEtaText").textContent = lang === "fa" ? "محاسبه زمان..." : "calculating...";
      $("probePercentText").textContent = "0%";
      $("probeFill").style.width = "4%";
      $("probeTrack").setAttribute("aria-valuenow", "0");
      btn.disabled = true;
      btn.textContent = lang === "fa" ? "↻ در حال شروع..." : "↻ Starting...";
      return;
    }

    const pct = Math.min(100, Math.max(0, Number(pp.percent || 0)));
    const pctText = `${Math.round(pct)}%`;

    if (pp.active) {
      card.classList.remove("completed");
      $("probeProgressTitle").textContent = lang === "fa"
        ? `در حال تست ${poolLabel}...`
        : `Probing ${poolLabel}...`;
      $("probeEtaText").textContent = formatETA(pp.eta_sec);
      btn.disabled = true;
      btn.textContent = lang === "fa" ? `↻ در حال تست ${pctText}` : `↻ Probing ${pctText}`;
    } else {
      card.classList.add("completed");
      $("probeProgressTitle").textContent = lang === "fa"
        ? `✓ تست ${poolLabel} کامل شد`
        : `✓ Finished probing ${poolLabel}`;
      $("probeEtaText").textContent = lang === "fa"
        ? `زمان کل: ${Number(pp.elapsed_sec || 0).toFixed(1)} ثانیه`
        : `Completed in ${Number(pp.elapsed_sec || 0).toFixed(1)}s`;
      btn.disabled = false;
      btn.textContent = t("check_all");
    }

    $("probeCountText").textContent = `${pp.completed} / ${pp.total}`;
    $("probeRemainText").textContent = lang === "fa"
      ? `${pp.remaining} باقی‌مانده`
      : `${pp.remaining} left`;
    $("probeHealthyText").textContent = lang === "fa"
      ? `✓ ${pp.healthy} سالم`
      : `✓ ${pp.healthy} ok`;
    $("probeFailedText").textContent = lang === "fa"
      ? `✕ ${pp.failed} خراب`
      : `✕ ${pp.failed} fail`;
    $("probePercentText").textContent = pctText;
    $("probeFill").style.width = `${Math.max(pct, pp.active ? 3 : 100)}%`;
    $("probeTrack").setAttribute("aria-valuenow", String(Math.round(pct)));
  }

  function renderGlobalBar() {
    const ms = mtState.stats;
    if (ms) {
      const listen = ms.listen_addr || "127.0.0.1:1080";
      $("listenAddr").textContent = listen;
      const parts = listen.split(":");
      const host = parts.slice(0, -1).join(":") || "127.0.0.1";
      const port = parts[parts.length - 1] || "1080";
      $("tgDeepLink").href = `tg://socks?server=${encodeURIComponent(host === "0.0.0.0" ? "127.0.0.1" : host)}&port=${encodeURIComponent(port)}`;
      $("uptimeDisplay").textContent = formatUptime(ms.uptime_seconds || 0);

      $("tabCountMt").textContent = `${ms.healthy_proxies ?? 0} / ${ms.total_proxies ?? 0}`;
      const cc = ms.primary_country_code ? `[${ms.primary_country_code}] ` : "";
      $("tabMetaMt").textContent = ms.primary_address
        ? `${cc}${ms.primary_address} · ${ms.primary_rtt_ms > 0 ? Math.round(ms.primary_rtt_ms) + "ms" : "—"}`
        : "—";
    }

    const ws = webState.stats;
    const webEnabled = Boolean(ws && ws.listen_addr);
    $("webEndpointPill").classList.toggle("hidden", !webEnabled);
    if (webEnabled) {
      $("webListenAddr").textContent = ws.listen_addr;
      $("tabCountWeb").textContent = `${ws.healthy_proxies ?? 0} / ${ws.total_proxies ?? 0}`;
      const cc = ws.primary_country_code ? `[${ws.primary_country_code}] ` : "";
      const sc = ws.primary_scheme ? `${ws.primary_scheme.toUpperCase()} ` : "";
      $("tabMetaWeb").textContent = ws.primary_address
        ? `${cc}${sc}${ws.primary_address} · ${ws.primary_rtt_ms > 0 ? Math.round(ws.primary_rtt_ms) + "ms" : "—"}`
        : "—";
    } else {
      $("tabCountWeb").textContent = "0 / 0";
      $("tabMetaWeb").textContent = "—";
    }
  }

  function renderStats() {
    renderGlobalBar();
    const st = currentPoolState().stats;
    renderProbeProgress(st);

    if (!st) {
      $("kpiPrimaryAddr").textContent = "—";
      $("kpiPrimaryCC").classList.add("hidden");
      $("kpiPrimaryPing").textContent = "— ms";
      $("kpiHealthy").textContent = "0";
      $("kpiTotal").textContent = "0";
      $("kpiDead").textContent = lang === "fa" ? "0 خراب" : "0 dead";
      $("kpiChecking").textContent = lang === "fa" ? "آماده" : "idle";
      $("kpiLiveDL").textContent = "0.00";
      $("kpiLiveUL").textContent = "0.00";
      $("kpiActiveConns").textContent = "0";
      $("kpiTotalBytes").textContent = "0 B";
      $("kpiFailovers").textContent = "0";
      return;
    }

    const prefix = activePool === "web" && st.primary_scheme ? `${st.primary_scheme.toUpperCase()} ` : "";
    $("kpiPrimaryAddr").textContent = st.primary_address ? `${prefix}${st.primary_address}` : "—";
    const ccEl = $("kpiPrimaryCC");
    if (st.primary_country_code) {
      ccEl.textContent = st.primary_country_code;
      ccEl.classList.remove("hidden");
    } else {
      ccEl.classList.add("hidden");
    }
    $("kpiPrimaryPing").textContent = st.primary_rtt_ms > 0 ? `${st.primary_rtt_ms.toFixed(0)} ms` : "— ms";
    $("kpiPrimaryMode").textContent = st.strategy === "top-n-weighted" ? `top-${st.top_n} weighted` : "lowest-ping";

    $("kpiHealthy").textContent = st.healthy_proxies ?? 0;
    $("kpiTotal").textContent = st.total_proxies ?? 0;
    const deadN = st.dead_proxies ?? 0;
    const chkN = st.checking_proxies ?? 0;
    $("kpiDead").textContent = lang === "fa" ? `${deadN} خراب` : `${deadN} dead`;
    $("kpiChecking").textContent = chkN > 0
      ? (lang === "fa" ? `${chkN} در حال تست` : `${chkN} probing`)
      : (lang === "fa" ? "آماده" : "idle");

    $("kpiLiveDL").textContent = Number(st.live_download_mbps || 0).toFixed(2);
    $("kpiLiveUL").textContent = Number(st.live_upload_mbps || 0).toFixed(2);
    $("kpiTargetSpeed").textContent = Number(st.target_speed_mbps || 0).toFixed(1);

    $("kpiActiveConns").textContent = st.active_connections ?? 0;
    $("kpiTotalBytes").textContent = formatBytes((st.total_bytes_tx || 0) + (st.total_bytes_rx || 0));
    $("kpiFailovers").textContent = st.total_failovers ?? 0;

    const autoMin = Number(st.auto_fetch_interval_min || 0);
    const badge = $("autoUpdateBadge");
    if (badge) {
      if (autoMin <= 0) {
        badge.textContent = "↻ OFF";
        badge.title = lang === "fa" ? "آپدیت خودکار غیرفعال است" : "Auto-update disabled";
      } else {
        const hrs = autoMin % 60 === 0 ? `${autoMin / 60}h` : `${autoMin}m`;
        badge.textContent = `↻ ${hrs}`;
        const nextStr = st.next_fetch_at ? new Date(st.next_fetch_at).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", hour12: false }) : "—";
        badge.title = lang === "fa"
          ? `آپدیت خودکار هر ${hrs} (کانال‌ها و لینک‌ها) · بعدی: ${nextStr}`
          : `Auto-updates every ${hrs} (channels & links) · next: ${nextStr}`;
      }
    }
  }

  function renderCountries() {
    const bar = $("countryBar");
    bar.replaceChildren();

    const allBtn = document.createElement("button");
    allBtn.type = "button";
    allBtn.className = "country-pill" + (selectedCountries.size === 0 ? " selected" : "");
    allBtn.textContent = t("all_countries");
    allBtn.addEventListener("click", () => {
      selectedCountries.clear();
      saveCountries();
    });
    bar.appendChild(allBtn);

    const list = currentPoolState().countries || [];
    if (list.length === 0) {
      const hint = document.createElement("span");
      hint.className = "kpi-dim";
      hint.style.fontSize = "12px";
      hint.textContent = t("no_countries");
      bar.appendChild(hint);
      return;
    }

    const activeList = list.filter((c) => c.healthy > 0 || selectedCountries.has(c.code));
    const deadOnly = list.filter((c) => c.healthy === 0 && !selectedCountries.has(c.code));
    const visible = (showDeadCountries || activeList.length === 0) ? list : activeList;

    for (const c of visible) {
      const pill = document.createElement("button");
      pill.type = "button";
      const isSel = selectedCountries.has(c.code);
      pill.className = "country-pill" + (isSel ? " selected" : "");
      pill.title = c.name ? `${c.name} (${c.code})` : c.code;

      const cc = document.createElement("span");
      cc.className = "cc-badge cc-badge-sm";
      cc.textContent = c.code;

      const meta = document.createElement("span");
      meta.className = "c-meta ltr";
      meta.textContent = c.best_rtt_ms > 0
        ? `${c.healthy}/${c.total} · ${Math.round(c.best_rtt_ms)}ms`
        : `${c.healthy}/${c.total}`;

      pill.append(cc, meta);
      pill.addEventListener("click", () => {
        if (selectedCountries.has(c.code)) {
          selectedCountries.delete(c.code);
        } else {
          selectedCountries.add(c.code);
        }
        saveCountries();
      });
      bar.appendChild(pill);
    }

    if (deadOnly.length > 0 && activeList.length > 0) {
      const toggle = document.createElement("button");
      toggle.type = "button";
      toggle.className = "country-pill muted-pill";
      toggle.textContent = showDeadCountries
        ? (lang === "fa" ? "مخفی کردن خراب‌ها" : "Hide empty")
        : (lang === "fa" ? `+${deadOnly.length} کشور دیگر` : `+${deadOnly.length} more`);
      toggle.addEventListener("click", () => {
        showDeadCountries = !showDeadCountries;
        renderCountries();
      });
      bar.appendChild(toggle);
    }
  }

  async function saveCountries() {
    try {
      await api(`${apiBase()}/config`, {
        method: "PUT",
        body: JSON.stringify({
          preferred_countries: Array.from(selectedCountries),
          strict_country_filter: $("chkStrictCountry").checked,
        }),
      });
      renderCountries();
      showToast(t("saved"));
      refreshSnapshots();
    } catch (err) {
      showToast(err.message);
    }
  }

  function renderTable() {
    const isWeb = activePool === "web";
    const tbody = $("proxyTableBody");
    const q = searchQuery.trim().toLowerCase();
    const list = currentPoolState().proxies || [];

    const rows = list.filter((p) => {
      if (activeFilter === "healthy" && p.status !== "healthy") return false;
      if (activeFilter === "dead" && p.status !== "dead" && p.status !== "degraded") return false;
      if (!isWeb) {
        if (activeFilter === "faketls" && p.secret_type !== "faketls") return false;
        if (activeFilter === "dd" && p.secret_type !== "dd") return false;
      } else {
        if (activeFilter === "socks5" && p.scheme !== "socks5") return false;
        if (activeFilter === "socks4" && p.scheme !== "socks4") return false;
        if (activeFilter === "http" && p.scheme !== "http") return false;
      }
      if (q) {
        const hay = `${p.address} ${p.country_code || ""} ${p.country_name || ""} ${p.cloak_host || ""} ${p.scheme || ""} ${p.label || ""}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });

    tbody.replaceChildren();
    if (rows.length === 0) {
      const tr = document.createElement("tr");
      const td = document.createElement("td");
      td.colSpan = 8;
      td.className = "empty-cell";
      td.textContent = isWeb ? t("empty_web_proxies") : t("empty_proxies");
      tr.appendChild(td);
      tbody.appendChild(tr);
      return;
    }

    const base = apiBase();
    const visibleRows = rows.length > tableRenderLimit ? rows.slice(0, tableRenderLimit) : rows;

    for (const p of visibleRows) {
      const tr = document.createElement("tr");
      if (p.is_primary) tr.classList.add("row-primary");
      if (!p.enabled) tr.classList.add("row-disabled");

      // 1. Status
      const tdStatus = document.createElement("td");
      tdStatus.className = "cell-status";
      const badge = document.createElement("span");
      badge.className = `status-badge status-${p.status}`;
      const dot = document.createElement("span");
      dot.className = "dot";
      const stText = document.createElement("span");
      stText.textContent = p.checking ? "probing" : p.is_primary ? `★ ${p.status}` : p.status;
      badge.append(dot, stText);
      tdStatus.appendChild(badge);
      if (p.last_error && p.status !== "healthy") {
        const errSpan = document.createElement("span");
        errSpan.className = "subtext ltr";
        errSpan.title = p.last_error;
        errSpan.textContent = p.last_error;
        tdStatus.appendChild(errSpan);
      }

      // 2. Country (Crisp ISO-2 badge + country name — zero broken Windows flag emojis)
      const tdCountry = document.createElement("td");
      tdCountry.className = "cell-country";
      const ccChip = document.createElement("span");
      ccChip.className = "cc-badge";
      ccChip.textContent = p.country_code || "—";
      tdCountry.appendChild(ccChip);
      if (p.country_name) {
        const cSub = document.createElement("span");
        cSub.className = "subtext";
        cSub.title = p.country_name;
        cSub.textContent = p.country_name;
        tdCountry.appendChild(cSub);
      }

      // 3. Server:Port + Source Channel Label
      const tdAddr = document.createElement("td");
      tdAddr.className = "cell-server";
      const addrCode = document.createElement("span");
      addrCode.className = "mono ltr addr-main";
      addrCode.title = p.address;
      addrCode.textContent = p.address;
      tdAddr.appendChild(addrCode);
      const addrMetaParts = [];
      if (p.label) addrMetaParts.push(p.label);
      if (p.active_conns > 0 || p.total_conns > 0) {
        addrMetaParts.push(`conns ${p.active_conns}/${p.total_conns}`);
      }
      if (addrMetaParts.length > 0) {
        const cSub = document.createElement("span");
        cSub.className = "subtext mono ltr";
        cSub.title = addrMetaParts.join(" · ");
        cSub.textContent = addrMetaParts.join(" · ");
        tdAddr.appendChild(cSub);
      }

      // 4. Protocol / SNI or Auth
      const tdProto = document.createElement("td");
      tdProto.className = "cell-proto";
      const protoPill = document.createElement("span");
      if (isWeb) {
        const sc = p.scheme === "http" ? "http" : p.scheme === "socks4" ? "socks4" : "socks5";
        protoPill.className = `proto-pill proto-${sc}`;
        protoPill.textContent = sc.toUpperCase();
        tdProto.appendChild(protoPill);
        const authSub = document.createElement("span");
        authSub.className = "subtext mono ltr";
        authSub.textContent = p.masked_auth || "no-auth";
        tdProto.appendChild(authSub);
      } else {
        protoPill.className = `proto-pill proto-${p.secret_type}`;
        protoPill.textContent = p.secret_type === "faketls" ? "Fake-TLS" : p.secret_type === "dd" ? "Padded" : "Plain";
        tdProto.appendChild(protoPill);
        const sniSub = document.createElement("span");
        sniSub.className = "subtext mono ltr";
        sniSub.title = p.cloak_host || p.masked_secret;
        sniSub.textContent = p.cloak_host || p.masked_secret;
        tdProto.appendChild(sniSub);
      }

      // 5. Ping + Bar
      const tdPing = document.createElement("td");
      tdPing.className = "cell-ping";
      const wrap = document.createElement("div");
      wrap.className = "ping-bar-wrap mono ltr";
      const rtt = Number(p.rtt_ms || 0);
      const pingLine = document.createElement("span");
      if (rtt > 0 && p.status !== "dead") {
        const cls = rtt <= 120 ? "ping-fast" : rtt <= 260 ? "ping-mid" : "ping-slow";
        pingLine.className = cls;
        pingLine.textContent = `${Math.round(rtt)} ms`;
        const track = document.createElement("div");
        track.className = "ping-track";
        const fill = document.createElement("div");
        fill.className = "ping-fill";
        fill.style.width = `${Math.min(100, Math.max(8, (rtt / 400) * 100))}%`;
        fill.style.background = rtt <= 120 ? "var(--mint)" : rtt <= 260 ? "var(--amber)" : "var(--crimson)";
        track.appendChild(fill);
        wrap.append(pingLine, track);
        const sub = document.createElement("span");
        sub.className = "subtext";
        const connMs = p.connect_ms || p.tcp_ms || 0;
        sub.textContent = isWeb
          ? `Conn ${connMs}ms · TCP ${p.tcp_ms || 0}ms`
          : `Conn ${connMs}ms · ±${Math.round(p.jitter_ms || 0)}ms`;
        wrap.appendChild(sub);
      } else {
        pingLine.className = "kpi-dim";
        pingLine.textContent = "—";
        wrap.appendChild(pingLine);
      }
      tdPing.appendChild(wrap);

      // 6. Download / Upload Speed
      const tdSpeed = document.createElement("td");
      tdSpeed.className = "cell-speed mono ltr";
      const dl = Number(p.download_mbps || 0);
      const ul = Number(p.upload_mbps || 0);
      const spMain = document.createElement("div");
      spMain.style.fontSize = "11.5px";
      const spDL = document.createElement("span");
      spDL.className = "dl-col";
      spDL.textContent = dl > 0 ? `↓${dl.toFixed(2)}` : "↓—";
      const spSep = document.createTextNode(" / ");
      const spUL = document.createElement("span");
      spUL.className = "ul-col";
      spUL.textContent = ul > 0 ? `↑${ul.toFixed(2)}` : "↑—";
      spMain.append(spDL, spSep, spUL);
      tdSpeed.appendChild(spMain);
      const spSub = document.createElement("span");
      spSub.className = "subtext";
      spSub.textContent = p.peak_download_mbps > 0 ? `peak ${p.peak_download_mbps.toFixed(2)} MB/s` : formatBytes((p.bytes_tx || 0) + (p.bytes_rx || 0));
      tdSpeed.appendChild(spSub);

      // 7. Grade & Weight
      const tdGrade = document.createElement("td");
      tdGrade.className = "cell-grade";
      const g = p.grade || "-";
      const gBadge = document.createElement("span");
      const gCls = g === "A+" ? "aplus" : g === "A" ? "a" : g === "B" ? "b" : g === "C" ? "c" : "none";
      gBadge.className = `grade-badge grade-${gCls}`;
      gBadge.textContent = g;
      tdGrade.appendChild(gBadge);
      if (p.in_active_pool && p.weight_pct > 0) {
        const wSub = document.createElement("span");
        wSub.className = "subtext mono ltr";
        wSub.textContent = `${p.weight_pct.toFixed(0)}%`;
        tdGrade.appendChild(wSub);
      }

      // 8. Actions (All 5 buttons compact & always visible!)
      const tdAct = document.createElement("td");
      tdAct.className = "cell-actions";
      const actWrap = document.createElement("div");
      actWrap.className = "row-actions";

      const btnPin = makeIconBtn("★", p.pinned ? "Unpin" : "Pin as Primary", p.pinned ? "pinned" : "", async () => {
        await api(`${base}/proxies/${p.id}/pin`, { method: "POST", body: JSON.stringify({ pinned: !p.pinned }) });
        refreshSnapshots();
      });
      const btnTest = makeIconBtn("↻", "Test now", "", async () => {
        await api(`${base}/proxies/${p.id}/check`, { method: "POST" });
        refreshSnapshots();
      });
      const copyTarget = isWeb ? p.uri : p.telegram_url;
      const btnCopy = makeIconBtn("⧉", isWeb ? "Copy proxy URI" : "Copy tg://proxy", "", async () => {
        await navigator.clipboard.writeText(copyTarget || p.address);
        showToast(t("copied"));
      });
      const btnToggle = makeIconBtn(p.enabled ? "⏸" : "▶", p.enabled ? "Disable" : "Enable", "", async () => {
        await api(`${base}/proxies/${p.id}/toggle`, { method: "POST", body: JSON.stringify({ enabled: !p.enabled }) });
        refreshSnapshots();
      });
      const btnDel = makeIconBtn("✕", "Delete", "", async () => {
        await api(`${base}/proxies/${p.id}`, { method: "DELETE" });
        refreshSnapshots();
      });

      actWrap.append(btnPin, btnTest, btnCopy, btnToggle, btnDel);
      tdAct.appendChild(actWrap);

      tr.append(tdStatus, tdCountry, tdAddr, tdProto, tdPing, tdSpeed, tdGrade, tdAct);
      tbody.appendChild(tr);
    }

    if (rows.length > visibleRows.length) {
      const moreTr = document.createElement("tr");
      const moreTd = document.createElement("td");
      moreTd.colSpan = 8;
      moreTd.className = "empty-cell";
      moreTd.style.padding = "14px";
      const moreBtn = document.createElement("button");
      moreBtn.type = "button";
      moreBtn.className = "btn btn-ghost btn-sm";
      moreBtn.textContent = lang === "fa"
        ? `نمایش موارد بیشتر (${visibleRows.length} از ${rows.length})`
        : `Show more (${visibleRows.length} of ${rows.length})`;
      moreBtn.addEventListener("click", () => {
        tableRenderLimit += 300;
        renderTable();
      });
      moreTd.appendChild(moreBtn);
      moreTr.appendChild(moreTd);
      tbody.appendChild(moreTr);
    }
  }

  function makeIconBtn(symbol, title, extraCls, onClick) {
    const b = document.createElement("button");
    b.type = "button";
    b.className = "icon-btn" + (extraCls ? " " + extraCls : "");
    b.title = title;
    b.textContent = symbol;
    b.addEventListener("click", async () => {
      try {
        await onClick();
      } catch (err) {
        showToast(err.message);
      }
    });
    return b;
  }

  function renderEvents() {
    const list = $("eventList");
    list.replaceChildren();
    const recent = events.slice(-60).reverse();
    const cnt = $("eventCountChip");
    if (cnt) cnt.textContent = String(events.length);

    for (const ev of recent) {
      const item = document.createElement("div");
      item.className = `event-item ${ev.level || "info"}`;

      const top = document.createElement("div");
      top.className = "event-top ltr";
      const ts = new Date(ev.time).toLocaleTimeString([], { hour12: false });
      const left = document.createElement("span");
      left.textContent = `[${(ev.kind || "sys").toUpperCase()}]`;
      const right = document.createElement("span");
      right.textContent = ts;
      top.append(left, right);

      const msg = document.createElement("div");
      msg.className = "event-msg ltr";
      msg.textContent = ev.message;

      item.append(top, msg);
      list.appendChild(item);
    }
  }

  function onMtSnapshot(snap) {
    mtState = snap || { stats: null, countries: [], proxies: [] };
    if (activePool === "mtproto") {
      hydrateFormFromStats(mtState.stats);
      renderStats();
      renderCountries();
      renderTable();
    } else {
      renderGlobalBar();
    }
  }

  function onWebSnapshot(snap) {
    webState = snap || { stats: null, countries: [], proxies: [] };
    if (activePool === "web") {
      hydrateFormFromStats(webState.stats);
      renderStats();
      renderCountries();
      renderTable();
    } else {
      renderGlobalBar();
    }
  }

  async function refreshSnapshots() {
    try {
      const [mtSnap, webSnap] = await Promise.all([
        api("/api/snapshot"),
        api("/api/web/snapshot").catch(() => ({ stats: null, countries: [], proxies: [] })),
      ]);
      mtState = mtSnap;
      webState = webSnap;
      hydrateFormFromStats(currentPoolState().stats);
      renderStats();
      renderCountries();
      renderTable();
    } catch {
      // SSE reconnect will recover
    }
  }

  function switchPool(pool) {
    const next = pool === "web" ? "web" : "mtproto";
    if (next === activePool) return;
    activePool = next;
    tableRenderLimit = 200;
    showDeadCountries = false;
    localStorage.setItem("tgbalancer_pool", activePool);
    applyPoolChrome();
    hydrateFormFromStats(currentPoolState().stats, true);
    renderStats();
    renderCountries();
    renderTable();
  }

  function connectSSE() {
    const badge = $("sseStatus");
    const es = new EventSource("/api/events");
    es.addEventListener("open", () => {
      badge.textContent = "LIVE";
      badge.classList.remove("offline");
    });
    es.addEventListener("snapshot", (e) => {
      try {
        onMtSnapshot(JSON.parse(e.data));
      } catch {}
    });
    es.addEventListener("web_snapshot", (e) => {
      try {
        onWebSnapshot(JSON.parse(e.data));
      } catch {}
    });
    es.addEventListener("history", (e) => {
      try {
        events = JSON.parse(e.data) || [];
        renderEvents();
      } catch {}
    });
    es.addEventListener("log", (e) => {
      try {
        events.push(JSON.parse(e.data));
        if (events.length > 200) events.shift();
        renderEvents();
      } catch {}
    });
    es.addEventListener("error", () => {
      badge.textContent = "RECONNECTING";
      badge.classList.add("offline");
    });
  }

  // Event bindings
  document.querySelectorAll(".pool-tab").forEach((btn) => {
    btn.addEventListener("click", () => switchPool(btn.dataset.pool));
  });

  $("btnLang").addEventListener("click", () => {
    lang = lang === "fa" ? "en" : "fa";
    localStorage.setItem("tgbalancer_lang", lang);
    applyLang();
  });

  $("btnCopySocks").addEventListener("click", async () => {
    await navigator.clipboard.writeText($("listenAddr").textContent);
    showToast(t("copied"));
  });

  $("btnCopyWeb").addEventListener("click", async () => {
    await navigator.clipboard.writeText($("webListenAddr").textContent);
    showToast(t("copied"));
  });

  document.querySelectorAll(".seg-btn").forEach((b) => {
    b.addEventListener("click", () => {
      selectedStrategy = b.dataset.strategy;
      document.querySelectorAll(".seg-btn").forEach((x) => x.classList.toggle("active", x === b));
    });
  });

  $("chkStrictCountry").addEventListener("change", () => saveCountries());

  $("btnSaveRouting").addEventListener("click", async () => {
    try {
      await api(`${apiBase()}/config`, {
        method: "PUT",
        body: JSON.stringify({
          strategy: selectedStrategy,
          top_n: parseInt($("inputTopN").value, 10) || 3,
          hysteresis_ms: parseInt($("inputHyst").value, 10) || 15,
          target_speed_mbps: parseFloat($("inputTargetSpeed").value) || 0,
          preferred_countries: Array.from(selectedCountries),
          strict_country_filter: $("chkStrictCountry").checked,
        }),
      });
      showToast(t("saved"));
      refreshSnapshots();
    } catch (err) {
      showToast(err.message);
    }
  });

  $("btnCheckAll").addEventListener("click", async () => {
    try {
      optimisticCheckPool = activePool;
      optimisticCheckUntil = Date.now() + 8000;
      renderProbeProgress(currentPoolState().stats);
      await api(`${apiBase()}/proxies/check-all`, { method: "POST" });
      showToast(
        lang === "fa"
          ? activePool === "web"
            ? "تست همه پروکسی‌های وب (:1081) آغاز شد..."
            : "تست همه پروکسی‌های تلگرام (:1080) آغاز شد..."
          : activePool === "web"
          ? "Probing all Web proxies (:1081)..."
          : "Probing all Telegram proxies (:1080)..."
      );
      setTimeout(refreshSnapshots, 400);
    } catch (err) {
      optimisticCheckPool = null;
      renderProbeProgress(currentPoolState().stats);
      showToast(err.message);
    }
  });

  $("btnPurgeDead").addEventListener("click", async () => {
    try {
      const r = await api(`${apiBase()}/proxies/purge-dead`, { method: "POST" });
      showToast(lang === "fa" ? `${r.removed} پروکسی خراب حذف شد` : `Removed ${r.removed} dead proxies`);
      refreshSnapshots();
    } catch (err) {
      showToast(err.message);
    }
  });

  document.querySelectorAll(".filter-pill").forEach((btn) => {
    btn.addEventListener("click", () => {
      activeFilter = btn.dataset.filter;
      document.querySelectorAll(".filter-pill").forEach((b) => b.classList.toggle("active", b === btn));
      renderTable();
    });
  });

  $("searchInput").addEventListener("input", (e) => {
    searchQuery = e.target.value;
    renderTable();
  });

  // Modals
  $("btnImportModal").addEventListener("click", () => $("importModal").classList.remove("hidden"));
  $("btnFetchModal").addEventListener("click", () => {
    const isWeb = activePool === "web";
    $("fetchModalTitle").textContent = isWeb ? t("fetch_title_web") : t("fetch_title");
    $("fetchModalDesc").textContent = isWeb ? t("fetch_desc_web") : t("fetch_desc");
    const fp = (isWeb ? webState.stats?.fetch_proxy : mtState.stats?.fetch_proxy) || mtState.stats?.fetch_proxy || "127.0.0.1:10808";
    $("fetchProxyInput").value = fp;
    const autoMin = Number((isWeb ? webState.stats?.auto_fetch_interval_min : mtState.stats?.auto_fetch_interval_min) ?? 360);
    $("fetchAutoHoursInput").value = Math.round((autoMin / 60) * 10) / 10;
    const sources = isWeb
      ? (Array.isArray(webState.stats?.web_sources) ? webState.stats.web_sources : [])
      : (Array.isArray(mtState.stats?.channels) ? mtState.stats.channels : []);
    $("fetchChannelsTextarea").value = sources.join("\n");
    $("fetchStatusBox").classList.add("hidden");
    $("fetchModal").classList.remove("hidden");
  });
  document.querySelectorAll(".modal-close").forEach((b) => {
    b.addEventListener("click", () => $(b.dataset.close).classList.add("hidden"));
  });

  $("btnDoImport").addEventListener("click", async () => {
    const text = $("importTextarea").value;
    if (!text.trim()) return;
    try {
      const res = await api(`${apiBase()}/proxies/import`, {
        method: "POST",
        body: JSON.stringify({ text, replace: $("chkReplaceAll").checked }),
      });
      $("importTextarea").value = "";
      $("importModal").classList.add("hidden");
      const parts = [];
      if (activePool === "web") {
        parts.push(`+${res.added || 0} web (:1081)`);
        if (res.mt_added > 0) parts.push(`+${res.mt_added} telegram (:1080)`);
      } else {
        parts.push(`+${res.added || 0} telegram (:1080)`);
        if (res.web_added > 0) parts.push(`+${res.web_added} web (:1081)`);
      }
      parts.push(`${res.duplicates || 0} dup`);
      if (res.invalid > 0) parts.push(`${res.invalid} invalid`);
      showToast(parts.join(" · "));
      refreshSnapshots();
    } catch (err) {
      showToast(err.message);
    }
  });

  $("btnDoFetch").addEventListener("click", async () => {
    const raw = $("fetchChannelsTextarea").value;
    const sources = raw.split(/\r?\n/).map((s) => s.trim()).filter(Boolean);
    if (sources.length === 0) return;

    const isWeb = activePool === "web";
    const btn = $("btnDoFetch");
    const box = $("fetchStatusBox");
    btn.disabled = true;
    box.classList.remove("hidden");
    box.textContent = lang === "fa"
      ? (isWeb ? "در حال دریافت لیست پروکسی‌های HTTP/SOCKS5/SOCKS4..." : "در حال اتصال و استخراج پروکسی‌های تلگرام و وب از کانال‌ها...")
      : (isWeb ? "Fetching HTTP/SOCKS5/SOCKS4 web proxy lists..." : "Fetching & extracting Telegram + Web proxies...");

    try {
      const endpoint = isWeb ? "/api/web/proxies/fetch" : "/api/proxies/fetch";
      const hrsVal = parseFloat($("fetchAutoHoursInput").value);
      const autoFetchIntervalMin = Number.isFinite(hrsVal) && hrsVal >= 0 ? Math.round(hrsVal * 60) : 360;
      const res = await api(endpoint, {
        method: "POST",
        body: JSON.stringify({
          sources,
          fetch_proxy: $("fetchProxyInput").value.trim(),
          save_channels: $("chkSaveChannels").checked,
          auto_fetch_interval_min: autoFetchIntervalMin,
        }),
      });
      let summary;
      if (isWeb) {
        summary = `Sources: ${res.sources_succeeded}/${res.sources_attempted} · +${res.added} HTTP/SOCKS5/SOCKS4 (:1081) · ${res.duplicates} dup`;
      } else {
        const webTag = res.web_added > 0 ? ` · +${res.web_added} web (:1081)` : "";
        summary = `Sources: ${res.sources_succeeded}/${res.sources_attempted} · +${res.added} MTProto (:1080)${webTag} · ${res.duplicates} dup`;
      }
      if (res.errors && res.errors.length > 0) {
        summary += ` · Errors: ${res.errors.join(" | ")}`;
      }
      box.textContent = summary;
      refreshSnapshots();
    } catch (err) {
      box.textContent = err.message;
    } finally {
      btn.disabled = false;
    }
  });

  applyLang();
  refreshSnapshots();
  connectSSE();
})();
