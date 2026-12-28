package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"sync"
	"syscall"

	"tgbalancer/internal/androidvpn"
	"tgbalancer/internal/balancer"
	"tgbalancer/internal/config"
	"tgbalancer/internal/netutil"
	"tgbalancer/internal/socks5"
	"tgbalancer/internal/webproxy"
	"tgbalancer/internal/webui"
)

var (
	version   = "1.0.0"
	commit    = "dev"
	buildDate = "unknown"
)

func main() {
	var (
		configPath     = flag.String("config", "config.json", "Path to JSON config file")
		proxiesFile    = flag.String("proxies", "", "Override path to MTProto proxies file (default: proxies.txt)")
		webProxiesFile = flag.String("web-proxies", "", "Override path to Web SOCKS5/HTTP proxies file (default: web_proxies.txt)")
		listenAddr     = flag.String("listen", "", "Override Telegram SOCKS5 listen address (default 127.0.0.1:1080)")
		webListenAddr  = flag.String("web-listen", "", "Override Web mixed SOCKS5/HTTP listen address (default 127.0.0.1:1081)")
		noWebProxy     = flag.Bool("no-web-proxy", false, "Disable the port 1081 Web SOCKS5/HTTP balancer")
		webuiAddr      = flag.String("webui", "", "Override Web UI listen address (default 127.0.0.1:9090)")
		noWebUI        = flag.Bool("no-webui", false, "Disable the embedded Web Dashboard")
		strategyFlag   = flag.String("strategy", "", "Override balancing strategy: lowest-ping | top-n-weighted")
		topNFlag       = flag.Int("top-n", 0, "Override Top-N pool size for top-n-weighted strategy")
		targetSpeed    = flag.Float64("target-speed", -1, "Override preferred minimum DL/UL speed in MB/s (default 2.0)")
		countriesFlag  = flag.String("countries", "", "Comma-separated ISO-2 preferred countries for MTProto (e.g. DE,NL,FI)")
		fetchProxyFlag = flag.String("fetch-proxy", "", "Override HTTP/SOCKS5 proxy for channel fetching & GeoIP (e.g. 127.0.0.1:10808)")
		fetchSources   = flag.String("fetch", "", "Comma-separated public Telegram channels (@chan) or proxy list URLs to fetch on startup")
		autoFetchHours = flag.Float64("auto-fetch-hours", -1, "Auto-update interval in hours for channels & web links (default 6, 0 disables)")
		tunSockPath    = flag.String("tun-sock", "", "Android VPN only: Unix domain socket path for receiving VpnService TUN fd")
		tunFD          = flag.Int("tun-fd", -1, "Android VPN only: direct TUN file descriptor")
		tunMTU         = flag.Uint("tun-mtu", 1500, "Android VPN only: TUN interface MTU")
		showVersion    = flag.Bool("version", false, "Print version and exit")
	)
	flag.Parse()

	if *showVersion {
		fmt.Printf("tgbalancer %s (%s/%s, commit=%s, built=%s)\n", version, runtime.GOOS, runtime.GOARCH, commit, buildDate)
		return
	}

	dnsServers := netutil.InitPlatformDNS()

	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	if *proxiesFile != "" {
		cfg.ProxiesFile = *proxiesFile
	}
	if *webProxiesFile != "" {
		cfg.WebProxiesFile = *webProxiesFile
	}
	if *listenAddr != "" {
		cfg.ListenAddr = *listenAddr
	}
	if *webListenAddr != "" {
		cfg.WebListenAddr = *webListenAddr
	}
	if *noWebProxy {
		cfg.WebProxyEnabled = false
	}
	if *webuiAddr != "" {
		cfg.WebUIAddr = *webuiAddr
	}
	if *noWebUI {
		cfg.WebUIEnabled = false
	}
	if *strategyFlag != "" {
		cfg.Strategy = config.Strategy(*strategyFlag)
	}
	if *topNFlag > 0 {
		cfg.TopN = *topNFlag
	}
	if *targetSpeed >= 0 {
		cfg.TargetSpeedMBps = *targetSpeed
	}
	if *countriesFlag != "" {
		cfg.PreferredCountries = strings.Split(*countriesFlag, ",")
	}
	if *fetchProxyFlag != "" {
		cfg.FetchProxy = *fetchProxyFlag
	}
	if *autoFetchHours >= 0 {
		cfg.AutoFetchIntervalMin = int(*autoFetchHours * 60)
	}
	if err := cfg.NormalizeAndValidate(); err != nil {
		fmt.Fprintf(os.Stderr, "invalid config: %v\n", err)
		os.Exit(1)
	}

	logger := newLogger(cfg.LogLevel)
	if len(dnsServers) > 0 {
		logger.Info("Configured fallback DNS resolver for Android/Linux", "servers", strings.Join(dnsServers, ","))
	}
	logger.Info("Starting tgbalancer",
		"version", version,
		"platform", runtime.GOOS+"/"+runtime.GOARCH,
		"telegram_socks5", cfg.ListenAddr,
		"web_mixed_proxy", cfg.WebListenAddr,
		"webui", cfg.WebUIAddr,
		"strategy", cfg.Strategy,
		"race_delay_ms", cfg.RaceDelayMs,
		"target_speed_mbps", cfg.TargetSpeedMBps,
		"auto_fetch_hours", float64(cfg.AutoFetchIntervalMin)/60.0,
	)

	bal := balancer.New(cfg)
	var webBal *webproxy.Balancer
	if cfg.WebProxyEnabled {
		webBal = webproxy.New(cfg, bal.Events())
		// Smart dual-extraction: every fetched Telegram channel / URL automatically feeds
		// any SOCKS5 / HTTP proxies straight into the port 1081 Web balancer!
		bal.SetRawChannelHook(func(text, tag string) int {
			added, _, _ := webBal.ImportText(text, tag, false, false)
			if added > 0 && cfg.WebProxiesFile != "" {
				_ = webBal.SaveProxiesFile(cfg.WebProxiesFile)
			}
			return added
		})
	}

	if added, _, err := bal.LoadProxiesFile(cfg.ProxiesFile, false); err != nil {
		logger.Warn("Could not load initial MTProto proxies file", "file", cfg.ProxiesFile, "err", err)
	} else {
		logger.Info("Loaded MTProto proxies (:1080)", "file", cfg.ProxiesFile, "count", added)
	}

	if webBal != nil {
		if wAdded, _, err := webBal.LoadProxiesFile(cfg.WebProxiesFile, false); err != nil {
			logger.Warn("Could not load initial Web proxies file", "file", cfg.WebProxiesFile, "err", err)
		} else {
			logger.Info("Loaded Web SOCKS5/HTTP proxies (:1081)", "file", cfg.WebProxiesFile, "count", wAdded)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var initialSources []string
	if *fetchSources != "" {
		for _, s := range strings.Split(*fetchSources, ",") {
			if t := strings.TrimSpace(s); t != "" {
				initialSources = append(initialSources, t)
			}
		}
	} else if len(cfg.Channels) > 0 && bal.Snapshot().Stats.TotalProxies == 0 {
		initialSources = append(initialSources, cfg.Channels...)
	}

	if (*tunSockPath != "" || *tunFD >= 0) && !androidvpn.Supported {
		fmt.Fprintln(os.Stderr, androidvpn.ErrUnsupported)
		os.Exit(1)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 4)

	if len(initialSources) > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := bal.FetchSources(ctx, initialSources, cfg.FetchProxy)
			logger.Info("Startup channel fetch complete",
				"succeeded", res.SourcesSucceeded,
				"attempted", res.SourcesAttempted,
				"mtproto_added", res.Added,
				"web_added", res.WebAdded,
			)
		}()
	}

	if webBal != nil && len(cfg.WebSources) > 0 && webBal.Snapshot().Stats.TotalProxies == 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := webBal.FetchSources(ctx, cfg.WebSources, cfg.FetchProxy)
			logger.Info("Startup web proxy sources fetch complete",
				"succeeded", res.SourcesSucceeded,
				"attempted", res.SourcesAttempted,
				"web_added", res.Added,
			)
		}()
	}

	// 1. Background health checkers, GeoIP resolvers, and file hot-reloaders.
	wg.Add(1)
	go func() {
		defer wg.Done()
		bal.RunBackground(ctx, cfg.ProxiesFile)
	}()

	if webBal != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			webBal.RunBackground(ctx, cfg.WebProxiesFile)
		}()
	}

	// 2. Port 1080: Telegram MTProto -> Local SOCKS5 bridge.
	socksSrv := socks5.New(cfg.ListenAddr, cfg.SocksUsername, cfg.SocksPassword, bal, logger)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := socksSrv.ListenAndServe(ctx); err != nil && !errors.Is(err, context.Canceled) {
			errCh <- fmt.Errorf("telegram socks5 server: %w", err)
		}
	}()

	// 2b. Port 1081: Web / General Apps Mixed SOCKS5 + HTTP/HTTPS balancer.
	if webBal != nil {
		webSrv := webproxy.NewServer(cfg.WebListenAddr, cfg.SocksUsername, cfg.SocksPassword, webBal, logger)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := webSrv.ListenAndServe(ctx); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- fmt.Errorf("web proxy server: %w", err)
			}
		}()
	}

	// 2c. Android-only VPN TUN netstack engine (compiled exclusively with -tags androidvpn).
	if androidvpn.Supported && (*tunSockPath != "" || *tunFD >= 0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			opts := androidvpn.Options{
				TunSockPath: *tunSockPath,
				TunFD:       *tunFD,
				MTU:         uint32(*tunMTU),
			}
			if err := androidvpn.Run(ctx, opts, socksSrv.BridgeTelegramConn, logger); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- fmt.Errorf("android vpn engine: %w", err)
			}
		}()
	}

	// 3. Port 9090: Dual-Pool Embedded Web Dashboard & Control API.
	if cfg.WebUIEnabled {
		uiSrv := webui.New(cfg.WebUIAddr, *configPath, bal, webBal, logger)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := uiSrv.ListenAndServe(ctx); err != nil && !errors.Is(err, context.Canceled) {
				errCh <- fmt.Errorf("webui server: %w", err)
			}
		}()
	}

	select {
	case <-ctx.Done():
		logger.Info("Shutdown signal received; draining active connections...")
	case fatalErr := <-errCh:
		logger.Error("Fatal server error", "err", fatalErr)
		stop()
	}

	wg.Wait()
	logger.Info("tgbalancer stopped cleanly")
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
}
