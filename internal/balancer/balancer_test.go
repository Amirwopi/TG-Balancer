package balancer

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"tgbalancer/internal/config"
	"tgbalancer/internal/mtproto"
)

func TestBalancerLowestPingSpeedAndCountrySelection(t *testing.T) {
	cfg := config.Default()
	cfg.GeoIPCacheFile = ""
	cfg.Strategy = config.StrategyLowestPing
	cfg.TargetSpeedMBps = 2.0
	cfg.HysteresisMs = 15

	b := New(cfg)
	b.geo = nil // offline deterministic test

	key := "0123456789abcdeffedcba9876543210"
	added, _, _ := b.ImportText(
		"10.0.0.1:443:dd"+key+"\n"+
			"10.0.0.2:443:dd"+key+"\n"+
			"10.0.0.3:443:dd"+key+"\n",
		false,
	)
	if added != 3 {
		t.Fatalf("added = %d, want 3", added)
	}

	// Mock MTProto probes with distinct latencies.
	b.probeFn = func(ctx context.Context, p mtproto.ProxySpec, dc int16) (mtproto.ProbeResult, error) {
		switch p.Host {
		case "10.0.0.1":
			return mtproto.ProbeResult{RTT: 90 * time.Millisecond, TCPDuration: 30 * time.Millisecond}, nil
		case "10.0.0.2":
			return mtproto.ProbeResult{RTT: 130 * time.Millisecond, TCPDuration: 45 * time.Millisecond}, nil
		default:
			return mtproto.ProbeResult{RTT: 210 * time.Millisecond, TCPDuration: 60 * time.Millisecond}, nil
		}
	}
	b.CheckAll(context.Background())

	// Assign countries directly for deterministic country-routing tests.
	b.mu.Lock()
	for _, e := range b.entries {
		switch e.Spec.Host {
		case "10.0.0.1":
			e.CountryCode, e.CountryName = "DE", "Germany"
		case "10.0.0.2":
			e.CountryCode, e.CountryName = "NL", "Netherlands"
		case "10.0.0.3":
			e.CountryCode, e.CountryName = "FI", "Finland"
		}
	}
	b.mu.Unlock()

	// 1. Lowest ping chooses 10.0.0.1 (90ms, DE).
	cands := b.selectCandidates(3)
	if len(cands) != 3 || cands[0].Spec.Host != "10.0.0.1" {
		t.Fatalf("expected 10.0.0.1 first, got %+v", cands)
	}

	// 2. Speed-aware scoring: if 10.0.0.1 is throttled to 0.25 MB/s while 10.0.0.2 sustains 3.2 MB/s,
	// 10.0.0.2 should overtake 10.0.0.1 cleanly!
	b.mu.Lock()
	for _, e := range b.entries {
		if e.Spec.Host == "10.0.0.1" {
			e.DownloadMBps = 0.25
			e.SpeedSamples = 5
		}
		if e.Spec.Host == "10.0.0.2" {
			e.DownloadMBps = 3.2
			e.SpeedSamples = 5
		}
	}
	b.mu.Unlock()

	cands = b.selectCandidates(3)
	if cands[0].Spec.Host != "10.0.0.2" {
		t.Fatalf("expected fast 10.0.0.2 (3.2 MB/s) to beat throttled 10.0.0.1 (0.25 MB/s), got %s", cands[0].Spec.Host)
	}

	// 3. Country selector: pick FI -> routes to 10.0.0.3!
	if err := b.UpdateRoutingConfig(RoutingUpdate{
		Strategy:           config.StrategyLowestPing,
		TopN:               3,
		HysteresisMs:       15,
		TargetSpeedMBps:    2.0,
		PreferredCountries: []string{"fi"},
	}); err != nil {
		t.Fatalf("UpdateRoutingConfig: %v", err)
	}
	cands = b.selectCandidates(3)
	if cands[0].Spec.Host != "10.0.0.3" {
		t.Fatalf("expected FI proxy 10.0.0.3 when country=FI, got %s", cands[0].Spec.Host)
	}

	// 4. Snapshot exposes country breakdown properly.
	snap := b.Snapshot()
	if len(snap.Countries) != 3 {
		t.Fatalf("countries count = %d, want 3", len(snap.Countries))
	}
}

func TestBalancerDialFailoverAndTopNWeighted(t *testing.T) {
	cfg := config.Default()
	cfg.GeoIPCacheFile = ""
	cfg.Strategy = config.StrategyTopNWeighted
	cfg.TopN = 2
	cfg.MaxDialAttempts = 3

	b := New(cfg)
	b.geo = nil

	key := "0123456789abcdeffedcba9876543210"
	b.ImportText("10.0.0.1:443:dd"+key+"\n10.0.0.2:443:dd"+key+"\n", false)
	b.probeFn = func(ctx context.Context, p mtproto.ProxySpec, dc int16) (mtproto.ProbeResult, error) {
		if p.Host == "10.0.0.1" {
			return mtproto.ProbeResult{RTT: 60 * time.Millisecond}, nil
		}
		return mtproto.ProbeResult{RTT: 110 * time.Millisecond}, nil
	}
	b.CheckAll(context.Background())

	var attempts atomic.Int32
	b.dialFn = func(ctx context.Context, p mtproto.ProxySpec, dc int16, proto [4]byte) (*mtproto.UpstreamConn, error) {
		attempts.Add(1)
		if p.Host == "10.0.0.1" {
			return nil, errors.New("connection reset by peer")
		}
		return &mtproto.UpstreamConn{TCPDuration: 20 * time.Millisecond}, nil
	}

	// Force lowest-ping so 10.0.0.1 is tried first and fails over to 10.0.0.2.
	_ = b.UpdateRoutingConfig(RoutingUpdate{
		Strategy: config.StrategyLowestPing,
		TopN:     2,
	})
	_, lease, err := b.DialWithFailover(context.Background(), 2, mtproto.ProtocolAbridged)
	if err != nil {
		t.Fatalf("expected failover to succeed, got %v", err)
	}
	defer lease.Release()
	if lease.Address() != "10.0.0.2:443" {
		t.Fatalf("expected failover lease on 10.0.0.2:443, got %s", lease.Address())
	}
	if attempts.Load() < 2 {
		t.Fatalf("expected at least 2 dial attempts, got %d", attempts.Load())
	}
	if b.Snapshot().Stats.TotalFailovers != 1 {
		t.Fatalf("expected 1 failover recorded, got %d", b.Snapshot().Stats.TotalFailovers)
	}
}

func TestCheckAllCancellationNoDeadlock(t *testing.T) {
	cfg := config.Default()
	cfg.GeoIPCacheFile = ""
	cfg.CheckConcurrency = 2

	b := New(cfg)
	b.geo = nil

	key := "0123456789abcdeffedcba9876543210"
	b.ImportText(
		"10.0.1.1:443:dd"+key+"\n"+
			"10.0.1.2:443:dd"+key+"\n"+
			"10.0.1.3:443:dd"+key+"\n"+
			"10.0.1.4:443:dd"+key+"\n"+
			"10.0.1.5:443:dd"+key+"\n",
		false,
	)

	started := make(chan struct{}, 2)
	b.probeFn = func(ctx context.Context, p mtproto.ProxySpec, dc int16) (mtproto.ProbeResult, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return mtproto.ProbeResult{}, ctx.Err()
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		b.CheckAll(ctx)
		close(done)
	}()

	// Wait until concurrency slots are saturated, then cancel.
	<-started
	<-started
	cancel()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("CheckAll deadlocked after context cancellation")
	}
}

func TestBalancerHappyEyeballsRacing(t *testing.T) {
	cfg := config.Default()
	cfg.GeoIPCacheFile = ""
	cfg.Strategy = config.StrategyLowestPing
	cfg.RaceDelayMs = 60
	cfg.DialTimeoutMs = 2000
	cfg.MaxDialAttempts = 3

	b := New(cfg)
	b.geo = nil

	key := "0123456789abcdeffedcba9876543210"
	b.ImportText("10.0.2.1:443:dd"+key+"\n10.0.2.2:443:dd"+key+"\n", false)
	b.probeFn = func(ctx context.Context, p mtproto.ProxySpec, dc int16) (mtproto.ProbeResult, error) {
		if p.Host == "10.0.2.1" {
			return mtproto.ProbeResult{RTT: 50 * time.Millisecond, TCPDuration: 20 * time.Millisecond}, nil
		}
		return mtproto.ProbeResult{RTT: 80 * time.Millisecond, TCPDuration: 30 * time.Millisecond}, nil
	}
	b.CheckAll(context.Background())

	// Primary stalls for 800ms, backup responds in 15ms -> Happy Eyeballs should
	// race backup after 60ms and complete well under 300ms!
	b.dialFn = func(ctx context.Context, p mtproto.ProxySpec, dc int16, proto [4]byte) (*mtproto.UpstreamConn, error) {
		if p.Host == "10.0.2.1" {
			select {
			case <-time.After(800 * time.Millisecond):
				return &mtproto.UpstreamConn{TCPDuration: 800 * time.Millisecond}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		time.Sleep(15 * time.Millisecond)
		return &mtproto.UpstreamConn{TCPDuration: 15 * time.Millisecond}, nil
	}

	t0 := time.Now()
	_, lease, err := b.DialWithFailover(context.Background(), 2, mtproto.ProtocolAbridged)
	elapsed := time.Since(t0)
	if err != nil {
		t.Fatalf("DialWithFailover race failed: %v", err)
	}
	defer lease.Release()

	if lease.Address() != "10.0.2.2:443" {
		t.Fatalf("expected fast backup 10.0.2.2:443 to win race, got %s", lease.Address())
	}
	if elapsed > 400*time.Millisecond {
		t.Fatalf("Happy Eyeballs race took too long: %v", elapsed)
	}
}
