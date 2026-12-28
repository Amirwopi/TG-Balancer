package balancer

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tgbalancer/internal/config"
	"tgbalancer/internal/fetcher"
	"tgbalancer/internal/geoip"
	"tgbalancer/internal/mtproto"
)

const (
	ewmaAlpha            = 0.30
	speedEwmaAlpha       = 0.35
	circuitFailThreshold = 2
	circuitBaseCooldown  = 15 * time.Second
	circuitMaxCooldown   = 2 * time.Minute
	topNMaxScoreRatio    = 2.5
	topNMaxScorePadding  = 60.0
)

var (
	ErrNoProxiesAvailable = errors.New("no upstream MTProto proxies available")
)

// DialFunc abstracts upstream MTProto dialing for clean unit testing.
type DialFunc func(ctx context.Context, proxy mtproto.ProxySpec, dcID int16, clientProto [4]byte) (*mtproto.UpstreamConn, error)

// ProbeFunc abstracts end-to-end MTProto health probing for clean unit testing.
type ProbeFunc func(ctx context.Context, proxy mtproto.ProxySpec, probeDC int16) (mtproto.ProbeResult, error)

// ProbeProgress reports live completion percentage, remaining count, and ETA
// during a bulk "Check All" or multi-proxy health probe sweep.
type ProbeProgress struct {
	Active     bool    `json:"active"`
	Total      int     `json:"total"`
	Completed  int     `json:"completed"`
	Remaining  int     `json:"remaining"`
	Healthy    int     `json:"healthy"`
	Failed     int     `json:"failed"`
	Percent    float64 `json:"percent"`
	ElapsedSec float64 `json:"elapsed_sec"`
	ETASec     int     `json:"eta_sec"`
}

// StatsSnapshot summarizes global balancer health, speed, country, and traffic telemetry.
type StatsSnapshot struct {
	Strategy             config.Strategy `json:"strategy"`
	TopN                 int             `json:"top_n"`
	HysteresisMs         int             `json:"hysteresis_ms"`
	RaceDelayMs          int             `json:"race_delay_ms"`
	TargetSpeedMBps      float64         `json:"target_speed_mbps"`
	PreferredCountries   []string        `json:"preferred_countries"`
	StrictCountryFilter  bool            `json:"strict_country_filter"`
	FetchProxy           string          `json:"fetch_proxy"`
	Channels             []string        `json:"channels"`
	AutoFetchIntervalMin int             `json:"auto_fetch_interval_min"`
	LastFetchAt          *time.Time      `json:"last_fetch_at,omitempty"`
	NextFetchAt          *time.Time      `json:"next_fetch_at,omitempty"`
	ListenAddr           string          `json:"listen_addr"`
	TotalProxies         int             `json:"total_proxies"`
	EnabledProxies       int             `json:"enabled_proxies"`
	HealthyProxies       int             `json:"healthy_proxies"`
	DegradedProxies      int             `json:"degraded_proxies"`
	DeadProxies          int             `json:"dead_proxies"`
	CheckingProxies      int             `json:"checking_proxies"`
	ProbeProgress        ProbeProgress   `json:"probe_progress"`
	PrimaryProxyID       string          `json:"primary_proxy_id,omitempty"`
	PrimaryAddress       string          `json:"primary_address,omitempty"`
	PrimaryCountryCode   string          `json:"primary_country_code,omitempty"`
	PrimaryCountryFlag   string          `json:"primary_country_flag,omitempty"`
	PrimaryRTTMs         float64         `json:"primary_rtt_ms"`
	PrimaryDownloadMBps  float64         `json:"primary_download_mbps"`
	PrimaryUploadMBps    float64         `json:"primary_upload_mbps"`
	ActiveConnections    int64           `json:"active_connections"`
	TotalConnections     int64           `json:"total_connections"`
	TotalFailovers       int64           `json:"total_failovers"`
	TotalBytesTX         int64           `json:"total_bytes_tx"`
	TotalBytesRX         int64           `json:"total_bytes_rx"`
	LiveDownloadMBps     float64         `json:"live_download_mbps"`
	LiveUploadMBps       float64         `json:"live_upload_mbps"`
	UptimeSeconds        int64           `json:"uptime_seconds"`
	StartedAt            time.Time       `json:"started_at"`
}

// Snapshot bundles stats, country counts, and sorted proxy views atomically for API/UI rendering.
type Snapshot struct {
	Stats     StatsSnapshot    `json:"stats"`
	Countries []CountrySummary `json:"countries"`
	Proxies   []ProxySnapshot  `json:"proxies"`
}

// RoutingUpdate holds live-editable routing and quality preferences.
type RoutingUpdate struct {
	Strategy             config.Strategy
	TopN                 int
	HysteresisMs         int
	TargetSpeedMBps      float64
	PreferredCountries   []string
	StrictCountryFilter  bool
	FetchProxy           string
	Channels             []string
	AutoFetchIntervalMin *int
}

// FetchSummary reports results from fetching public Telegram channels / URLs.
type FetchSummary struct {
	SourcesAttempted int      `json:"sources_attempted"`
	SourcesSucceeded int      `json:"sources_succeeded"`
	Added            int      `json:"added"`
	WebAdded         int      `json:"web_added"`
	Duplicates       int      `json:"duplicates"`
	Invalid          int      `json:"invalid"`
	WebProxies       int      `json:"web_proxies"`
	Errors           []string `json:"errors,omitempty"`
}

// ConnLease tracks an active client session bound to an upstream proxy.
type ConnLease struct {
	balancer *Balancer
	proxyID  string
	address  string
	released atomic.Bool
}

// ProxyID returns the ID of the leased upstream proxy.
func (l *ConnLease) ProxyID() string { return l.proxyID }

// Address returns the host:port of the leased upstream proxy.
func (l *ConnLease) Address() string { return l.address }

// RecordThroughput updates real-time Download/Upload throughput (MB/s) observed
// on this active connection for both the specific proxy and global gauges.
func (l *ConnLease) RecordThroughput(dlMBps, ulMBps float64) {
	if dlMBps <= 0 && ulMBps <= 0 {
		return
	}
	l.balancer.mu.Lock()
	if e, ok := l.balancer.entries[l.proxyID]; ok {
		if dlMBps > 0 {
			if e.DownloadMBps <= 0 {
				e.DownloadMBps = dlMBps
			} else {
				e.DownloadMBps = (1-speedEwmaAlpha)*e.DownloadMBps + speedEwmaAlpha*dlMBps
			}
			if dlMBps > e.PeakDownloadMBps {
				e.PeakDownloadMBps = dlMBps
			}
			e.SpeedSamples++
		}
		if ulMBps > 0 {
			if e.UploadMBps <= 0 {
				e.UploadMBps = ulMBps
			} else {
				e.UploadMBps = (1-speedEwmaAlpha)*e.UploadMBps + speedEwmaAlpha*ulMBps
			}
			if ulMBps > e.PeakUploadMBps {
				e.PeakUploadMBps = ulMBps
			}
			e.SpeedSamples++
		}
	}
	l.balancer.mu.Unlock()
}

// AddBytes increments live TX/RX byte counters while a connection is active.
func (l *ConnLease) AddBytes(txDelta, rxDelta int64) {
	if txDelta == 0 && rxDelta == 0 {
		return
	}
	l.balancer.totalTX.Add(txDelta)
	l.balancer.totalRX.Add(rxDelta)

	l.balancer.mu.Lock()
	if e, ok := l.balancer.entries[l.proxyID]; ok {
		e.BytesTX += txDelta
		e.BytesRX += rxDelta
	}
	l.balancer.mu.Unlock()
}

// Release finalizes connection accounting when a client session closes.
func (l *ConnLease) Release() {
	if !l.released.CompareAndSwap(false, true) {
		return
	}
	l.balancer.activeConns.Add(-1)

	l.balancer.mu.Lock()
	if e, ok := l.balancer.entries[l.proxyID]; ok {
		if e.ActiveConns > 0 {
			e.ActiveConns--
		}
	}
	l.balancer.mu.Unlock()
}

// Balancer manages a pool of MTProto proxies, measures real Telegram RTT and
// live DL/UL throughput, resolves GeoIP countries, enforces circuit breaking,
// and routes connections with automatic failover.
type Balancer struct {
	mu              sync.RWMutex
	cfg             config.Config
	entries         map[string]*ProxyEntry
	order           []string
	activePrimaryID string
	lastSavedHash   [32]byte
	hasSavedHash    bool

	geo     *geoip.Resolver
	dialFn  DialFunc
	probeFn ProbeFunc
	nowFn   func() time.Time

	events      *EventBus
	startedAt   time.Time
	lastFetchAt time.Time
	fetching    atomic.Bool
	activeConns atomic.Int64
	totalConns  atomic.Int64
	failovers   atomic.Int64
	totalTX     atomic.Int64
	totalRX     atomic.Int64

	// Live aggregate throughput sampler
	speedMu      sync.Mutex
	lastSampleAt time.Time
	lastSampleTX int64
	lastSampleRX int64
	liveDLMBps   float64
	liveULMBps   float64

	// Live bulk-probe progress tracking
	probeMu         sync.RWMutex
	probeActive     bool
	probeTotal      int
	probeCompleted  int
	probeHealthy    int
	probeFailed     int
	probeStartedAt  time.Time
	probeFinishedAt time.Time

	// triggerCheck notifies the checker goroutine when new proxies arrive.
	triggerCheck chan struct{}
	triggerGeo   chan struct{}

	// rawChannelHook receives fetched channel/list bodies so secondary pools
	// (e.g. Web SOCKS5/HTTP on :1081) can extract their proxies in a single pass.
	rawChannelHook func(text, tag string) int
}

// SetRawChannelHook registers a callback invoked on each fetched channel body
// returning how many additional proxies (e.g. SOCKS5/HTTP) were imported.
func (b *Balancer) SetRawChannelHook(fn func(text, tag string) int) {
	b.mu.Lock()
	b.rawChannelHook = fn
	b.mu.Unlock()
}

// New creates a new Balancer with the supplied configuration.
func New(cfg config.Config) *Balancer {
	_ = cfg.NormalizeAndValidate()
	now := time.Now()
	return &Balancer{
		cfg:          cfg,
		entries:      make(map[string]*ProxyEntry),
		geo:          geoip.New(cfg.GeoIPCacheFile, cfg.FetchProxy),
		dialFn:       mtproto.DialUpstream,
		probeFn:      mtproto.PingProxy,
		nowFn:        time.Now,
		events:       NewEventBus(200),
		startedAt:    now,
		lastSampleAt: now,
		triggerCheck: make(chan struct{}, 1),
		triggerGeo:   make(chan struct{}, 1),
	}
}

// Events returns the live event bus for SSE / logging subscribers.
func (b *Balancer) Events() *EventBus {
	return b.events
}

// Config returns a copy of the current balancer configuration.
func (b *Balancer) Config() config.Config {
	b.mu.RLock()
	defer b.mu.RUnlock()
	cp := b.cfg
	cp.PreferredCountries = append([]string(nil), b.cfg.PreferredCountries...)
	cp.Channels = append([]string(nil), b.cfg.Channels...)
	return cp
}

// UpdateRoutingConfig updates live balancing strategy, speed target, country filter,
// and channel fetch proxy preferences safely.
func (b *Balancer) UpdateRoutingConfig(u RoutingUpdate) error {
	switch u.Strategy {
	case config.StrategyLowestPing, config.StrategyTopNWeighted:
	default:
		return fmt.Errorf("invalid strategy %q", u.Strategy)
	}
	if u.TopN < 1 {
		u.TopN = 1
	}
	if u.TopN > 20 {
		u.TopN = 20
	}
	if u.HysteresisMs < 0 {
		u.HysteresisMs = 0
	}
	if u.TargetSpeedMBps < 0 {
		u.TargetSpeedMBps = 0
	}
	countries := config.NormalizeCountryCodes(u.PreferredCountries)
	fetchProxy := strings.TrimSpace(u.FetchProxy)

	b.mu.Lock()
	b.cfg.Strategy = u.Strategy
	b.cfg.TopN = u.TopN
	b.cfg.HysteresisMs = u.HysteresisMs
	b.cfg.TargetSpeedMBps = u.TargetSpeedMBps
	b.cfg.PreferredCountries = countries
	b.cfg.StrictCountryFilter = u.StrictCountryFilter
	b.cfg.FetchProxy = fetchProxy
	if u.Channels != nil {
		b.cfg.Channels = cleanSources(u.Channels)
	}
	if u.AutoFetchIntervalMin != nil {
		v := *u.AutoFetchIntervalMin
		if v < 0 {
			v = 0
		}
		b.cfg.AutoFetchIntervalMin = v
	}
	// Reset sticky primary if country filter changed so new selection applies immediately.
	if len(countries) > 0 && b.activePrimaryID != "" {
		if cur := b.entries[b.activePrimaryID]; cur != nil && !slices.Contains(countries, cur.CountryCode) {
			b.activePrimaryID = ""
		}
	}
	b.mu.Unlock()

	if b.geo != nil {
		b.geo.SetFetchProxy(fetchProxy)
	}

	countryLabel := "ALL"
	if len(countries) > 0 {
		countryLabel = strings.Join(countries, ",")
	}
	b.events.Publish(Event{
		Level:   "info",
		Kind:    "system",
		Message: fmt.Sprintf("Routing updated: mode=%s top_n=%d target_speed=%.1fMB/s countries=%s", u.Strategy, u.TopN, u.TargetSpeedMBps, countryLabel),
	})
	return nil
}

// FetchSources downloads proxies from public Telegram channels (@channel / t.me/s/channel)
// or raw proxy list URLs via the configured fetch proxy (e.g. 127.0.0.1:10808), imports
// them, saves proxies.txt, and starts probing immediately.
func (b *Balancer) FetchSources(ctx context.Context, sources []string, proxyOverride string) FetchSummary {
	b.mu.RLock()
	fetchProxy := strings.TrimSpace(proxyOverride)
	if fetchProxy == "" {
		fetchProxy = b.cfg.FetchProxy
	}
	proxiesFile := b.cfg.ProxiesFile
	b.mu.RUnlock()

	clean := cleanSources(sources)
	summary := FetchSummary{SourcesAttempted: len(clean)}
	if len(clean) == 0 {
		return summary
	}
	if !b.fetching.CompareAndSwap(false, true) {
		summary.Errors = append(summary.Errors, "fetch already in progress")
		return summary
	}
	defer b.fetching.Store(false)

	client := fetcher.NewHTTPClient(fetchProxy, 20*time.Second)
	defer client.CloseIdleConnections()
	var directClient *http.Client
	if fetchProxy != "" {
		directClient = fetcher.NewHTTPClient("", 15*time.Second)
		defer directClient.CloseIdleConnections()
	}

	type srcResult struct {
		src         string
		tag         string
		resolvedURL string
		rawBody     string
		parsed      mtproto.ParseResult
		pages       int
		err         error
	}
	results := make([]srcResult, len(clean))
	sem := make(chan struct{}, 5)
	var wg sync.WaitGroup

fetchLoop:
	for i, src := range clean {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			results[i] = srcResult{src: src, err: ctx.Err()}
			break fetchLoop
		}
		wg.Add(1)
		go func(idx int, source string) {
			defer wg.Done()
			defer func() { <-sem }()
			tag := fetcher.ChannelTag(source)
			body, resolvedURL, err := fetcher.FetchSource(ctx, client, source)
			if err != nil && directClient != nil && ctx.Err() == nil && !strings.Contains(strings.ToLower(resolvedURL), "t.me/") {
				if dBody, dURL, dErr := fetcher.FetchSource(ctx, directClient, source); dErr == nil {
					body = dBody
					resolvedURL = dURL
					err = nil
				}
			}
			if err != nil {
				results[idx] = srcResult{src: source, tag: tag, resolvedURL: resolvedURL, err: err}
				return
			}
			pages := 1
			combined := body
			parsed := mtproto.ExtractProxiesWithLabel(combined, tag)

			// If a Telegram channel's first page has very few proxies (e.g. text/news heavy
			// channels like @MTProxyStar or @Myporoxy), follow up to 2 older ?before= pages.
			curBody := body
			curURL := resolvedURL
			for len(parsed.Proxies) < 12 && pages < 3 && ctx.Err() == nil {
				nextURL := fetcher.ExtractBeforeURL(curBody, curURL)
				if nextURL == "" || nextURL == curURL {
					break
				}
				nextBody, nextResolved, nerr := fetcher.FetchSource(ctx, client, nextURL)
				if nerr != nil {
					break
				}
				pages++
				combined += "\n" + nextBody
				curBody = nextBody
				curURL = nextResolved
				parsed = mtproto.ExtractProxiesWithLabel(combined, tag)
			}

			results[idx] = srcResult{
				src:         source,
				tag:         tag,
				resolvedURL: resolvedURL,
				rawBody:     combined,
				parsed:      parsed,
				pages:       pages,
			}
		}(i, src)
	}
	wg.Wait()

	b.mu.RLock()
	hook := b.rawChannelHook
	b.mu.RUnlock()

	var allSpecs []mtproto.ProxySpec
	for _, r := range results {
		if r.src == "" {
			continue
		}
		if r.err != nil {
			summary.Errors = append(summary.Errors, fmt.Sprintf("%s: %v", r.src, shortErr(r.err)))
			continue
		}
		summary.SourcesSucceeded++
		summary.Duplicates += r.parsed.Duplicates
		summary.Invalid += r.parsed.Invalid
		summary.WebProxies += r.parsed.WebProxies
		allSpecs = append(allSpecs, r.parsed.Proxies...)
		webAdded := 0
		if hook != nil && r.rawBody != "" {
			webAdded = hook(r.rawBody, r.tag)
			summary.WebAdded += webAdded
		}
		b.events.Publish(Event{
			Level:   "info",
			Kind:    "fetch",
			Message: fmt.Sprintf("Fetched %s (%d MTProto, +%d Web SOCKS5/HTTP, %d page(s))", r.tag, len(r.parsed.Proxies), webAdded, r.pages),
		})
	}

	if len(allSpecs) > 0 {
		added, dups := b.importSpecs(allSpecs, false)
		summary.Added = added
		summary.Duplicates += dups
		if added > 0 && proxiesFile != "" {
			_ = b.SaveProxiesFile(proxiesFile)
		}
	}

	if summary.SourcesSucceeded > 0 {
		b.mu.Lock()
		b.lastFetchAt = b.nowFn()
		b.mu.Unlock()
	}

	b.events.Publish(Event{
		Level:   "info",
		Kind:    "fetch",
		Message: fmt.Sprintf("Channel fetch complete: %d/%d sources ok, +%d new proxies (%d dup, %d webproxy skipped)", summary.SourcesSucceeded, summary.SourcesAttempted, summary.Added, summary.Duplicates, summary.WebProxies),
	})
	return summary
}

// ImportText extracts MTProto proxies from arbitrary text (tg://proxy, t.me/proxy,
// host:port:secret, or raw Telegram posts). When replace is true, entries absent
// from the import are removed.
func (b *Balancer) ImportText(text string, replace bool) (added, duplicates, invalid int) {
	parsed := mtproto.ExtractProxies(text)
	invalid = parsed.Invalid
	added, poolDups := b.importSpecs(parsed.Proxies, replace)
	duplicates = parsed.Duplicates + poolDups
	if added > 0 {
		b.events.Publish(Event{
			Level:   "info",
			Kind:    "reload",
			Message: fmt.Sprintf("Imported %d new proxies (%d duplicates, %d invalid)", added, duplicates, invalid),
		})
	}
	return added, duplicates, invalid
}

func (b *Balancer) importSpecs(specs []mtproto.ProxySpec, replace bool) (added, duplicates int) {
	now := b.nowFn()
	keep := make(map[string]struct{}, len(specs))

	b.mu.Lock()
	for _, spec := range specs {
		id := proxyID(spec)
		keep[id] = struct{}{}
		if existing, exists := b.entries[id]; exists {
			if spec.Label != "" && existing.Spec.Label == "" {
				existing.Spec.Label = spec.Label
			}
			duplicates++
			continue
		}
		entry := &ProxyEntry{
			ID:          id,
			Spec:        spec,
			Enabled:     true,
			Status:      StatusUnknown,
			NextCheckAt: now,
		}
		if b.geo != nil {
			if info, ok := b.geo.LookupCached(spec.Host); ok {
				entry.CountryCode = info.CountryCode
				entry.CountryName = info.CountryName
				entry.ResolvedIP = info.IP
			}
		}
		b.entries[id] = entry
		b.order = append(b.order, id)
		added++
	}

	if replace {
		newOrder := make([]string, 0, len(b.order))
		for _, id := range b.order {
			if _, ok := keep[id]; ok {
				newOrder = append(newOrder, id)
			} else {
				delete(b.entries, id)
				if b.activePrimaryID == id {
					b.activePrimaryID = ""
				}
			}
		}
		b.order = newOrder
	}
	b.mu.Unlock()

	if added > 0 {
		b.notifyChecker()
		b.notifyGeo()
	}
	return added, duplicates
}

// RemoveProxy deletes a proxy from the pool.
func (b *Balancer) RemoveProxy(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.entries[id]; !ok {
		return false
	}
	delete(b.entries, id)
	for i, oid := range b.order {
		if oid == id {
			b.order = append(b.order[:i], b.order[i+1:]...)
			break
		}
	}
	if b.activePrimaryID == id {
		b.activePrimaryID = ""
	}
	return true
}

// SetEnabled enables or disables a proxy without deleting it.
func (b *Balancer) SetEnabled(id string, enabled bool) bool {
	b.mu.Lock()
	e, ok := b.entries[id]
	if !ok {
		b.mu.Unlock()
		return false
	}
	e.Enabled = enabled
	if !enabled {
		e.Status = StatusDisabled
		e.Pinned = false
		if b.activePrimaryID == id {
			b.activePrimaryID = ""
		}
	} else {
		e.Status = StatusUnknown
		e.ConsecutiveFails = 0
		e.CooldownUntil = time.Time{}
		e.NextCheckAt = b.nowFn()
	}
	b.mu.Unlock()

	if enabled {
		b.notifyChecker()
	}
	return true
}

// SetPinned pins or unpins a specific proxy as preferred primary.
func (b *Balancer) SetPinned(id string, pinned bool) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	target, ok := b.entries[id]
	if !ok {
		return false
	}
	if pinned {
		for _, e := range b.entries {
			e.Pinned = false
		}
		target.Pinned = true
		if !target.Enabled {
			target.Enabled = true
			target.Status = StatusUnknown
		}
		b.activePrimaryID = target.ID
	} else {
		target.Pinned = false
	}
	return true
}

// PurgeDead removes all proxies currently in StatusDead and returns how many were removed.
func (b *Balancer) PurgeDead() int {
	b.mu.Lock()
	defer b.mu.Unlock()

	removed := 0
	newOrder := make([]string, 0, len(b.order))
	for _, id := range b.order {
		e := b.entries[id]
		if e != nil && e.Status == StatusDead && e.Enabled {
			delete(b.entries, id)
			if b.activePrimaryID == id {
				b.activePrimaryID = ""
			}
			removed++
			continue
		}
		newOrder = append(newOrder, id)
	}
	b.order = newOrder
	return removed
}

// ExportHealthy returns newline-separated tg://proxy links for all currently
// healthy proxies sorted by composite quality score.
func (b *Balancer) ExportHealthy() string {
	snap := b.Snapshot()
	var sb strings.Builder
	for _, p := range snap.Proxies {
		if p.Enabled && p.Status == StatusHealthy {
			sb.WriteString(p.TelegramURL)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

// SaveProxiesFile persists all proxies currently in the balancer to path as
// canonical tg://proxy links atomically.
func (b *Balancer) SaveProxiesFile(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	b.mu.RLock()
	var sb strings.Builder
	sb.WriteString("# tgbalancer upstream MTProto proxy list (auto-synced)\n")
	sb.WriteString("# Supported formats: tg://proxy?..., https://t.me/proxy?..., host:port:secret\n\n")
	for _, id := range b.order {
		e := b.entries[id]
		if e == nil {
			continue
		}
		if !e.Enabled {
			sb.WriteString("# disabled: ")
		}
		sb.WriteString(e.Spec.TelegramURL())
		sb.WriteByte('\n')
	}
	content := []byte(sb.String())
	b.mu.RUnlock()

	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create proxies dir: %w", err)
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return fmt.Errorf("write temp proxies file: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace proxies file: %w", err)
	}

	hash := sha256.Sum256(content)
	b.mu.Lock()
	b.lastSavedHash = hash
	b.hasSavedHash = true
	b.mu.Unlock()
	return nil
}

// LoadProxiesFile loads proxies from disk, returning (added, removed, err).
func (b *Balancer) LoadProxiesFile(path string, replace bool) (int, int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, 0, nil
		}
		return 0, 0, fmt.Errorf("read proxies file %q: %w", path, err)
	}

	hash := sha256.Sum256(raw)
	b.mu.Lock()
	if b.hasSavedHash && b.lastSavedHash == hash {
		b.mu.Unlock()
		return 0, 0, nil
	}
	prevCount := len(b.entries)
	b.lastSavedHash = hash
	b.hasSavedHash = true
	b.mu.Unlock()

	added, _, _ := b.ImportText(string(raw), replace)

	// Restore any entries explicitly persisted as "# disabled: <proxy>".
	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(line, "# disabled:") {
			continue
		}
		spec, perr := mtproto.ParseProxyLine(strings.TrimSpace(strings.TrimPrefix(line, "# disabled:")))
		if perr != nil {
			continue
		}
		id := proxyID(spec)
		b.mu.Lock()
		if _, exists := b.entries[id]; !exists {
			b.entries[id] = &ProxyEntry{
				ID:      id,
				Spec:    spec,
				Enabled: false,
				Status:  StatusDisabled,
			}
			b.order = append(b.order, id)
		}
		b.mu.Unlock()
	}

	b.mu.RLock()
	curCount := len(b.entries)
	b.mu.RUnlock()
	removed := 0
	if replace && prevCount+added > curCount {
		removed = prevCount + added - curCount
	}
	return added, removed, nil
}

// DialWithFailover chooses upstream proxies according to the configured
// strategy (lowest-ping or top-n-weighted), country filter, and speed-first
// scoring, using staggered Happy-Eyeballs parallel racing so the fastest
// responding upstream wins immediately without waiting for slow timeouts.
func (b *Balancer) DialWithFailover(
	ctx context.Context,
	dcID int16,
	clientProto [4]byte,
) (*mtproto.UpstreamConn, *ConnLease, error) {
	b.mu.RLock()
	maxAttempts := b.cfg.MaxDialAttempts
	dialTimeout := b.cfg.DialTimeout()
	raceDelay := b.cfg.RaceDelay()
	b.mu.RUnlock()

	candidates := b.selectCandidates(maxAttempts)
	if len(candidates) == 0 {
		return nil, nil, ErrNoProxiesAvailable
	}

	// Fast serial path when only 1 candidate exists or racing is disabled.
	if len(candidates) == 1 || raceDelay <= 0 {
		return b.dialSerial(ctx, candidates, dialTimeout, dcID, clientProto)
	}

	return b.dialHappyEyeballs(ctx, candidates, dialTimeout, raceDelay, dcID, clientProto)
}

func (b *Balancer) dialSerial(
	ctx context.Context,
	candidates []candidate,
	dialTimeout time.Duration,
	dcID int16,
	clientProto [4]byte,
) (*mtproto.UpstreamConn, *ConnLease, error) {
	var lastErr error
	for idx, cand := range candidates {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		attemptCtx, cancel := context.WithTimeout(ctx, dialTimeout)
		conn, err := b.dialFn(attemptCtx, cand.Spec, dcID, clientProto)
		cancel()

		if err != nil {
			lastErr = err
			b.recordDialFailure(cand.ID, err)
			if idx+1 < len(candidates) {
				b.failovers.Add(1)
				b.events.Publish(Event{
					Level:   "warn",
					Kind:    "failover",
					ProxyID: cand.ID,
					Address: cand.Spec.Address(),
					DC:      dcID,
					Message: fmt.Sprintf("Dial failed on %s (%v); failing over to %s", cand.Spec.Address(), shortErr(err), candidates[idx+1].Spec.Address()),
				})
			}
			continue
		}

		return b.finalizeWin(cand, conn), b.newLease(cand), nil
	}
	return nil, nil, fmt.Errorf("all %d upstream attempts failed: %w", len(candidates), lastErr)
}

func (b *Balancer) dialHappyEyeballs(
	ctx context.Context,
	candidates []candidate,
	dialTimeout time.Duration,
	raceDelay time.Duration,
	dcID int16,
	clientProto [4]byte,
) (*mtproto.UpstreamConn, *ConnLease, error) {
	type outcome struct {
		idx  int
		cand candidate
		conn *mtproto.UpstreamConn
		err  error
	}

	raceCtx, raceCancel := context.WithCancel(ctx)
	defer raceCancel()

	var won atomic.Bool
	resCh := make(chan outcome, len(candidates))

	launch := func(idx int) {
		cand := candidates[idx]
		go func() {
			attemptCtx, cancel := context.WithTimeout(raceCtx, dialTimeout)
			conn, err := b.dialFn(attemptCtx, cand.Spec, dcID, clientProto)
			cancel()

			if err == nil {
				if !won.CompareAndSwap(false, true) {
					// Another candidate already won the race; close cleanly.
					if conn != nil {
						_ = conn.Close()
					}
					resCh <- outcome{idx: idx, cand: cand, err: context.Canceled}
					return
				}
				raceCancel()
			}
			resCh <- outcome{idx: idx, cand: cand, conn: conn, err: err}
		}()
	}

	nextIdx := 0
	inFlight := 0
	launch(nextIdx)
	nextIdx++
	inFlight++

	timer := time.NewTimer(raceDelay)
	defer timer.Stop()

	var lastErr error
	for inFlight > 0 {
		var timerCh <-chan time.Time
		if nextIdx < len(candidates) {
			timerCh = timer.C
		}

		select {
		case <-ctx.Done():
			raceCancel()
			return nil, nil, ctx.Err()

		case <-timerCh:
			launch(nextIdx)
			nextIdx++
			inFlight++
			if nextIdx < len(candidates) {
				timer.Reset(raceDelay)
			}

		case out := <-resCh:
			inFlight--
			if out.err == nil {
				if out.idx > 0 {
					b.failovers.Add(1)
					b.events.Publish(Event{
						Level:   "info",
						Kind:    "failover",
						ProxyID: out.cand.ID,
						Address: out.cand.Spec.Address(),
						DC:      dcID,
						Message: fmt.Sprintf("Fast-race winner #%d: %s beat slower primary", out.idx+1, out.cand.Spec.Address()),
					})
				}
				return b.finalizeWin(out.cand, out.conn), b.newLease(out.cand), nil
			}
			// Ignore synthetic cancel errors once a winner already took over.
			if !won.Load() && !errors.Is(out.err, context.Canceled) {
				lastErr = out.err
				b.recordDialFailure(out.cand.ID, out.err)
			}
			// Launch next candidate immediately on fast failure instead of waiting for timer!
			if nextIdx < len(candidates) && !won.Load() {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				launch(nextIdx)
				nextIdx++
				inFlight++
				if nextIdx < len(candidates) {
					timer.Reset(raceDelay)
				}
			}
		}
	}

	return nil, nil, fmt.Errorf("all %d upstream attempts failed: %w", len(candidates), lastErr)
}

func (b *Balancer) finalizeWin(cand candidate, conn *mtproto.UpstreamConn) *mtproto.UpstreamConn {
	var tcpDur time.Duration
	if conn != nil {
		tcpDur = conn.TCPDuration
	}
	b.recordDialSuccess(cand.ID, tcpDur)
	b.activeConns.Add(1)
	b.totalConns.Add(1)
	return conn
}

func (b *Balancer) newLease(cand candidate) *ConnLease {
	return &ConnLease{
		balancer: b,
		proxyID:  cand.ID,
		address:  cand.Spec.Address(),
	}
}

type candidate struct {
	ID    string
	Spec  mtproto.ProxySpec
	Score float64
}

// effectiveScore ranks healthy proxies by combining MTProto RTT, TCP+Handshake
// connect time, jitter, probe reliability, and real observed DL/UL speed
// against targetSpeedMBps (lower score = faster and more reliable).
func effectiveScore(e *ProxyEntry, targetSpeedMBps float64) float64 {
	rtt := e.RTTMs
	if rtt <= 0 {
		rtt = 9999.0
	}
	connectMs := float64(e.ConnectMs)
	if connectMs <= 0 {
		connectMs = float64(e.TCPMs)
	}
	// Penalize slow TCP/TLS handshakes (e.g. 1600ms TCP connect vs 95ms) alongside RTT & jitter.
	score := rtt + 0.45*connectMs + 0.8*e.JitterMs

	// Penalize flaky proxies that intermittently fail health probes.
	if e.TotalChecks >= 3 {
		rate := float64(e.SuccessChecks) / float64(e.TotalChecks)
		if rate < 0.90 {
			score += (1.0 - rate) * 200.0
		}
	}

	if targetSpeedMBps > 0 && e.SpeedSamples > 0 {
		measured := e.DownloadMBps
		if e.UploadMBps > 0 && (measured <= 0 || e.UploadMBps < measured) {
			if measured > 0 {
				measured = 0.7*measured + 0.3*e.UploadMBps
			} else {
				measured = e.UploadMBps
			}
		}
		if measured >= targetSpeedMBps {
			// Reward proven >= target MB/s proxies with a 20% score boost.
			score *= 0.80
		} else if measured > 0 {
			// Demote proxies whose sustained throughput is throttled below target.
			ratio := targetSpeedMBps / math.Max(measured, 0.15)
			score += math.Min((ratio-1.0)*70.0, 500.0)
		}
	}
	return score
}

func proxyGrade(e *ProxyEntry, targetSpeedMBps float64) string {
	if e.Status != StatusHealthy {
		return "-"
	}
	speedOK := targetSpeedMBps <= 0 || e.SpeedSamples == 0 ||
		e.DownloadMBps >= targetSpeedMBps || e.UploadMBps >= targetSpeedMBps
	connectOK := e.ConnectMs == 0 || e.ConnectMs <= 350
	switch {
	case e.RTTMs <= 95 && connectOK && speedOK:
		return "A+"
	case e.RTTMs <= 165 && (e.ConnectMs == 0 || e.ConnectMs <= 600) && speedOK:
		return "A"
	case e.RTTMs <= 280:
		return "B"
	default:
		return "C"
	}
}

func (b *Balancer) selectCandidates(limit int) []candidate {
	if limit < 1 {
		limit = 1
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.nowFn()
	preferredCountries := b.cfg.PreferredCountries
	strictCountry := b.cfg.StrictCountryFilter
	targetSpeed := b.cfg.TargetSpeedMBps

	matchesCountry := func(e *ProxyEntry) bool {
		if len(preferredCountries) == 0 {
			return true
		}
		return e.CountryCode != "" && slices.Contains(preferredCountries, e.CountryCode)
	}

	var pinned *ProxyEntry
	var healthyCountry []*ProxyEntry
	var healthyAll []*ProxyEntry
	var fallbackCountry []*ProxyEntry
	var fallbackAll []*ProxyEntry

	for _, id := range b.order {
		e := b.entries[id]
		if e == nil || !e.Enabled {
			continue
		}
		inCountry := matchesCountry(e)
		if e.Pinned && e.Status != StatusDead && now.After(e.CooldownUntil) {
			pinned = e
		}
		if e.Status == StatusHealthy && now.After(e.CooldownUntil) {
			healthyAll = append(healthyAll, e)
			if inCountry {
				healthyCountry = append(healthyCountry, e)
			}
		} else if e.Status == StatusUnknown || e.Status == StatusDegraded {
			if now.After(e.CooldownUntil) {
				fallbackAll = append(fallbackAll, e)
				if inCountry {
					fallbackCountry = append(fallbackCountry, e)
				}
			}
		}
	}

	healthy := healthyCountry
	fallback := fallbackCountry
	if len(preferredCountries) > 0 && len(healthy) == 0 && !strictCountry {
		// Graceful failover if no proxy in preferred countries is currently healthy.
		healthy = healthyAll
		if len(fallback) == 0 {
			fallback = fallbackAll
		}
	}

	// Last resort if every proxy is in cooldown/dead and not strictly filtered out.
	if len(healthy) == 0 && len(fallback) == 0 {
		for _, id := range b.order {
			e := b.entries[id]
			if e != nil && e.Enabled && (!strictCountry || matchesCountry(e)) {
				fallback = append(fallback, e)
			}
		}
	}

	sortEntriesByScore(healthy, targetSpeed)
	sortEntriesByScore(fallback, targetSpeed)

	ordered := make([]*ProxyEntry, 0, len(healthy)+len(fallback))

	if pinned != nil {
		ordered = append(ordered, pinned)
	}

	if len(healthy) > 0 {
		switch b.cfg.Strategy {
		case config.StrategyTopNWeighted:
			pool, weights := b.computeTopNPoolLocked(healthy, targetSpeed)
			if len(pool) > 0 {
				pickedIdx := weightedPickIndex(weights)
				picked := pool[pickedIdx]
				if pinned == nil || picked.ID != pinned.ID {
					ordered = append(ordered, picked)
				}
				b.activePrimaryID = healthy[0].ID
			}
			for _, e := range healthy {
				if !containsEntry(ordered, e.ID) {
					ordered = append(ordered, e)
				}
			}

		default: // StrategyLowestPing (latency + speed quality score with hysteresis)
			best := healthy[0]
			bestScore := effectiveScore(best, targetSpeed)
			chosen := best
			if b.activePrimaryID != "" && b.activePrimaryID != best.ID {
				if cur, ok := b.entries[b.activePrimaryID]; ok && cur.Enabled && cur.Status == StatusHealthy && now.After(cur.CooldownUntil) && (!strictCountry || matchesCountry(cur)) {
					if len(preferredCountries) == 0 || matchesCountry(cur) || len(healthyCountry) == 0 {
						curScore := effectiveScore(cur, targetSpeed)
						hyst := float64(b.cfg.HysteresisMs)
						if bestScore+hyst >= curScore && bestScore >= curScore*0.85 {
							chosen = cur
						}
					}
				}
			}
			if b.activePrimaryID != chosen.ID {
				prev := b.activePrimaryID
				b.activePrimaryID = chosen.ID
				if prev != "" {
					b.events.Publish(Event{
						Level:   "info",
						Kind:    "route_switch",
						ProxyID: chosen.ID,
						Address: chosen.Spec.Address(),
						RTTMs:   int64(math.Round(chosen.RTTMs)),
						Message: fmt.Sprintf("Switched primary route to %s %s (%.0fms)", geoip.CountryFlag(chosen.CountryCode), chosen.Spec.Address(), chosen.RTTMs),
					})
				}
			}
			if !containsEntry(ordered, chosen.ID) {
				ordered = append(ordered, chosen)
			}
			for _, e := range healthy {
				if !containsEntry(ordered, e.ID) {
					ordered = append(ordered, e)
				}
			}
		}
	}

	for _, e := range fallback {
		if !containsEntry(ordered, e.ID) {
			ordered = append(ordered, e)
		}
	}

	if len(ordered) > limit {
		ordered = ordered[:limit]
	}

	res := make([]candidate, len(ordered))
	for i, e := range ordered {
		res[i] = candidate{
			ID:    e.ID,
			Spec:  e.Spec,
			Score: effectiveScore(e, targetSpeed),
		}
	}
	return res
}

func (b *Balancer) computeTopNPoolLocked(sortedHealthy []*ProxyEntry, targetSpeed float64) ([]*ProxyEntry, []float64) {
	if len(sortedHealthy) == 0 {
		return nil, nil
	}
	topN := b.cfg.TopN
	if topN < 1 {
		topN = 1
	}
	bestScore := math.Max(effectiveScore(sortedHealthy[0], targetSpeed), 1.0)
	maxAllowed := bestScore*topNMaxScoreRatio + topNMaxScorePadding

	pool := make([]*ProxyEntry, 0, min(topN, len(sortedHealthy)))
	weights := make([]float64, 0, min(topN, len(sortedHealthy)))
	for _, e := range sortedHealthy {
		if len(pool) >= topN {
			break
		}
		sc := effectiveScore(e, targetSpeed)
		if len(pool) > 0 && sc > maxAllowed {
			break
		}
		w := 1.0 / math.Pow(math.Max(sc, 10.0), 1.5)
		pool = append(pool, e)
		weights = append(weights, w)
	}
	return pool, weights
}

func weightedPickIndex(weights []float64) int {
	if len(weights) <= 1 {
		return 0
	}
	total := 0.0
	for _, w := range weights {
		total += w
	}
	if total <= 0 {
		return 0
	}
	r := rand.Float64() * total
	acc := 0.0
	for i, w := range weights {
		acc += w
		if r <= acc {
			return i
		}
	}
	return len(weights) - 1
}

func (b *Balancer) recordDialSuccess(id string, tcpDur time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e, ok := b.entries[id]; ok {
		e.ActiveConns++
		e.TotalConns++
		e.ConsecutiveFails = 0
		e.CooldownUntil = time.Time{}
		e.LastError = ""
		if tcpDur > 0 && e.TCPMs == 0 {
			e.TCPMs = tcpDur.Milliseconds()
		}
	}
}

func (b *Balancer) recordDialFailure(id string, err error) {
	now := b.nowFn()
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.entries[id]
	if !ok {
		return
	}
	e.ConsecutiveFails++
	e.LastError = shortErr(err)
	if e.ConsecutiveFails >= circuitFailThreshold {
		shift := min(e.ConsecutiveFails-circuitFailThreshold, 3)
		cooldown := circuitBaseCooldown << shift
		if cooldown > circuitMaxCooldown {
			cooldown = circuitMaxCooldown
		}
		e.CooldownUntil = now.Add(cooldown)
		if e.Status == StatusHealthy {
			e.Status = StatusDegraded
		}
		if b.activePrimaryID == id {
			b.activePrimaryID = ""
		}
		e.NextCheckAt = now.Add(cooldown)
	}
}

func (b *Balancer) sampleGlobalSpeed() (dlMBps, ulMBps float64) {
	b.speedMu.Lock()
	defer b.speedMu.Unlock()

	now := time.Now()
	curTX := b.totalTX.Load()
	curRX := b.totalRX.Load()
	dt := now.Sub(b.lastSampleAt).Seconds()
	if dt >= 0.8 {
		rxDelta := curRX - b.lastSampleRX
		txDelta := curTX - b.lastSampleTX
		if rxDelta < 0 {
			rxDelta = 0
		}
		if txDelta < 0 {
			txDelta = 0
		}
		b.liveDLMBps = float64(rxDelta) / (1024 * 1024) / dt
		b.liveULMBps = float64(txDelta) / (1024 * 1024) / dt
		b.lastSampleAt = now
		b.lastSampleTX = curTX
		b.lastSampleRX = curRX
	}
	return math.Round(b.liveDLMBps*100) / 100, math.Round(b.liveULMBps*100) / 100
}

// Snapshot returns an immutable point-in-time view of balancer state for the UI/API.
func (b *Balancer) Snapshot() Snapshot {
	liveDL, liveUL := b.sampleGlobalSpeed()

	b.mu.RLock()
	defer b.mu.RUnlock()

	now := b.nowFn()
	targetSpeed := b.cfg.TargetSpeedMBps
	preferredCountries := b.cfg.PreferredCountries

	var healthyAll []*ProxyEntry
	var healthyFiltered []*ProxyEntry
	for _, id := range b.order {
		e := b.entries[id]
		if e != nil && e.Enabled && e.Status == StatusHealthy && now.After(e.CooldownUntil) {
			healthyAll = append(healthyAll, e)
			if len(preferredCountries) == 0 || slices.Contains(preferredCountries, e.CountryCode) {
				healthyFiltered = append(healthyFiltered, e)
			}
		}
	}
	activeHealthy := healthyFiltered
	if len(activeHealthy) == 0 && !b.cfg.StrictCountryFilter {
		activeHealthy = healthyAll
	}
	sortEntriesByScore(activeHealthy, targetSpeed)

	inPool := make(map[string]float64)
	primaryID := b.activePrimaryID
	if primaryID != "" {
		if cur, ok := b.entries[primaryID]; !ok || !cur.Enabled || cur.Status != StatusHealthy {
			primaryID = ""
		}
	}
	if primaryID == "" && len(activeHealthy) > 0 {
		primaryID = activeHealthy[0].ID
	}

	if b.cfg.Strategy == config.StrategyTopNWeighted && len(activeHealthy) > 0 {
		pool, weights := b.computeTopNPoolLocked(activeHealthy, targetSpeed)
		totalW := 0.0
		for _, w := range weights {
			totalW += w
		}
		for i, e := range pool {
			if totalW > 0 {
				inPool[e.ID] = math.Round((weights[i]/totalW)*1000) / 10
			}
		}
	} else if primaryID != "" {
		inPool[primaryID] = 100.0
	}

	var lastFetchPtr, nextFetchPtr *time.Time
	if !b.lastFetchAt.IsZero() {
		t := b.lastFetchAt
		lastFetchPtr = &t
		if b.cfg.AutoFetchIntervalMin > 0 {
			nt := t.Add(time.Duration(b.cfg.AutoFetchIntervalMin) * time.Minute)
			nextFetchPtr = &nt
		}
	} else if b.cfg.AutoFetchIntervalMin > 0 {
		nt := b.startedAt.Add(time.Duration(b.cfg.AutoFetchIntervalMin) * time.Minute)
		nextFetchPtr = &nt
	}

	stats := StatsSnapshot{
		Strategy:             b.cfg.Strategy,
		TopN:                 b.cfg.TopN,
		HysteresisMs:         b.cfg.HysteresisMs,
		RaceDelayMs:          b.cfg.RaceDelayMs,
		TargetSpeedMBps:      b.cfg.TargetSpeedMBps,
		PreferredCountries:   append([]string(nil), b.cfg.PreferredCountries...),
		StrictCountryFilter:  b.cfg.StrictCountryFilter,
		FetchProxy:           b.cfg.FetchProxy,
		Channels:             append([]string(nil), b.cfg.Channels...),
		AutoFetchIntervalMin: b.cfg.AutoFetchIntervalMin,
		LastFetchAt:          lastFetchPtr,
		NextFetchAt:          nextFetchPtr,
		ListenAddr:           b.cfg.ListenAddr,
		TotalProxies:         len(b.entries),
		ProbeProgress:        b.probeProgressSnapshot(),
		PrimaryProxyID:       primaryID,
		ActiveConnections:    b.activeConns.Load(),
		TotalConnections:     b.totalConns.Load(),
		TotalFailovers:       b.failovers.Load(),
		TotalBytesTX:         b.totalTX.Load(),
		TotalBytesRX:         b.totalRX.Load(),
		LiveDownloadMBps:     liveDL,
		LiveUploadMBps:       liveUL,
		UptimeSeconds:        int64(time.Since(b.startedAt).Seconds()),
		StartedAt:            b.startedAt,
	}

	if primaryID != "" {
		if p, ok := b.entries[primaryID]; ok {
			stats.PrimaryAddress = p.Spec.Address()
			stats.PrimaryCountryCode = p.CountryCode
			stats.PrimaryCountryFlag = geoip.CountryFlag(p.CountryCode)
			stats.PrimaryRTTMs = math.Round(p.RTTMs*10) / 10
			stats.PrimaryDownloadMBps = math.Round(p.DownloadMBps*100) / 100
			stats.PrimaryUploadMBps = math.Round(p.UploadMBps*100) / 100
		}
	}

	countryMap := make(map[string]*CountrySummary)
	proxies := make([]ProxySnapshot, 0, len(b.order))
	for _, id := range b.order {
		e := b.entries[id]
		if e == nil {
			continue
		}
		if e.Enabled {
			stats.EnabledProxies++
		}
		if e.Checking {
			stats.CheckingProxies++
		}
		switch e.Status {
		case StatusHealthy:
			stats.HealthyProxies++
		case StatusDegraded:
			stats.DegradedProxies++
		case StatusDead:
			stats.DeadProxies++
		}

		if e.CountryCode != "" {
			cs, ok := countryMap[e.CountryCode]
			if !ok {
				cs = &CountrySummary{
					Code:     e.CountryCode,
					Name:     e.CountryName,
					Flag:     geoip.CountryFlag(e.CountryCode),
					Selected: slices.Contains(preferredCountries, e.CountryCode),
				}
				countryMap[e.CountryCode] = cs
			}
			cs.Total++
			if e.Status == StatusHealthy && e.Enabled {
				cs.Healthy++
				if cs.BestRTTMs == 0 || (e.RTTMs > 0 && e.RTTMs < cs.BestRTTMs) {
					cs.BestRTTMs = math.Round(e.RTTMs*10) / 10
				}
			}
		}

		var rate float64
		if e.TotalChecks > 0 {
			rate = math.Round((float64(e.SuccessChecks)/float64(e.TotalChecks))*1000) / 10
		}
		var lc, ls *time.Time
		if !e.LastChecked.IsZero() {
			t := e.LastChecked
			lc = &t
		}
		if !e.LastSuccess.IsZero() {
			t := e.LastSuccess
			ls = &t
		}
		weightPct, inActive := inPool[e.ID]
		sc := effectiveScore(e, targetSpeed)
		if e.Status != StatusHealthy {
			sc = 0
		}
		meetsSpeed := targetSpeed <= 0 || e.SpeedSamples == 0 ||
			e.DownloadMBps >= targetSpeed || e.UploadMBps >= targetSpeed

		proxies = append(proxies, ProxySnapshot{
			ID:               e.ID,
			Host:             e.Spec.Host,
			Port:             e.Spec.Port,
			Address:          e.Spec.Address(),
			Label:            e.Spec.Label,
			SecretType:       e.Spec.Secret.Type,
			CloakHost:        e.Spec.Secret.CloakHost,
			MaskedSecret:     e.Spec.Secret.Masked(),
			TelegramURL:      e.Spec.TelegramURL(),
			CountryCode:      e.CountryCode,
			CountryName:      e.CountryName,
			CountryFlag:      geoip.CountryFlag(e.CountryCode),
			ResolvedIP:       e.ResolvedIP,
			Enabled:          e.Enabled,
			Pinned:           e.Pinned,
			IsPrimary:        e.ID == primaryID,
			InActivePool:     inActive,
			WeightPct:        weightPct,
			Status:           e.Status,
			Checking:         e.Checking,
			RTTMs:            math.Round(e.RTTMs*10) / 10,
			JitterMs:         math.Round(e.JitterMs*10) / 10,
			LastRTTMs:        e.LastRTTMs,
			TCPMs:            e.TCPMs,
			HandshakeMs:      e.HandshakeMs,
			ConnectMs:        e.ConnectMs,
			DownloadMBps:     math.Round(e.DownloadMBps*100) / 100,
			UploadMBps:       math.Round(e.UploadMBps*100) / 100,
			PeakDownloadMBps: math.Round(e.PeakDownloadMBps*100) / 100,
			PeakUploadMBps:   math.Round(e.PeakUploadMBps*100) / 100,
			MeetsSpeedTarget: meetsSpeed,
			Score:            math.Round(sc*10) / 10,
			Grade:            proxyGrade(e, targetSpeed),
			TotalChecks:      e.TotalChecks,
			SuccessChecks:    e.SuccessChecks,
			SuccessRate:      rate,
			ConsecutiveFails: e.ConsecutiveFails,
			ActiveConns:      e.ActiveConns,
			TotalConns:       e.TotalConns,
			BytesTX:          e.BytesTX,
			BytesRX:          e.BytesRX,
			LastChecked:      lc,
			LastSuccess:      ls,
			LastError:        e.LastError,
			InCooldown:       now.Before(e.CooldownUntil),
		})
	}

	sort.SliceStable(proxies, func(i, j int) bool {
		if proxies[i].Pinned != proxies[j].Pinned {
			return proxies[i].Pinned
		}
		ri, rj := statusRank(proxies[i].Status), statusRank(proxies[j].Status)
		if ri != rj {
			return ri < rj
		}
		if proxies[i].Status == StatusHealthy {
			if proxies[i].Score != proxies[j].Score {
				return proxies[i].Score < proxies[j].Score
			}
			if proxies[i].RTTMs != proxies[j].RTTMs {
				return proxies[i].RTTMs < proxies[j].RTTMs
			}
		}
		return proxies[i].Address < proxies[j].Address
	})

	countries := make([]CountrySummary, 0, len(countryMap))
	for _, cs := range countryMap {
		countries = append(countries, *cs)
	}
	sort.Slice(countries, func(i, j int) bool {
		if countries[i].Healthy != countries[j].Healthy {
			return countries[i].Healthy > countries[j].Healthy
		}
		if countries[i].Total != countries[j].Total {
			return countries[i].Total > countries[j].Total
		}
		return countries[i].Code < countries[j].Code
	})

	return Snapshot{
		Stats:     stats,
		Countries: countries,
		Proxies:   proxies,
	}
}

func (b *Balancer) notifyChecker() {
	select {
	case b.triggerCheck <- struct{}{}:
	default:
	}
}

func (b *Balancer) notifyGeo() {
	select {
	case b.triggerGeo <- struct{}{}:
	default:
	}
}

func statusRank(s ProxyStatus) int {
	switch s {
	case StatusHealthy:
		return 0
	case StatusDegraded:
		return 1
	case StatusUnknown:
		return 2
	case StatusDead:
		return 3
	case StatusDisabled:
		return 4
	default:
		return 5
	}
}

func sortEntriesByScore(entries []*ProxyEntry, targetSpeed float64) {
	sort.Slice(entries, func(i, j int) bool {
		si := effectiveScore(entries[i], targetSpeed)
		sj := effectiveScore(entries[j], targetSpeed)
		if si != sj {
			return si < sj
		}
		if entries[i].ActiveConns != entries[j].ActiveConns {
			return entries[i].ActiveConns < entries[j].ActiveConns
		}
		return entries[i].ID < entries[j].ID
	})
}

func containsEntry(list []*ProxyEntry, id string) bool {
	for _, e := range list {
		if e.ID == id {
			return true
		}
	}
	return false
}

func cleanSources(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		key := strings.ToLower(s)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, s)
	}
	return out
}

func shortErr(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if len(s) > 120 {
		return s[:120] + "..."
	}
	return s
}
