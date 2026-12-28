package balancer

import (
	"context"
	"fmt"
	"math"
	"os"
	"sync"
	"time"
)

const (
	schedulerTickInterval = 3 * time.Second
	fileWatchInterval     = 2 * time.Second
	geoTickInterval       = 10 * time.Second
	maxDeadBackoff        = 5 * time.Minute
)

// RunBackground starts the periodic MTProto health checker, GeoIP country
// resolver, and optional proxies.txt hot-reloader until ctx is canceled.
func (b *Balancer) RunBackground(ctx context.Context, proxiesFile string) {
	var wg sync.WaitGroup

	// Resolve countries asynchronously alongside initial MTProto probes.
	wg.Add(1)
	go func() {
		defer wg.Done()
		b.runGeoWorker(ctx)
	}()

	// Run an initial check sweep right away on startup.
	b.CheckAll(ctx)

	wg.Add(1)
	go func() {
		defer wg.Done()
		b.runHealthScheduler(ctx)
	}()

	if proxiesFile != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b.runFileWatcher(ctx, proxiesFile)
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		b.runAutoFetcher(ctx, proxiesFile)
	}()

	wg.Wait()
}

func (b *Balancer) runAutoFetcher(ctx context.Context, proxiesFile string) {
	// Seed lastFetchAt from proxiesFile mtime if not already fetched during startup,
	// so restarts preserve the exact 6-hour cadence and immediately refresh stale lists.
	b.mu.Lock()
	if b.lastFetchAt.IsZero() && proxiesFile != "" && len(b.entries) > 0 {
		if st, err := os.Stat(proxiesFile); err == nil {
			b.lastFetchAt = st.ModTime()
		}
	}
	b.mu.Unlock()

	tryAutoFetch := func(allowLowHealthy bool) {
		cfg := b.Config()
		if cfg.AutoFetchIntervalMin <= 0 || len(cfg.Channels) == 0 {
			return
		}
		interval := time.Duration(cfg.AutoFetchIntervalMin) * time.Minute
		b.mu.RLock()
		lastFetch := b.lastFetchAt
		b.mu.RUnlock()

		now := b.nowFn()
		duePeriodic := lastFetch.IsZero() || now.Sub(lastFetch) >= interval
		lowHealthy := false
		if allowLowHealthy && !duePeriodic {
			snap := b.Snapshot()
			lowHealthy = snap.Stats.HealthyProxies < 3 && now.Sub(lastFetch) >= 5*time.Minute
		}
		if !duePeriodic && !lowHealthy {
			return
		}

		// Record attempt timestamp up-front to avoid tight retry loops if offline.
		b.mu.Lock()
		b.lastFetchAt = now
		b.mu.Unlock()

		fetchCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		b.FetchSources(fetchCtx, cfg.Channels, cfg.FetchProxy)
		cancel()
	}

	// Immediately refresh on startup if the cached list is missing or older than the interval (e.g. 6h).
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

func (b *Balancer) runHealthScheduler(ctx context.Context) {
	ticker := time.NewTicker(schedulerTickInterval)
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
}

func (b *Balancer) runGeoWorker(ctx context.Context) {
	b.ResolveMissingCountries(ctx)
	ticker := time.NewTicker(geoTickInterval)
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

// ResolveMissingCountries looks up country metadata for any proxies that don't
// yet have a CountryCode assigned.
func (b *Balancer) ResolveMissingCountries(ctx context.Context) {
	if b.geo == nil || ctx.Err() != nil {
		return
	}

	b.mu.RLock()
	hosts := make([]string, 0)
	seen := make(map[string]struct{})
	for _, id := range b.order {
		e := b.entries[id]
		if e == nil || e.CountryCode != "" {
			continue
		}
		if _, dup := seen[e.Spec.Host]; !dup {
			seen[e.Spec.Host] = struct{}{}
			hosts = append(hosts, e.Spec.Host)
		}
	}
	b.mu.RUnlock()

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

func (b *Balancer) runFileWatcher(ctx context.Context, proxiesFile string) {
	ticker := time.NewTicker(fileWatchInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			added, removed, err := b.LoadProxiesFile(proxiesFile, true)
			if err != nil {
				continue
			}
			if added > 0 || removed > 0 {
				b.events.Publish(Event{
					Level:   "info",
					Kind:    "reload",
					Message: fmt.Sprintf("Hot-reloaded %s (+%d added, -%d removed)", proxiesFile, added, removed),
				})
			}
		}
	}
}

// CheckAll immediately probes every enabled proxy using bounded concurrency.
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

// CheckOne probes a single proxy by ID and returns true if it existed.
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
		b.checkIDs(ctx, due, len(due) >= 10)
	}
}

func (b *Balancer) checkIDs(ctx context.Context, ids []string, trackProgress bool) {
	if len(ids) == 0 || ctx.Err() != nil {
		return
	}

	b.mu.RLock()
	concurrency := b.cfg.CheckConcurrency
	b.mu.RUnlock()
	if concurrency < 1 {
		concurrency = 1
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
		go func(proxyID string) {
			defer wg.Done()
			defer func() { <-sem }()
			ok := b.probeSingle(ctx, proxyID)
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

func (b *Balancer) probeProgressSnapshot() ProbeProgress {
	b.probeMu.RLock()
	defer b.probeMu.RUnlock()

	if b.probeTotal <= 0 {
		return ProbeProgress{}
	}
	// Keep 100% completed state visible briefly (5s) so the UI can show completion cleanly.
	if !b.probeActive && !b.probeFinishedAt.IsZero() && time.Since(b.probeFinishedAt) > 5*time.Second {
		return ProbeProgress{}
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
			eta = max(int(math.Ceil(float64(remaining)/float64(max(b.cfg.CheckConcurrency, 1))*2.0)), 1)
		}
	}
	return ProbeProgress{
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
	probeDC := int16(b.cfg.ProbeDC)
	b.mu.Unlock()

	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	res, err := b.probeFn(probeCtx, spec, probeDC)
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

	prevStatus := e.Status
	e.LastChecked = now
	e.TotalChecks++

	if err != nil {
		e.ConsecutiveFails++
		e.LastError = shortErr(err)
		if prevStatus == StatusHealthy && e.ConsecutiveFails == 1 {
			e.Status = StatusDegraded
			e.NextCheckAt = now.Add(minDuration(interval/2, 10*time.Second))
		} else {
			e.Status = StatusDead
			shift := min(e.ConsecutiveFails-1, 3)
			backoff := interval << shift
			if backoff > maxDeadBackoff {
				backoff = maxDeadBackoff
			}
			e.NextCheckAt = now.Add(backoff)
		}
		if b.activePrimaryID == id && e.Status != StatusHealthy {
			b.activePrimaryID = ""
		}
		b.mu.Unlock()

		if prevStatus == StatusHealthy || prevStatus == StatusUnknown {
			b.events.Publish(Event{
				Level:   "warn",
				Kind:    "probe",
				ProxyID: id,
				Address: spec.Address(),
				Message: fmt.Sprintf("Proxy %s marked %s: %s", spec.Address(), e.Status, shortErr(err)),
			})
		}
		return false
	}

	// Probe succeeded with verified Telegram resPQ!
	rttMs := float64(res.RTT.Microseconds()) / 1000.0
	if rttMs < 1 {
		rttMs = 1
	}
	jitterMs := float64(res.Jitter.Microseconds()) / 1000.0
	if e.RTTMs <= 0 || prevStatus != StatusHealthy {
		e.RTTMs = rttMs
		e.JitterMs = jitterMs
	} else {
		e.RTTMs = (1-ewmaAlpha)*e.RTTMs + ewmaAlpha*rttMs
		e.JitterMs = (1-ewmaAlpha)*e.JitterMs + ewmaAlpha*jitterMs
	}
	e.LastRTTMs = int64(math.Round(rttMs))
	e.TCPMs = res.TCPDuration.Milliseconds()
	if e.TCPMs < 1 && res.TCPDuration > 0 {
		e.TCPMs = 1
	}
	e.HandshakeMs = res.HandshakeDuration.Milliseconds()
	e.ConnectMs = (res.TCPDuration + res.HandshakeDuration).Milliseconds()
	if e.ConnectMs < e.TCPMs {
		e.ConnectMs = e.TCPMs
	}
	e.SuccessChecks++
	e.ConsecutiveFails = 0
	e.CooldownUntil = time.Time{}
	e.LastSuccess = now
	e.LastError = ""
	e.Status = StatusHealthy
	e.NextCheckAt = now.Add(interval)
	b.mu.Unlock()

	if prevStatus != StatusHealthy {
		b.events.Publish(Event{
			Level:   "info",
			Kind:    "probe",
			ProxyID: id,
			Address: spec.Address(),
			DC:      res.ProbeDC,
			RTTMs:   int64(math.Round(rttMs)),
			Message: fmt.Sprintf("Proxy %s healthy (MTProto %.0fms, jitter %.0fms, TCP %dms)", spec.Address(), rttMs, jitterMs, res.TCPDuration.Milliseconds()),
		})
	}
	return true
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
