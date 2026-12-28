package balancer

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"

	"tgbalancer/internal/mtproto"
)

// ProxyStatus describes the current health state of an upstream proxy.
type ProxyStatus string

const (
	StatusUnknown  ProxyStatus = "unknown"
	StatusHealthy  ProxyStatus = "healthy"
	StatusDegraded ProxyStatus = "degraded"
	StatusDead     ProxyStatus = "dead"
	StatusDisabled ProxyStatus = "disabled"
)

// ProxyEntry holds live mutable health, throughput, and GeoIP state for one upstream MTProto proxy.
// All fields are guarded by Balancer.mu unless noted otherwise.
type ProxyEntry struct {
	ID               string
	Spec             mtproto.ProxySpec
	Enabled          bool
	Pinned           bool
	Status           ProxyStatus
	CountryCode      string
	CountryName      string
	ResolvedIP       string
	RTTMs            float64 // EWMA-smoothed end-to-end MTProto RTT (ms)
	JitterMs         float64 // EWMA-smoothed MTProto jitter (ms)
	LastRTTMs        int64   // Last raw MTProto RTT (ms)
	TCPMs            int64   // Last raw TCP dial latency (ms)
	HandshakeMs      int64   // Last Fake-TLS + obfuscated2 handshake latency (ms)
	ConnectMs        int64   // Combined TCP + Handshake latency (ms)
	DownloadMBps     float64 // EWMA live measured download throughput (MB/s)
	UploadMBps       float64 // EWMA live measured upload throughput (MB/s)
	PeakDownloadMBps float64 // Highest observed download speed (MB/s)
	PeakUploadMBps   float64 // Highest observed upload speed (MB/s)
	SpeedSamples     int64   // Number of substantial throughput samples observed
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

// ProxySnapshot is an immutable, JSON-safe view of a ProxyEntry for the UI/API.
type ProxySnapshot struct {
	ID               string             `json:"id"`
	Host             string             `json:"host"`
	Port             uint16             `json:"port"`
	Address          string             `json:"address"`
	Label            string             `json:"label,omitempty"`
	SecretType       mtproto.SecretType `json:"secret_type"`
	CloakHost        string             `json:"cloak_host,omitempty"`
	MaskedSecret     string             `json:"masked_secret"`
	TelegramURL      string             `json:"telegram_url"`
	CountryCode      string             `json:"country_code,omitempty"`
	CountryName      string             `json:"country_name,omitempty"`
	CountryFlag      string             `json:"country_flag"`
	ResolvedIP       string             `json:"resolved_ip,omitempty"`
	Enabled          bool               `json:"enabled"`
	Pinned           bool               `json:"pinned"`
	IsPrimary        bool               `json:"is_primary"`
	InActivePool     bool               `json:"in_active_pool"`
	WeightPct        float64            `json:"weight_pct"`
	Status           ProxyStatus        `json:"status"`
	Checking         bool               `json:"checking"`
	RTTMs            float64            `json:"rtt_ms"`
	JitterMs         float64            `json:"jitter_ms"`
	LastRTTMs        int64              `json:"last_rtt_ms"`
	TCPMs            int64              `json:"tcp_ms"`
	HandshakeMs      int64              `json:"handshake_ms"`
	ConnectMs        int64              `json:"connect_ms"`
	DownloadMBps     float64            `json:"download_mbps"`
	UploadMBps       float64            `json:"upload_mbps"`
	PeakDownloadMBps float64            `json:"peak_download_mbps"`
	PeakUploadMBps   float64            `json:"peak_upload_mbps"`
	MeetsSpeedTarget bool               `json:"meets_speed_target"`
	Score            float64            `json:"score"`
	Grade            string             `json:"grade"`
	TotalChecks      int64              `json:"total_checks"`
	SuccessChecks    int64              `json:"success_checks"`
	SuccessRate      float64            `json:"success_rate"`
	ConsecutiveFails int                `json:"consecutive_fails"`
	ActiveConns      int64              `json:"active_conns"`
	TotalConns       int64              `json:"total_conns"`
	BytesTX          int64              `json:"bytes_tx"`
	BytesRX          int64              `json:"bytes_rx"`
	LastChecked      *time.Time         `json:"last_checked,omitempty"`
	LastSuccess      *time.Time         `json:"last_success,omitempty"`
	LastError        string             `json:"last_error,omitempty"`
	InCooldown       bool               `json:"in_cooldown"`
}

// CountrySummary aggregates available proxies per country for the Web UI country picker.
type CountrySummary struct {
	Code      string  `json:"code"`
	Name      string  `json:"name"`
	Flag      string  `json:"flag"`
	Total     int     `json:"total"`
	Healthy   int     `json:"healthy"`
	BestRTTMs float64 `json:"best_rtt_ms"`
	Selected  bool    `json:"selected"`
}

func proxyID(spec mtproto.ProxySpec) string {
	sum := sha256.Sum256([]byte(spec.CanonicalKey()))
	return hex.EncodeToString(sum[:6])
}

// Event represents a live operational telemetry event emitted to logs & SSE clients.
type Event struct {
	Seq     uint64    `json:"seq"`
	Time    time.Time `json:"time"`
	Level   string    `json:"level"` // info, warn, error
	Kind    string    `json:"kind"`  // probe, failover, route_switch, connect, reload, fetch, system
	Message string    `json:"message"`
	ProxyID string    `json:"proxy_id,omitempty"`
	Address string    `json:"address,omitempty"`
	DC      int16     `json:"dc,omitempty"`
	RTTMs   int64     `json:"rtt_ms,omitempty"`
}

// EventBus maintains a bounded ring buffer of recent events and fans out live
// updates to subscribed SSE listeners without ever blocking publishers.
type EventBus struct {
	mu      sync.Mutex
	maxSize int
	seq     uint64
	history []Event
	subs    map[chan Event]struct{}
}

func NewEventBus(maxSize int) *EventBus {
	if maxSize < 32 {
		maxSize = 32
	}
	return &EventBus{
		maxSize: maxSize,
		history: make([]Event, 0, maxSize),
		subs:    make(map[chan Event]struct{}),
	}
}

func (b *EventBus) Publish(ev Event) {
	b.mu.Lock()
	b.seq++
	ev.Seq = b.seq
	if ev.Time.IsZero() {
		ev.Time = time.Now()
	}
	if len(b.history) >= b.maxSize {
		copy(b.history, b.history[1:])
		b.history[len(b.history)-1] = ev
	} else {
		b.history = append(b.history, ev)
	}
	for ch := range b.subs {
		select {
		case ch <- ev:
		default:
			// Drop for slow consumer so proxy hot path never blocks.
		}
	}
	b.mu.Unlock()
}

func (b *EventBus) History() []Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Event, len(b.history))
	copy(out, b.history)
	return out
}

func (b *EventBus) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 64)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, ch)
			close(ch)
			b.mu.Unlock()
		})
	}
	return ch, cancel
}
