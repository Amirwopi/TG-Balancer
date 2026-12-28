package webproxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tgbalancer/internal/balancer"
	"tgbalancer/internal/config"
	"tgbalancer/internal/fetcher"
	"tgbalancer/internal/geoip"
)

const (
	ewmaAlpha            = 0.30
	speedEwmaAlpha       = 0.35
	circuitFailThreshold = 2
	circuitBaseCooldown  = 15 * time.Second
	circuitMaxCooldown   = 2 * time.Minute
	maxDeadBackoff       = 5 * time.Minute
	topNMaxScoreRatio    = 2.5
	topNMaxScorePadding  = 60.0
)

var ErrNoWebProxiesAvailable = errors.New("no upstream SOCKS5/HTTP web proxies available")

// DialFunc abstracts upstream web proxy dialing for clean unit tests.
type DialFunc func(ctx context.Context, spec Spec, targetAddr string) (DialResult, error)

// ProbeFunc abstracts upstream web proxy health probing for clean unit tests.
type ProbeFunc func(ctx context.Context, spec Spec) (ProbeResult, error)

// Entry tracks live state for one upstream SOCKS5 or HTTP proxy.
type Entry struct {
	ID               string
	Spec             Spec
	Enabled          bool
	Pinned           bool
	Status           balancer.ProxyStatus
	CountryCode      string
	CountryName      string
	ResolvedIP       string
	RTTMs            float64
	LastRTTMs        int64
	TCPMs            int64
	HandshakeMs      int64
	ConnectMs        int64
	DownloadMBps     float64
	UploadMBps       float64
	PeakDownloadMBps float64
	PeakUploadMBps   float64
	SpeedSamples     int64
	TotalChecks      int64
	SuccessChecks    int64
	ConsecutiveFails int
	ActiveConns      int64
	TotalConns       int64
	BytesTX          int64
	BytesRX          int64
	LastChecked      time.Time
	LastSuccess      time.Time
	LastError        string
	CooldownUntil    time.Time
	NextCheckAt      time.Time
	Checking         bool
}

// ProxySnapshot is the JSON view of a web proxy entry for the Web Dashboard.
type ProxySnapshot struct {
	ID               string               `json:"id"`
	Scheme           Scheme               `json:"scheme"`
	Host             string               `json:"host"`
	Port             uint16               `json:"port"`
	Address          string               `json:"address"`
	Label            string               `json:"label,omitempty"`
	MaskedAuth       string               `json:"masked_auth"`
	URI              string               `json:"uri"`
	CountryCode      string               `json:"country_code,omitempty"`
	CountryName      string               `json:"country_name,omitempty"`
	CountryFlag      string               `json:"country_flag"`
	Enabled          bool                 `json:"enabled"`
	Pinned           bool                 `json:"pinned"`
	IsPrimary        bool                 `json:"is_primary"`
	InActivePool     bool                 `json:"in_active_pool"`
	WeightPct        float64              `json:"weight_pct"`
	Status           balancer.ProxyStatus `json:"status"`
	Checking         bool                 `json:"checking"`
	RTTMs            float64              `json:"rtt_ms"`
	LastRTTMs        int64                `json:"last_rtt_ms"`
	TCPMs            int64                `json:"tcp_ms"`
	ConnectMs        int64                `json:"connect_ms"`
	DownloadMBps     float64              `json:"download_mbps"`
	UploadMBps       float64              `json:"upload_mbps"`
	PeakDownloadMBps float64              `json:"peak_download_mbps"`
	Score            float64              `json:"score"`
	Grade            string               `json:"grade"`
	SuccessRate      float64              `json:"success_rate"`
	ActiveConns      int64                `json:"active_conns"`
	TotalConns       int64                `json:"total_conns"`
	BytesTX          int64                `json:"bytes_tx"`
	BytesRX          int64                `json:"bytes_rx"`
	LastError        string               `json:"last_error,omitempty"`
}

// StatsSnapshot summarizes global web balancer telemetry for port 1081.
type StatsSnapshot struct {
	ListenAddr           string                 `json:"listen_addr"`
	Strategy             config.Strategy        `json:"strategy"`
	TopN                 int                    `json:"top_n"`
	HysteresisMs         int                    `json:"hysteresis_ms"`
	RaceDelayMs          int                    `json:"race_delay_ms"`
	TargetSpeedMBps      float64                `json:"target_speed_mbps"`
	PreferredCountries   []string               `json:"preferred_countries"`
	StrictCountryFilter  bool                   `json:"strict_country_filter"`
	FetchProxy           string                 `json:"fetch_proxy,omitempty"`
	WebSources           []string               `json:"web_sources,omitempty"`
	AutoFetchIntervalMin int                    `json:"auto_fetch_interval_min"`
	LastFetchAt          *time.Time             `json:"last_fetch_at,omitempty"`
	NextFetchAt          *time.Time             `json:"next_fetch_at,omitempty"`
	TotalProxies         int                    `json:"total_proxies"`
	EnabledProxies       int                    `json:"enabled_proxies"`
	HealthyProxies       int                    `json:"healthy_proxies"`
	DegradedProxies      int                    `json:"degraded_proxies"`
	DeadProxies          int                    `json:"dead_proxies"`
	CheckingProxies      int                    `json:"checking_proxies"`
	ProbeProgress        balancer.ProbeProgress `json:"probe_progress"`
	PrimaryProxyID       string                 `json:"primary_proxy_id,omitempty"`
	PrimaryAddress       string                 `json:"primary_address,omitempty"`
	PrimaryScheme        Scheme                 `json:"primary_scheme,omitempty"`
	PrimaryCountryCode   string                 `json:"primary_country_code,omitempty"`
	PrimaryCountryFlag   string                 `json:"primary_country_flag,omitempty"`
	PrimaryRTTMs         float64                `json:"primary_rtt_ms"`
	ActiveConnections    int64                  `json:"active_connections"`
	TotalConnections     int64                  `json:"total_connections"`
	TotalFailovers       int64                  `json:"total_failovers"`
	TotalBytesTX         int64                  `json:"total_bytes_tx"`
	TotalBytesRX         int64                  `json:"total_bytes_rx"`
	LiveDownloadMBps     float64                `json:"live_download_mbps"`
	LiveUploadMBps       float64                `json:"live_upload_mbps"`
}

// Snapshot bundles stats, country pills, and sorted web proxies atomically.
type Snapshot struct {
	Stats     StatsSnapshot             `json:"stats"`
	Countries []balancer.CountrySummary `json:"countries"`
	Proxies   []ProxySnapshot           `json:"proxies"`
}

// RoutingUpdate updates live routing preferences for the Web proxy pool (:1081).
type RoutingUpdate struct {
	Strategy             config.Strategy
	TopN                 int
	HysteresisMs         int
	TargetSpeedMBps      float64
	PreferredCountries   []string
	StrictCountryFilter  bool
	FetchProxy           string
	WebSources           []string
	HasWebSources        bool
	AutoFetchIntervalMin *int
}

// ConnLease tracks one active web proxy tunnel session.
type ConnLease struct {
	bal      *Balancer
	proxyID  string
	address  string
	released atomic.Bool
}

func (l *ConnLease) Address() string { return l.address }

func (l *ConnLease) AddBytes(txDelta, rxDelta int64) {
	if txDelta == 0 && rxDelta == 0 {
		return
	}
	l.bal.totalTX.Add(txDelta)
	l.bal.totalRX.Add(rxDelta)
	l.bal.mu.Lock()
	if e, ok := l.bal.entries[l.proxyID]; ok {
		e.BytesTX += txDelta
		e.BytesRX += rxDelta
	}
	l.bal.mu.Unlock()
}

func (l *ConnLease) RecordThroughput(dlMBps, ulMBps float64) {
	if dlMBps <= 0 && ulMBps <= 0 {
		return
	}
	l.bal.mu.Lock()
	if e, ok := l.bal.entries[l.proxyID]; ok {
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
	l.bal.mu.Unlock()
}

func (l *ConnLease) Release() {
	if !l.released.CompareAndSwap(false, true) {
		return
	}
	l.bal.activeConns.Add(-1)
	l.bal.mu.Lock()
	if e, ok := l.bal.entries[l.proxyID]; ok && e.ActiveConns > 0 {
		e.ActiveConns--
	}
	l.bal.mu.Unlock()
}

// Balancer manages the separate pool of SOCKS5 and HTTP web proxies served on port 1081.
type Balancer struct {
	mu              sync.RWMutex
	cfg             config.Config
	entries         map[string]*Entry
	order           []string
	activePrimaryID string
	lastSavedHash   [32]byte
	hasSavedHash    bool

	geo     *geoip.Resolver
	events  *balancer.EventBus
	dialFn  DialFunc
	probeFn ProbeFunc
	nowFn   func() time.Time

	startedAt   time.Time
	lastFetchAt time.Time
	fetching    atomic.Bool

	activeConns atomic.Int64
	totalConns  atomic.Int64
	failovers   atomic.Int64
	totalTX     atomic.Int64
	totalRX     atomic.Int64

	speedMu      sync.Mutex
	lastSampleAt time.Time
	lastSampleTX int64
	lastSampleRX int64
	liveDLMBps   float64
	liveULMBps   float64

	probeMu         sync.RWMutex
	probeActive     bool
	probeTotal      int
	probeCompleted  int
	probeHealthy    int
	probeFailed     int
	probeStartedAt  time.Time
	probeFinishedAt time.Time

	triggerCheck chan struct{}
	triggerGeo   chan struct{}
}

// New creates a Web Proxy Balancer sharing the main event bus and GeoIP cache.
func New(cfg config.Config, events *balancer.EventBus) *Balancer {
	_ = cfg.NormalizeAndValidate()
	if events == nil {
		events = balancer.NewEventBus(100)
	}
	return &Balancer{
		cfg:          cfg,
		entries:      make(map[string]*Entry),
		geo:          geoip.New(cfg.GeoIPCacheFile, cfg.FetchProxy),
		events:       events,
		dialFn:       DialThroughProxy,
		probeFn:      ProbeProxy,
		nowFn:        time.Now,
		startedAt:    time.Now(),
		lastSampleAt: time.Now(),
		triggerCheck: make(chan struct{}, 1),
		triggerGeo:   make(chan struct{}, 1),
	}
}

func entryID(spec Spec) string {
	sum := sha256.Sum256([]byte(spec.CanonicalKey()))
	return hex.EncodeToString(sum[:6])
}

// Config returns a safe copy of the current configuration.
func (b *Balancer) Config() config.Config {
	b.mu.RLock()
	defer b.mu.RUnlock()
	cp := b.cfg
	cp.WebPreferredCountries = append([]string(nil), b.cfg.WebPreferredCountries...)
	cp.WebSources = append([]string(nil), b.cfg.WebSources...)
	return cp
}

// UpdateRoutingConfig updates live routing preferences for the Web proxy pool.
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

	b.mu.Lock()
	b.cfg.Strategy = u.Strategy
	b.cfg.TopN = u.TopN
	b.cfg.HysteresisMs = u.HysteresisMs
	b.cfg.TargetSpeedMBps = u.TargetSpeedMBps
	b.cfg.WebPreferredCountries = countries
	b.cfg.WebStrictCountryFilter = u.StrictCountryFilter
	if u.FetchProxy != "" {
		b.cfg.FetchProxy = strings.TrimSpace(u.FetchProxy)
	}
	if u.HasWebSources {
		cleaned := make([]string, 0, len(u.WebSources))
		seen := make(map[string]struct{}, len(u.WebSources))
		for _, src := range u.WebSources {
			s := strings.TrimSpace(src)
			if s == "" {
				continue
			}
			if _, dup := seen[s]; dup {
				continue
			}
			seen[s] = struct{}{}
			cleaned = append(cleaned, s)
		}
		b.cfg.WebSources = cleaned
	}
	if u.AutoFetchIntervalMin != nil {
		v := *u.AutoFetchIntervalMin
		if v < 0 {
			v = 0
		}
		b.cfg.AutoFetchIntervalMin = v
	}
	if len(countries) > 0 && b.activePrimaryID != "" {
		if cur := b.entries[b.activePrimaryID]; cur != nil && !slices.Contains(countries, cur.CountryCode) {
			b.activePrimaryID = ""
		}
	}
	b.mu.Unlock()

	b.events.Publish(balancer.Event{
		Level:   "info",
		Kind:    "web",
		Message: fmt.Sprintf("Web pool (:1081) updated: mode=%s top_n=%d speed=%.1fMB/s countries=%v", u.Strategy, u.TopN, u.TargetSpeedMBps, countries),
	})
	return nil
}

// ImportText extracts SOCKS5 and HTTP proxies from text/HTML into the Web pool.
func (b *Balancer) ImportText(text, defaultLabel string, allowBareHostPort, replace bool) (added, duplicates, invalid int) {
	parsed := ExtractProxies(text, defaultLabel, allowBareHostPort)
	invalid = parsed.Invalid
	duplicates = parsed.Duplicates

	now := b.nowFn()
	keep := make(map[string]struct{}, len(parsed.Proxies))

	b.mu.Lock()
	for _, spec := range parsed.Proxies {
		id := entryID(spec)
		keep[id] = struct{}{}
		if existing, exists := b.entries[id]; exists {
			if spec.Label != "" && existing.Spec.Label == "" {
				existing.Spec.Label = spec.Label
			}
			duplicates++
			continue
		}
		e := &Entry{
			ID:          id,
			Spec:        spec,
			Enabled:     true,
			Status:      balancer.StatusUnknown,
			NextCheckAt: now,
		}
		if b.geo != nil {
			if info, ok := b.geo.LookupCached(spec.Host); ok {
				e.CountryCode = info.CountryCode
				e.CountryName = info.CountryName
				e.ResolvedIP = info.IP
			}
		}
		b.entries[id] = e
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
		b.events.Publish(balancer.Event{
			Level:   "info",
			Kind:    "web",
			Message: fmt.Sprintf("Web pool imported +%d HTTP/SOCKS5/SOCKS4 proxies (%d dup, %d invalid)", added, duplicates, invalid),
		})
	}
	return added, duplicates, invalid
}

// FetchSources downloads raw HTTP/SOCKS5/SOCKS4 proxy lists or Telegram channels
// in parallel, imports every discovered proxy into the port 1081 pool, and saves web_proxies.txt.
func (b *Balancer) FetchSources(ctx context.Context, sources []string, fetchProxy string) balancer.FetchSummary {
	if strings.TrimSpace(fetchProxy) == "" {
		b.mu.RLock()
		fetchProxy = b.cfg.FetchProxy
		b.mu.RUnlock()
	}

	proxyClient := fetcher.NewHTTPClient(fetchProxy, 20*time.Second)
	var directClient *http.Client
	if strings.TrimSpace(fetchProxy) != "" {
		directClient = fetcher.NewHTTPClient("", 15*time.Second)
	}
	defer proxyClient.CloseIdleConnections()
	if directClient != nil {
		defer directClient.CloseIdleConnections()
	}

	cleaned := make([]string, 0, len(sources))
	for _, s := range sources {
		if t := strings.TrimSpace(s); t != "" {
			cleaned = append(cleaned, t)
		}
	}

	summary := balancer.FetchSummary{SourcesAttempted: len(cleaned)}
	if len(cleaned) == 0 {
		return summary
	}
	if !b.fetching.CompareAndSwap(false, true) {
		summary.Errors = append(summary.Errors, "fetch already in progress")
		return summary
	}
	defer b.fetching.Store(false)

	type fetchResult struct {
		tag  string
		body string
		err  error
	}

	results := make([]fetchResult, len(cleaned))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, src := range cleaned {
		wg.Add(1)
		go func(idx int, s string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = fetchResult{err: ctx.Err()}
				return
			}
			tag := fetcher.ChannelTag(s)
			body, resolved, err := fetcher.FetchSource(ctx, proxyClient, s)
			// If local fetch proxy isn't running, retry direct for non-Telegram URLs (e.g. GitHub raw).
			if err != nil && directClient != nil && ctx.Err() == nil && !strings.Contains(strings.ToLower(resolved), "t.me/") {
				if dBody, _, dErr := fetcher.FetchSource(ctx, directClient, s); dErr == nil {
					body = dBody
					err = nil
				}
			}
			results[idx] = fetchResult{tag: tag, body: body, err: err}
		}(i, src)
	}
	wg.Wait()

	for _, r := range results {
		if r.err != nil {
			summary.Errors = append(summary.Errors, r.err.Error())
			continue
		}
		summary.SourcesSucceeded++
		// Allow bare host:port lines for dedicated web proxy list sources (while skipping HTML tags automatically).
		added, dups, inv := b.ImportText(r.body, r.tag, true, false)
		summary.Added += added
		summary.WebAdded += added
		summary.Duplicates += dups
		summary.Invalid += inv
	}

	b.mu.RLock()
	wf := b.cfg.WebProxiesFile
	b.mu.RUnlock()
	if summary.Added > 0 && wf != "" {
		_ = b.SaveProxiesFile(wf)
	}
	if summary.SourcesSucceeded > 0 {
		b.mu.Lock()
		b.lastFetchAt = b.nowFn()
		b.mu.Unlock()
	}

	b.events.Publish(balancer.Event{
		Level:   "info",
		Kind:    "web",
		Message: fmt.Sprintf("Fetched %d/%d web sources: +%d HTTP/SOCKS5/SOCKS4 proxies (%d dup)", summary.SourcesSucceeded, summary.SourcesAttempted, summary.Added, summary.Duplicates),
	})
	return summary
}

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

func (b *Balancer) SetEnabled(id string, enabled bool) bool {
	b.mu.Lock()
	e, ok := b.entries[id]
	if !ok {
		b.mu.Unlock()
		return false
	}
	e.Enabled = enabled
	if !enabled {
		e.Status = balancer.StatusDisabled
		e.Pinned = false
		if b.activePrimaryID == id {
			b.activePrimaryID = ""
		}
	} else {
		e.Status = balancer.StatusUnknown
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
			target.Status = balancer.StatusUnknown
		}
		b.activePrimaryID = target.ID
	} else {
		target.Pinned = false
	}
	return true
}

func (b *Balancer) PurgeDead() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	removed := 0
	newOrder := make([]string, 0, len(b.order))
	for _, id := range b.order {
		e := b.entries[id]
		if e != nil && e.Status == balancer.StatusDead && e.Enabled {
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

func (b *Balancer) ExportHealthy() string {
	snap := b.Snapshot()
	var sb strings.Builder
	for _, p := range snap.Proxies {
		if p.Enabled && p.Status == balancer.StatusHealthy {
			sb.WriteString(p.URI)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func (b *Balancer) SaveProxiesFile(path string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	b.mu.RLock()
	var sb strings.Builder
	sb.WriteString("# tgbalancer Web HTTP/SOCKS5/SOCKS4 proxy pool for port 1081 (auto-synced)\n")
	sb.WriteString("# Supported formats: socks5://[user:pass@]host:port, socks4://host:port, http://[user:pass@]host:port, tg://socks?..., ip:port\n\n")
	for _, id := range b.order {
		e := b.entries[id]
		if e == nil {
			continue
		}
		if !e.Enabled {
			sb.WriteString("# disabled: ")
		}
		sb.WriteString(e.Spec.URI())
		sb.WriteByte('\n')
	}
	content := []byte(sb.String())
	b.mu.RUnlock()

	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}

	hash := sha256.Sum256(content)
	b.mu.Lock()
	b.lastSavedHash = hash
	b.hasSavedHash = true
	b.mu.Unlock()
	return nil
}

func (b *Balancer) LoadProxiesFile(path string, replace bool) (int, int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, 0, nil
		}
		return 0, 0, err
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

	added, _, _ := b.ImportText(string(raw), "", true, replace)

	for _, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(line, "# disabled:") {
			continue
		}
		spec, perr := ParseProxyLine(strings.TrimSpace(strings.TrimPrefix(line, "# disabled:")), true)
		if perr != nil {
			continue
		}
		id := entryID(spec)
		b.mu.Lock()
		if _, exists := b.entries[id]; !exists {
			b.entries[id] = &Entry{
				ID:      id,
				Spec:    spec,
				Enabled: false,
				Status:  balancer.StatusDisabled,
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

type webCandidate struct {
	ID    string
	Spec  Spec
	Score float64
}

// DialWithFailover opens a tunneled connection to targetAddr through the best
// upstream SOCKS5/HTTP proxy using Happy Eyeballs staggered parallel racing.
func (b *Balancer) DialWithFailover(ctx context.Context, targetAddr string) (net.Conn, *ConnLease, error) {
	b.mu.RLock()
	maxAttempts := b.cfg.MaxDialAttempts
	dialTimeout := b.cfg.DialTimeout()
	raceDelay := b.cfg.RaceDelay()
	b.mu.RUnlock()

	cands := b.selectCandidates(maxAttempts)
	if len(cands) == 0 {
		return nil, nil, ErrNoWebProxiesAvailable
	}

	if len(cands) == 1 || raceDelay <= 0 {
		var lastErr error
		for idx, c := range cands {
			attemptCtx, cancel := context.WithTimeout(ctx, dialTimeout)
			res, err := b.dialFn(attemptCtx, c.Spec, targetAddr)
			cancel()
			if err != nil {
				lastErr = err
				b.recordDialFailure(c.ID, err)
				if idx+1 < len(cands) {
					b.failovers.Add(1)
				}
				continue
			}
			return b.finalizeWin(c, res.Conn, res.TCPDuration)
		}
		return nil, nil, fmt.Errorf("all %d web proxy attempts failed: %w", len(cands), lastErr)
	}

	// Happy Eyeballs staggered parallel racing
	type outcome struct {
		idx  int
		cand webCandidate
		res  DialResult
		err  error
	}
	raceCtx, raceCancel := context.WithCancel(ctx)
	defer raceCancel()

	var won atomic.Bool
	resCh := make(chan outcome, len(cands))
	launch := func(idx int) {
		c := cands[idx]
		go func() {
			attemptCtx, cancel := context.WithTimeout(raceCtx, dialTimeout)
			res, err := b.dialFn(attemptCtx, c.Spec, targetAddr)
			cancel()
			if err == nil {
				if !won.CompareAndSwap(false, true) {
					if res.Conn != nil {
						_ = res.Conn.Close()
					}
					resCh <- outcome{idx: idx, cand: c, err: context.Canceled}
					return
				}
				raceCancel()
			}
			resCh <- outcome{idx: idx, cand: c, res: res, err: err}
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
		if nextIdx < len(cands) {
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
			if nextIdx < len(cands) {
				timer.Reset(raceDelay)
			}
		case out := <-resCh:
			inFlight--
			if out.err == nil {
				if out.idx > 0 {
					b.failovers.Add(1)
				}
				return b.finalizeWin(out.cand, out.res.Conn, out.res.TCPDuration)
			}
			if !won.Load() && !errors.Is(out.err, context.Canceled) {
				lastErr = out.err
				b.recordDialFailure(out.cand.ID, out.err)
			}
			if nextIdx < len(cands) && !won.Load() {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				launch(nextIdx)
				nextIdx++
				inFlight++
				if nextIdx < len(cands) {
					timer.Reset(raceDelay)
				}
			}
		}
	}
	return nil, nil, fmt.Errorf("all %d web proxy attempts failed: %w", len(cands), lastErr)
}

func (b *Balancer) finalizeWin(c webCandidate, conn net.Conn, tcpDur time.Duration) (net.Conn, *ConnLease, error) {
	b.mu.Lock()
	if e, ok := b.entries[c.ID]; ok {
		e.ActiveConns++
		e.TotalConns++
		e.ConsecutiveFails = 0
		e.CooldownUntil = time.Time{}
		e.LastError = ""
		if tcpDur > 0 && e.TCPMs == 0 {
			e.TCPMs = tcpDur.Milliseconds()
		}
	}
	b.mu.Unlock()
	b.activeConns.Add(1)
	b.totalConns.Add(1)
	return conn, &ConnLease{bal: b, proxyID: c.ID, address: c.Spec.Address()}, nil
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
		if e.Status == balancer.StatusHealthy {
			e.Status = balancer.StatusDegraded
		}
		if b.activePrimaryID == id {
			b.activePrimaryID = ""
		}
		e.NextCheckAt = now.Add(cooldown)
	}
}

func effectiveWebScore(e *Entry, targetSpeed float64) float64 {
	rtt := e.RTTMs
	if rtt <= 0 {
		rtt = 9999.0
	}
	connMs := float64(e.ConnectMs)
	if connMs <= 0 {
		connMs = float64(e.TCPMs)
	}
	score := rtt + 0.45*connMs
	if e.TotalChecks >= 3 {
		rate := float64(e.SuccessChecks) / float64(e.TotalChecks)
		if rate < 0.90 {
			score += (1.0 - rate) * 200.0
		}
	}
	if targetSpeed > 0 && e.SpeedSamples > 0 {
		measured := e.DownloadMBps
		if measured >= targetSpeed {
			score *= 0.80
		} else if measured > 0 {
			ratio := targetSpeed / math.Max(measured, 0.15)
			score += math.Min((ratio-1.0)*70.0, 500.0)
		}
	}
	return score
}

func (b *Balancer) selectCandidates(limit int) []webCandidate {
	if limit < 1 {
		limit = 1
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.nowFn()
	pref := b.cfg.WebPreferredCountries
	strict := b.cfg.WebStrictCountryFilter
	targetSpeed := b.cfg.TargetSpeedMBps

	matchesCountry := func(e *Entry) bool {
		if len(pref) == 0 {
			return true
		}
		return e.CountryCode != "" && slices.Contains(pref, e.CountryCode)
	}

	var pinned *Entry
	var healthyCountry, healthyAll, fallbackCountry, fallbackAll []*Entry
	for _, id := range b.order {
		e := b.entries[id]
		if e == nil || !e.Enabled {
			continue
		}
		inC := matchesCountry(e)
		if e.Pinned && e.Status != balancer.StatusDead && now.After(e.CooldownUntil) {
			pinned = e
		}
		if e.Status == balancer.StatusHealthy && now.After(e.CooldownUntil) {
			healthyAll = append(healthyAll, e)
			if inC {
				healthyCountry = append(healthyCountry, e)
			}
		} else if (e.Status == balancer.StatusUnknown || e.Status == balancer.StatusDegraded) && now.After(e.CooldownUntil) {
			fallbackAll = append(fallbackAll, e)
			if inC {
				fallbackCountry = append(fallbackCountry, e)
			}
		}
	}

	healthy := healthyCountry
	fallback := fallbackCountry
	if len(pref) > 0 && len(healthy) == 0 && !strict {
		healthy = healthyAll
		if len(fallback) == 0 {
			fallback = fallbackAll
		}
	}
	if len(healthy) == 0 && len(fallback) == 0 {
		for _, id := range b.order {
			e := b.entries[id]
			if e != nil && e.Enabled && (!strict || matchesCountry(e)) {
				fallback = append(fallback, e)
			}
		}
	}

	sortWebEntries(healthy, targetSpeed)
	sortWebEntries(fallback, targetSpeed)

	ordered := make([]*Entry, 0, len(healthy)+len(fallback))
	if pinned != nil {
		ordered = append(ordered, pinned)
	}
	if len(healthy) > 0 {
		if b.cfg.Strategy == config.StrategyTopNWeighted {
			pool, weights := b.computeTopNLocked(healthy, targetSpeed)
			if len(pool) > 0 {
				picked := pool[weightedPick(weights)]
				if pinned == nil || picked.ID != pinned.ID {
					ordered = append(ordered, picked)
				}
				b.activePrimaryID = healthy[0].ID
			}
		} else {
			best := healthy[0]
			bestSc := effectiveWebScore(best, targetSpeed)
			chosen := best
			if b.activePrimaryID != "" && b.activePrimaryID != best.ID {
				if cur, ok := b.entries[b.activePrimaryID]; ok && cur.Enabled && cur.Status == balancer.StatusHealthy && now.After(cur.CooldownUntil) {
					if len(pref) == 0 || matchesCountry(cur) || len(healthyCountry) == 0 {
						curSc := effectiveWebScore(cur, targetSpeed)
						if bestSc+float64(b.cfg.HysteresisMs) >= curSc && bestSc >= curSc*0.85 {
							chosen = cur
						}
					}
				}
			}
			b.activePrimaryID = chosen.ID
			if !containsWeb(ordered, chosen.ID) {
				ordered = append(ordered, chosen)
			}
		}
		for _, e := range healthy {
			if !containsWeb(ordered, e.ID) {
				ordered = append(ordered, e)
			}
		}
	}
	for _, e := range fallback {
		if !containsWeb(ordered, e.ID) {
			ordered = append(ordered, e)
		}
	}
	if len(ordered) > limit {
		ordered = ordered[:limit]
	}

	out := make([]webCandidate, len(ordered))
	for i, e := range ordered {
		out[i] = webCandidate{ID: e.ID, Spec: e.Spec, Score: effectiveWebScore(e, targetSpeed)}
	}
	return out
}

func (b *Balancer) computeTopNLocked(sortedHealthy []*Entry, targetSpeed float64) ([]*Entry, []float64) {
	if len(sortedHealthy) == 0 {
		return nil, nil
	}
	topN := max(b.cfg.TopN, 1)
	best := math.Max(effectiveWebScore(sortedHealthy[0], targetSpeed), 1.0)
	maxAllowed := best*topNMaxScoreRatio + topNMaxScorePadding

	pool := make([]*Entry, 0, min(topN, len(sortedHealthy)))
	weights := make([]float64, 0, min(topN, len(sortedHealthy)))
	for _, e := range sortedHealthy {
		if len(pool) >= topN {
			break
		}
		sc := effectiveWebScore(e, targetSpeed)
		if len(pool) > 0 && sc > maxAllowed {
			break
		}
		pool = append(pool, e)
		weights = append(weights, 1.0/math.Pow(math.Max(sc, 10.0), 1.5))
	}
	return pool, weights
}

func weightedPick(weights []float64) int {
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

// RunBackground runs periodic web proxy probing, GeoIP country resolution, and hot-reload.
func (b *Balancer) RunBackground(ctx context.Context, proxiesFile string) {
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		b.runGeoWorker(ctx)
	}()

	b.CheckAll(ctx)

	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-b.triggerCheck:
				b.checkDue(ctx)
			case <-ticker.C:
				b.checkDue(ctx)
			}
		}
	}()

	if proxiesFile != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					added, removed, err := b.LoadProxiesFile(proxiesFile, true)
					if err == nil && (added > 0 || removed > 0) {
						b.events.Publish(balancer.Event{
							Level:   "info",
							Kind:    "web",
							Message: fmt.Sprintf("Hot-reloaded %s (+%d, -%d)", proxiesFile, added, removed),
						})
					}
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		b.runAutoFetchLoop(ctx, proxiesFile)
	}()

	wg.Wait()
}

func (b *Balancer) runAutoFetchLoop(ctx context.Context, proxiesFile string) {
	// Seed lastFetchAt from web_proxies.txt mtime if not already fetched during startup,
	// so restarts preserve the exact 6-hour cadence and refresh stale lists immediately.
	b.mu.Lock()
	if b.lastFetchAt.IsZero() && proxiesFile != "" && len(b.entries) > 0 {
		if st, err := os.Stat(proxiesFile); err == nil {
			b.lastFetchAt = st.ModTime()
		}
	}
	b.mu.Unlock()

	tryAutoFetch := func(allowLowHealthy bool) {
		b.mu.RLock()
		intervalMin := b.cfg.AutoFetchIntervalMin
		sources := append([]string(nil), b.cfg.WebSources...)
		fetchProxy := b.cfg.FetchProxy
		lastFetch := b.lastFetchAt
		healthy := 0
		total := len(b.entries)
		for _, e := range b.entries {
			if e != nil && e.Enabled && e.Status == balancer.StatusHealthy {
				healthy++
			}
		}
		b.mu.RUnlock()

		if len(sources) == 0 || intervalMin <= 0 {
			return
		}
		now := b.nowFn()
		interval := time.Duration(intervalMin) * time.Minute
		duePeriodic := lastFetch.IsZero() || now.Sub(lastFetch) >= interval
		lowHealthy := false
		if allowLowHealthy && !duePeriodic {
			if total == 0 && now.Sub(lastFetch) >= 2*time.Minute {
				lowHealthy = true
			} else if healthy == 0 && total > 0 && now.Sub(lastFetch) >= 10*time.Minute {
				lowHealthy = true
			}
		}
		if !duePeriodic && !lowHealthy {
			return
		}

		b.mu.Lock()
		b.lastFetchAt = now
		b.mu.Unlock()

		fetchCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		b.FetchSources(fetchCtx, sources, fetchProxy)
		cancel()
	}

	// Immediately refresh on startup if web_proxies.txt is empty or older than the interval (6h).
	tryAutoFetch(false)

	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tryAutoFetch(true)
		}
	}
}

func (b *Balancer) runGeoWorker(ctx context.Context) {
	b.ResolveMissingCountries(ctx)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.triggerGeo:
			b.ResolveMissingCountries(ctx)
		case <-ticker.C:
			b.ResolveMissingCountries(ctx)
		}
	}
}

// ResolveMissingCountries prioritizes healthy/degraded proxies first so huge
// raw proxy lists (1000+ entries) never waste GeoIP rate limits on dead IPs.
func (b *Balancer) ResolveMissingCountries(ctx context.Context) {
	if b.geo == nil || ctx.Err() != nil {
		return
	}
	b.mu.RLock()
	var priorityHosts []string
	var otherHosts []string
	seen := make(map[string]struct{})
	for _, id := range b.order {
		e := b.entries[id]
		if e == nil || e.CountryCode != "" {
			continue
		}
		if _, dup := seen[e.Spec.Host]; dup {
			continue
		}
		seen[e.Spec.Host] = struct{}{}
		if e.Status == balancer.StatusHealthy || e.Status == balancer.StatusDegraded {
			priorityHosts = append(priorityHosts, e.Spec.Host)
		} else {
			otherHosts = append(otherHosts, e.Spec.Host)
		}
	}
	b.mu.RUnlock()

	hosts := priorityHosts
	// Only resolve unknown/dead hosts when the pool is small enough to stay gentle on GeoIP quotas.
	if len(hosts)+len(otherHosts) <= 100 {
		hosts = append(hosts, otherHosts...)
	}
	if len(hosts) == 0 {
		return
	}
	resolved := b.geo.ResolveBatch(ctx, hosts)
	if len(resolved) == 0 {
		return
	}
	b.mu.Lock()
	for _, e := range b.entries {
		if e.CountryCode != "" {
			continue
		}
		if info, ok := resolved[e.Spec.Host]; ok {
			e.CountryCode = info.CountryCode
			e.CountryName = info.CountryName
			e.ResolvedIP = info.IP
		}
	}
	b.mu.Unlock()
}

func (b *Balancer) CheckAll(ctx context.Context) {
	b.mu.RLock()
	ids := make([]string, 0, len(b.order))
	for _, id := range b.order {
		if e := b.entries[id]; e != nil && e.Enabled && !e.Checking {
			ids = append(ids, id)
		}
	}
	b.mu.RUnlock()
	b.checkIDs(ctx, ids, true)
}

func (b *Balancer) CheckOne(ctx context.Context, id string) bool {
	b.mu.RLock()
	_, ok := b.entries[id]
	b.mu.RUnlock()
	if !ok {
		return false
	}
	b.checkIDs(ctx, []string{id}, false)
	return true
}

func (b *Balancer) checkDue(ctx context.Context) {
	now := b.nowFn()
	b.mu.RLock()
	var due []string
	for _, id := range b.order {
		e := b.entries[id]
		if e == nil || !e.Enabled || e.Checking {
			continue
		}
		if e.NextCheckAt.IsZero() || !now.Before(e.NextCheckAt) {
			due = append(due, id)
		}
	}
	b.mu.RUnlock()
	if len(due) > 0 {
		b.checkIDs(ctx, due, len(due) >= 15)
	}
}

func (b *Balancer) checkIDs(ctx context.Context, ids []string, trackProgress bool) {
	if len(ids) == 0 || ctx.Err() != nil {
		return
	}
	b.mu.RLock()
	concurrency := max(b.cfg.CheckConcurrency, 1)
	b.mu.RUnlock()
	if len(ids) > 100 {
		concurrency = min(max(concurrency*2, 48), 64)
	}

	if trackProgress {
		b.startProbeBatch(len(ids))
		defer b.finishProbeBatch()
	}

	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
loop:
	for _, id := range ids {
		if ctx.Err() != nil {
			break loop
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		go func(pid string) {
			defer wg.Done()
			defer func() { <-sem }()
			ok := b.probeSingle(ctx, pid)
			if trackProgress {
				b.recordProbeBatchItem(ok)
			}
		}(id)
	}
	wg.Wait()
}

func (b *Balancer) startProbeBatch(total int) {
	b.probeMu.Lock()
	b.probeActive = true
	b.probeTotal = total
	b.probeCompleted = 0
	b.probeHealthy = 0
	b.probeFailed = 0
	b.probeStartedAt = time.Now()
	b.probeFinishedAt = time.Time{}
	b.probeMu.Unlock()
}

func (b *Balancer) recordProbeBatchItem(healthy bool) {
	b.probeMu.Lock()
	b.probeCompleted++
	if healthy {
		b.probeHealthy++
	} else {
		b.probeFailed++
	}
	b.probeMu.Unlock()
}

func (b *Balancer) finishProbeBatch() {
	b.probeMu.Lock()
	b.probeActive = false
	b.probeFinishedAt = time.Now()
	b.probeMu.Unlock()
}

func (b *Balancer) probeProgressSnapshot() balancer.ProbeProgress {
	b.probeMu.RLock()
	defer b.probeMu.RUnlock()

	if b.probeTotal <= 0 {
		return balancer.ProbeProgress{}
	}
	if !b.probeActive && !b.probeFinishedAt.IsZero() && time.Since(b.probeFinishedAt) > 5*time.Second {
		return balancer.ProbeProgress{}
	}
	completed := min(b.probeCompleted, b.probeTotal)
	remaining := max(b.probeTotal-completed, 0)
	pct := math.Round((float64(completed)/float64(b.probeTotal))*1000) / 10
	elapsed := time.Since(b.probeStartedAt).Seconds()
	if !b.probeActive && !b.probeFinishedAt.IsZero() {
		elapsed = b.probeFinishedAt.Sub(b.probeStartedAt).Seconds()
		pct = 100
		remaining = 0
	}
	eta := 0
	if b.probeActive && remaining > 0 {
		if completed > 0 && elapsed > 0.1 {
			eta = int(math.Ceil((elapsed / float64(completed)) * float64(remaining)))
		} else {
			eta = max(int(math.Ceil(float64(remaining)/48.0*2.0)), 1)
		}
	}
	return balancer.ProbeProgress{
		Active:     b.probeActive,
		Total:      b.probeTotal,
		Completed:  completed,
		Remaining:  remaining,
		Healthy:    b.probeHealthy,
		Failed:     b.probeFailed,
		Percent:    pct,
		ElapsedSec: math.Round(elapsed*10) / 10,
		ETASec:     eta,
	}
}

func (b *Balancer) probeSingle(ctx context.Context, id string) bool {
	b.mu.Lock()
	e, ok := b.entries[id]
	if !ok || !e.Enabled || e.Checking {
		b.mu.Unlock()
		return false
	}
	e.Checking = true
	spec := e.Spec
	timeout := b.cfg.CheckTimeout()
	interval := b.cfg.CheckInterval()
	b.mu.Unlock()

	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	res, err := b.probeFn(probeCtx, spec)
	cancel()

	now := b.nowFn()
	b.mu.Lock()
	e, ok = b.entries[id]
	if !ok {
		b.mu.Unlock()
		return false
	}
	e.Checking = false
	if !e.Enabled {
		b.mu.Unlock()
		return false
	}
	prev := e.Status
	e.LastChecked = now
	e.TotalChecks++

	if err != nil {
		e.ConsecutiveFails++
		e.LastError = shortErr(err)
		if prev == balancer.StatusHealthy && e.ConsecutiveFails == 1 {
			e.Status = balancer.StatusDegraded
			e.NextCheckAt = now.Add(min(interval/2, 10*time.Second))
		} else {
			e.Status = balancer.StatusDead
			shift := min(e.ConsecutiveFails-1, 3)
			backoff := interval << shift
			if backoff > maxDeadBackoff {
				backoff = maxDeadBackoff
			}
			e.NextCheckAt = now.Add(backoff)
		}
		if b.activePrimaryID == id && e.Status != balancer.StatusHealthy {
			b.activePrimaryID = ""
		}
		b.mu.Unlock()
		return false
	}

	rttMs := float64(res.RTT.Microseconds()) / 1000.0
	if rttMs < 1 {
		rttMs = 1
	}
	if e.RTTMs <= 0 || prev != balancer.StatusHealthy {
		e.RTTMs = rttMs
	} else {
		e.RTTMs = (1-ewmaAlpha)*e.RTTMs + ewmaAlpha*rttMs
	}
	e.LastRTTMs = int64(math.Round(rttMs))
	e.TCPMs = res.TCPDuration.Milliseconds()
	e.HandshakeMs = res.HandshakeDuration.Milliseconds()
	e.ConnectMs = (res.TCPDuration + res.HandshakeDuration).Milliseconds()
	e.SuccessChecks++
	e.ConsecutiveFails = 0
	e.CooldownUntil = time.Time{}
	e.LastSuccess = now
	e.LastError = ""
	e.Status = balancer.StatusHealthy
	e.NextCheckAt = now.Add(interval)
	needsGeo := e.CountryCode == ""
	b.mu.Unlock()

	if needsGeo {
		b.notifyGeo()
	}

	if prev != balancer.StatusHealthy {
		b.events.Publish(balancer.Event{
			Level:   "info",
			Kind:    "web",
			ProxyID: id,
			Address: spec.Address(),
			RTTMs:   int64(math.Round(rttMs)),
			Message: fmt.Sprintf("Web proxy %s (%s) healthy (%.0fms)", spec.Address(), spec.Scheme, rttMs),
		})
	}
	return true
}

func (b *Balancer) sampleSpeed() (float64, float64) {
	b.speedMu.Lock()
	defer b.speedMu.Unlock()
	now := time.Now()
	curTX := b.totalTX.Load()
	curRX := b.totalRX.Load()
	dt := now.Sub(b.lastSampleAt).Seconds()
	if dt >= 0.8 {
		rx := max(curRX-b.lastSampleRX, 0)
		tx := max(curTX-b.lastSampleTX, 0)
		b.liveDLMBps = float64(rx) / (1024 * 1024) / dt
		b.liveULMBps = float64(tx) / (1024 * 1024) / dt
		b.lastSampleAt = now
		b.lastSampleTX = curTX
		b.lastSampleRX = curRX
	}
	return math.Round(b.liveDLMBps*100) / 100, math.Round(b.liveULMBps*100) / 100
}

// Snapshot returns an atomic view of the Web proxy pool (:1081).
func (b *Balancer) Snapshot() Snapshot {
	liveDL, liveUL := b.sampleSpeed()
	b.mu.RLock()
	defer b.mu.RUnlock()

	now := b.nowFn()
	pref := b.cfg.WebPreferredCountries
	targetSpeed := b.cfg.TargetSpeedMBps

	var healthyAll, healthyFilt []*Entry
	for _, id := range b.order {
		e := b.entries[id]
		if e != nil && e.Enabled && e.Status == balancer.StatusHealthy && now.After(e.CooldownUntil) {
			healthyAll = append(healthyAll, e)
			if len(pref) == 0 || slices.Contains(pref, e.CountryCode) {
				healthyFilt = append(healthyFilt, e)
			}
		}
	}
	activeHealthy := healthyFilt
	if len(activeHealthy) == 0 && !b.cfg.WebStrictCountryFilter {
		activeHealthy = healthyAll
	}
	sortWebEntries(activeHealthy, targetSpeed)

	inPool := make(map[string]float64)
	primaryID := b.activePrimaryID
	if primaryID != "" {
		if cur, ok := b.entries[primaryID]; !ok || !cur.Enabled || cur.Status != balancer.StatusHealthy {
			primaryID = ""
		}
	}
	if primaryID == "" && len(activeHealthy) > 0 {
		primaryID = activeHealthy[0].ID
	}
	if b.cfg.Strategy == config.StrategyTopNWeighted && len(activeHealthy) > 0 {
		pool, weights := b.computeTopNLocked(activeHealthy, targetSpeed)
		tot := 0.0
		for _, w := range weights {
			tot += w
		}
		for i, e := range pool {
			if tot > 0 {
				inPool[e.ID] = math.Round((weights[i]/tot)*1000) / 10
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
		ListenAddr:           b.cfg.WebListenAddr,
		Strategy:             b.cfg.Strategy,
		TopN:                 b.cfg.TopN,
		HysteresisMs:         b.cfg.HysteresisMs,
		RaceDelayMs:          b.cfg.RaceDelayMs,
		TargetSpeedMBps:      b.cfg.TargetSpeedMBps,
		PreferredCountries:   append([]string(nil), pref...),
		StrictCountryFilter:  b.cfg.WebStrictCountryFilter,
		FetchProxy:           b.cfg.FetchProxy,
		WebSources:           append([]string(nil), b.cfg.WebSources...),
		AutoFetchIntervalMin: b.cfg.AutoFetchIntervalMin,
		LastFetchAt:          lastFetchPtr,
		NextFetchAt:          nextFetchPtr,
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
	}
	if primaryID != "" {
		if p, ok := b.entries[primaryID]; ok {
			stats.PrimaryAddress = p.Spec.Address()
			stats.PrimaryScheme = p.Spec.Scheme
			stats.PrimaryCountryCode = p.CountryCode
			stats.PrimaryCountryFlag = geoip.CountryFlag(p.CountryCode)
			stats.PrimaryRTTMs = math.Round(p.RTTMs*10) / 10
		}
	}

	countryMap := make(map[string]*balancer.CountrySummary)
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
		case balancer.StatusHealthy:
			stats.HealthyProxies++
		case balancer.StatusDegraded:
			stats.DegradedProxies++
		case balancer.StatusDead:
			stats.DeadProxies++
		}
		if e.CountryCode != "" {
			cs, ok := countryMap[e.CountryCode]
			if !ok {
				cs = &balancer.CountrySummary{
					Code:     e.CountryCode,
					Name:     e.CountryName,
					Flag:     geoip.CountryFlag(e.CountryCode),
					Selected: slices.Contains(pref, e.CountryCode),
				}
				countryMap[e.CountryCode] = cs
			}
			cs.Total++
			if e.Status == balancer.StatusHealthy && e.Enabled {
				cs.Healthy++
				if cs.BestRTTMs == 0 || (e.RTTMs > 0 && e.RTTMs < cs.BestRTTMs) {
					cs.BestRTTMs = math.Round(e.RTTMs*10) / 10
				}
			}
		}

		rate := 0.0
		if e.TotalChecks > 0 {
			rate = math.Round((float64(e.SuccessChecks)/float64(e.TotalChecks))*1000) / 10
		}
		wPct, inAct := inPool[e.ID]
		sc := 0.0
		grade := "-"
		if e.Status == balancer.StatusHealthy {
			sc = math.Round(effectiveWebScore(e, targetSpeed)*10) / 10
			switch {
			case e.RTTMs <= 120 && (e.ConnectMs == 0 || e.ConnectMs <= 350):
				grade = "A+"
			case e.RTTMs <= 220:
				grade = "A"
			case e.RTTMs <= 400:
				grade = "B"
			default:
				grade = "C"
			}
		}

		proxies = append(proxies, ProxySnapshot{
			ID:               e.ID,
			Scheme:           e.Spec.Scheme,
			Host:             e.Spec.Host,
			Port:             e.Spec.Port,
			Address:          e.Spec.Address(),
			Label:            e.Spec.Label,
			MaskedAuth:       e.Spec.MaskedAuth(),
			URI:              e.Spec.URI(),
			CountryCode:      e.CountryCode,
			CountryName:      e.CountryName,
			CountryFlag:      geoip.CountryFlag(e.CountryCode),
			Enabled:          e.Enabled,
			Pinned:           e.Pinned,
			IsPrimary:        e.ID == primaryID,
			InActivePool:     inAct,
			WeightPct:        wPct,
			Status:           e.Status,
			Checking:         e.Checking,
			RTTMs:            math.Round(e.RTTMs*10) / 10,
			LastRTTMs:        e.LastRTTMs,
			TCPMs:            e.TCPMs,
			ConnectMs:        e.ConnectMs,
			DownloadMBps:     math.Round(e.DownloadMBps*100) / 100,
			UploadMBps:       math.Round(e.UploadMBps*100) / 100,
			PeakDownloadMBps: math.Round(e.PeakDownloadMBps*100) / 100,
			Score:            sc,
			Grade:            grade,
			SuccessRate:      rate,
			ActiveConns:      e.ActiveConns,
			TotalConns:       e.TotalConns,
			BytesTX:          e.BytesTX,
			BytesRX:          e.BytesRX,
			LastError:        e.LastError,
		})
	}

	sort.SliceStable(proxies, func(i, j int) bool {
		if proxies[i].Pinned != proxies[j].Pinned {
			return proxies[i].Pinned
		}
		ri, rj := webStatusRank(proxies[i].Status), webStatusRank(proxies[j].Status)
		if ri != rj {
			return ri < rj
		}
		if proxies[i].Status == balancer.StatusHealthy && proxies[i].Score != proxies[j].Score {
			return proxies[i].Score < proxies[j].Score
		}
		return proxies[i].Address < proxies[j].Address
	})

	countries := make([]balancer.CountrySummary, 0, len(countryMap))
	for _, cs := range countryMap {
		countries = append(countries, *cs)
	}
	sort.Slice(countries, func(i, j int) bool {
		if countries[i].Healthy != countries[j].Healthy {
			return countries[i].Healthy > countries[j].Healthy
		}
		return countries[i].Total > countries[j].Total
	})

	return Snapshot{Stats: stats, Countries: countries, Proxies: proxies}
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

func webStatusRank(s balancer.ProxyStatus) int {
	switch s {
	case balancer.StatusHealthy:
		return 0
	case balancer.StatusDegraded:
		return 1
	case balancer.StatusUnknown:
		return 2
	case balancer.StatusDead:
		return 3
	default:
		return 4
	}
}

func sortWebEntries(entries []*Entry, targetSpeed float64) {
	sort.Slice(entries, func(i, j int) bool {
		si, sj := effectiveWebScore(entries[i], targetSpeed), effectiveWebScore(entries[j], targetSpeed)
		if si != sj {
			return si < sj
		}
		return entries[i].ID < entries[j].ID
	})
}

func containsWeb(list []*Entry, id string) bool {
	for _, e := range list {
		if e.ID == id {
			return true
		}
	}
	return false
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
