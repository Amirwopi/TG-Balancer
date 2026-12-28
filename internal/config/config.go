package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Strategy defines how the load balancer selects upstream MTProto proxies.
type Strategy string

const (
	StrategyLowestPing   Strategy = "lowest-ping"
	StrategyTopNWeighted Strategy = "top-n-weighted"
)

// Config holds all runtime configuration for tgbalancer.
type Config struct {
	ListenAddr             string   `json:"listen_addr"`
	WebListenAddr          string   `json:"web_listen_addr"`
	WebProxyEnabled        bool     `json:"web_proxy_enabled"`
	SocksUsername          string   `json:"socks_username,omitempty"`
	SocksPassword          string   `json:"socks_password,omitempty"`
	WebUIAddr              string   `json:"webui_addr"`
	WebUIEnabled           bool     `json:"webui_enabled"`
	ProxiesFile            string   `json:"proxies_file"`
	WebProxiesFile         string   `json:"web_proxies_file"`
	GeoIPCacheFile         string   `json:"geoip_cache_file"`
	FetchProxy             string   `json:"fetch_proxy,omitempty"` // Optional HTTP/SOCKS5 proxy (e.g. 127.0.0.1:10808) for channel fetching & GeoIP
	Channels               []string `json:"channels,omitempty"`    // Public Telegram channels (e.g. @ProxyMTProto) or raw proxy list URLs
	WebSources             []string `json:"web_sources,omitempty"` // Default HTTP/SOCKS5/SOCKS4 proxy list URLs or channels for port 1081
	Strategy               Strategy `json:"strategy"`
	TopN                   int      `json:"top_n"`
	HysteresisMs           int      `json:"hysteresis_ms"`
	RaceDelayMs            int      `json:"race_delay_ms"`                     // Staggered parallel Happy-Eyeballs dial delay (ms), 0 disables racing
	TargetSpeedMBps        float64  `json:"target_speed_mbps"`                 // Preferred minimum DL/UL throughput (MB/s), default 2.0
	PreferredCountries     []string `json:"preferred_countries,omitempty"`     // ISO-2 country codes for MTProto (:1080)
	StrictCountryFilter    bool     `json:"strict_country_filter"`             // Strict country filter for MTProto (:1080)
	WebPreferredCountries  []string `json:"web_preferred_countries,omitempty"` // ISO-2 country codes for Web SOCKS5/HTTP (:1081)
	WebStrictCountryFilter bool     `json:"web_strict_country_filter"`         // Strict country filter for Web (:1081)
	CheckIntervalSec       int      `json:"check_interval_sec"`
	CheckTimeoutMs         int      `json:"check_timeout_ms"`
	DialTimeoutMs          int      `json:"dial_timeout_ms"`
	CheckConcurrency       int      `json:"check_concurrency"`
	MaxDialAttempts        int      `json:"max_dial_attempts"`
	AutoFetchIntervalMin   int      `json:"auto_fetch_interval_min"` // Periodic auto-update interval in minutes for channels & web links (default 360 = 6h, 0 disables)
	ProbeDC                int      `json:"probe_dc"`
	AllowNonTelegramDirect bool     `json:"allow_non_telegram_direct"`
	LogLevel               string   `json:"log_level"`
}

// DefaultChannels is the built-in default list of public Telegram MTProto proxy channels.
var DefaultChannels = []string{
	"https://t.me/planB_net",
	"https://t.me/mehrosaboran",
	"https://t.me/irproxy",
	"https://t.me/ProxyDaemi",
	"https://t.me/MTProxyStar",
	"https://t.me/iran_proxi",
	"https://t.me/VIVA_Proxy",
	"https://t.me/iRoProxy",
	"https://t.me/Myporoxy",
	"https://t.me/ProxyMTProto",
}

// DefaultWebSources is the built-in default list of HTTP / SOCKS5 / SOCKS4 proxy
// sources for the port 1081 Web & general apps load balancer.
var DefaultWebSources = []string{
	"https://github.com/Amirwopi/Proxy-Pulse/blob/main/all.txt",
}

// Default returns a production-ready default configuration.
func Default() Config {
	return Config{
		ListenAddr:             "127.0.0.1:1080",
		WebListenAddr:          "127.0.0.1:1081",
		WebProxyEnabled:        true,
		WebUIAddr:              "127.0.0.1:9090",
		WebUIEnabled:           true,
		ProxiesFile:            "proxies.txt",
		WebProxiesFile:         "web_proxies.txt",
		GeoIPCacheFile:         "geoip_cache.json",
		FetchProxy:             "127.0.0.1:10808",
		Channels:               append([]string(nil), DefaultChannels...),
		WebSources:             append([]string(nil), DefaultWebSources...),
		Strategy:               StrategyLowestPing,
		TopN:                   3,
		HysteresisMs:           10,
		RaceDelayMs:            300,
		TargetSpeedMBps:        2.0,
		CheckIntervalSec:       20,
		CheckTimeoutMs:         3500,
		DialTimeoutMs:          4000,
		CheckConcurrency:       24,
		MaxDialAttempts:        3,
		AutoFetchIntervalMin:   360,
		ProbeDC:                2,
		AllowNonTelegramDirect: false,
		LogLevel:               "info",
	}
}

// Load reads a JSON config file merged over Default(). If the file does not
// exist, it returns Default() and a nil error.
func Load(path string) (Config, error) {
	cfg := Default()
	if strings.TrimSpace(path) == "" {
		return cfg, nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %q: %w", path, err)
	}

	if err := json.Unmarshal(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %q: %w", path, err)
	}

	if err := cfg.NormalizeAndValidate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// Save writes cfg atomically as pretty-printed JSON.
func Save(path string, cfg Config) error {
	if err := cfg.NormalizeAndValidate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create config dir: %w", err)
		}
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

// NormalizeAndValidate applies safe defaults and validates bounds.
func (c *Config) NormalizeAndValidate() error {
	def := Default()
	if strings.TrimSpace(c.ListenAddr) == "" {
		c.ListenAddr = def.ListenAddr
	}
	if strings.TrimSpace(c.WebListenAddr) == "" {
		c.WebListenAddr = def.WebListenAddr
	}
	if strings.TrimSpace(c.WebUIAddr) == "" {
		c.WebUIAddr = def.WebUIAddr
	}
	if strings.TrimSpace(c.ProxiesFile) == "" {
		c.ProxiesFile = def.ProxiesFile
	}
	if strings.TrimSpace(c.WebProxiesFile) == "" {
		c.WebProxiesFile = def.WebProxiesFile
	}
	if strings.TrimSpace(c.GeoIPCacheFile) == "" {
		c.GeoIPCacheFile = def.GeoIPCacheFile
	}
	c.FetchProxy = strings.TrimSpace(c.FetchProxy)
	if c.Strategy == "" {
		c.Strategy = def.Strategy
	}
	switch c.Strategy {
	case StrategyLowestPing, StrategyTopNWeighted:
	default:
		return fmt.Errorf("unsupported strategy %q (must be %q or %q)", c.Strategy, StrategyLowestPing, StrategyTopNWeighted)
	}
	if c.TopN < 1 {
		c.TopN = def.TopN
	}
	if c.TopN > 20 {
		c.TopN = 20
	}
	if c.HysteresisMs < 0 {
		c.HysteresisMs = 0
	}
	if c.RaceDelayMs < 0 {
		c.RaceDelayMs = 0
	}
	if c.RaceDelayMs > 3000 {
		c.RaceDelayMs = 3000
	}
	if c.AutoFetchIntervalMin < 0 {
		c.AutoFetchIntervalMin = 0
	}
	if c.TargetSpeedMBps < 0 {
		c.TargetSpeedMBps = 0
	}
	if c.TargetSpeedMBps > 1000 {
		c.TargetSpeedMBps = 1000
	}
	c.PreferredCountries = NormalizeCountryCodes(c.PreferredCountries)
	c.WebPreferredCountries = NormalizeCountryCodes(c.WebPreferredCountries)
	if c.CheckIntervalSec < 5 {
		c.CheckIntervalSec = 5
	}
	if c.CheckTimeoutMs < 500 {
		c.CheckTimeoutMs = 500
	}
	if c.DialTimeoutMs < 500 {
		c.DialTimeoutMs = 500
	}
	if c.CheckConcurrency < 1 {
		c.CheckConcurrency = 1
	}
	if c.CheckConcurrency > 64 {
		c.CheckConcurrency = 64
	}
	if c.MaxDialAttempts < 1 {
		c.MaxDialAttempts = 1
	}
	if c.MaxDialAttempts > 10 {
		c.MaxDialAttempts = 10
	}
	if c.ProbeDC < 1 || c.ProbeDC > 5 {
		c.ProbeDC = 2
	}
	c.LogLevel = strings.ToLower(strings.TrimSpace(c.LogLevel))
	switch c.LogLevel {
	case "", "info":
		c.LogLevel = "info"
	case "debug", "warn", "error":
	default:
		return fmt.Errorf("unsupported log_level %q", c.LogLevel)
	}
	return nil
}

// NormalizeCountryCodes uppercases, trims, and deduplicates 2-letter ISO codes.
func NormalizeCountryCodes(codes []string) []string {
	if len(codes) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(codes))
	out := make([]string, 0, len(codes))
	for _, raw := range codes {
		code := strings.ToUpper(strings.TrimSpace(raw))
		if len(code) != 2 {
			continue
		}
		if _, dup := seen[code]; dup {
			continue
		}
		seen[code] = struct{}{}
		out = append(out, code)
	}
	return out
}

func (c Config) CheckInterval() time.Duration {
	return time.Duration(c.CheckIntervalSec) * time.Second
}

func (c Config) CheckTimeout() time.Duration {
	return time.Duration(c.CheckTimeoutMs) * time.Millisecond
}

func (c Config) DialTimeout() time.Duration {
	return time.Duration(c.DialTimeoutMs) * time.Millisecond
}

func (c Config) Hysteresis() time.Duration {
	return time.Duration(c.HysteresisMs) * time.Millisecond
}

func (c Config) RaceDelay() time.Duration {
	return time.Duration(c.RaceDelayMs) * time.Millisecond
}
