package webui

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tgbalancer/internal/balancer"
	"tgbalancer/internal/config"
	"tgbalancer/internal/webproxy"
)

//go:embed static/*
var staticFiles embed.FS

// Server exposes the embedded telemetry Web Dashboard, REST control API, and SSE stream
// for both the Telegram MTProto pool (:1080) and the Web SOCKS5/HTTP pool (:1081).
type Server struct {
	addr       string
	configPath string
	bal        *balancer.Balancer
	webBal     *webproxy.Balancer
	logger     *slog.Logger

	mu             sync.RWMutex
	baseCtx        context.Context
	checkingAll    atomic.Bool
	checkingWebAll atomic.Bool
}

// New creates a Web UI + API server bound to addr (default 127.0.0.1:9090).
func New(addr, configPath string, bal *balancer.Balancer, webBal *webproxy.Balancer, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		addr:       addr,
		configPath: configPath,
		bal:        bal,
		webBal:     webBal,
		logger:     logger,
		baseCtx:    context.Background(),
	}
}

// Handler constructs the complete HTTP router for production serving and testing.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Telegram MTProto Pool (:1080) endpoints
	mux.HandleFunc("GET /api/snapshot", s.handleSnapshot)
	mux.HandleFunc("GET /api/events", s.handleEventsSSE)
	mux.HandleFunc("GET /api/proxies/export", s.handleExportHealthy)
	mux.HandleFunc("POST /api/proxies/import", s.csrfGuard(s.handleImport))
	mux.HandleFunc("POST /api/proxies/fetch", s.csrfGuard(s.handleFetchSources))
	mux.HandleFunc("POST /api/proxies/check-all", s.csrfGuard(s.handleCheckAll))
	mux.HandleFunc("POST /api/proxies/purge-dead", s.csrfGuard(s.handlePurgeDead))
	mux.HandleFunc("POST /api/proxies/{id}/check", s.csrfGuard(s.handleCheckOne))
	mux.HandleFunc("POST /api/proxies/{id}/toggle", s.csrfGuard(s.handleToggle))
	mux.HandleFunc("POST /api/proxies/{id}/pin", s.csrfGuard(s.handlePin))
	mux.HandleFunc("DELETE /api/proxies/{id}", s.csrfGuard(s.handleDelete))
	mux.HandleFunc("PUT /api/config", s.csrfGuard(s.handleUpdateConfig))

	// Web HTTP/SOCKS5/SOCKS4 Pool (:1081) endpoints
	mux.HandleFunc("GET /api/web/snapshot", s.handleWebSnapshot)
	mux.HandleFunc("GET /api/web/proxies/export", s.handleWebExportHealthy)
	mux.HandleFunc("POST /api/web/proxies/import", s.csrfGuard(s.handleWebImport))
	mux.HandleFunc("POST /api/web/proxies/fetch", s.csrfGuard(s.handleWebFetchSources))
	mux.HandleFunc("POST /api/web/proxies/check-all", s.csrfGuard(s.handleWebCheckAll))
	mux.HandleFunc("POST /api/web/proxies/purge-dead", s.csrfGuard(s.handleWebPurgeDead))
	mux.HandleFunc("POST /api/web/proxies/{id}/check", s.csrfGuard(s.handleWebCheckOne))
	mux.HandleFunc("POST /api/web/proxies/{id}/toggle", s.csrfGuard(s.handleWebToggle))
	mux.HandleFunc("POST /api/web/proxies/{id}/pin", s.csrfGuard(s.handleWebPin))
	mux.HandleFunc("DELETE /api/web/proxies/{id}", s.csrfGuard(s.handleWebDelete))
	mux.HandleFunc("PUT /api/web/config", s.csrfGuard(s.handleWebUpdateConfig))

	sub, err := fs.Sub(staticFiles, "static")
	if err == nil {
		fileServer := http.FileServer(http.FS(sub))
		mux.Handle("/", fileServer)
	}

	return securityHeaders(mux)
}

// ListenAndServe runs the HTTP dashboard until ctx is canceled.
func (s *Server) ListenAndServe(ctx context.Context) error {
	s.mu.Lock()
	s.baseCtx = ctx
	s.mu.Unlock()

	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("listen webui on %s: %w", s.addr, err)
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		s.logger.Info("Web dashboard listening", "url", "http://"+ln.Addr().String())
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return <-errCh
	case err := <-errCh:
		return err
	}
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.bal.Snapshot())
}

func (s *Server) handleWebSnapshot(w http.ResponseWriter, r *http.Request) {
	if s.webBal == nil {
		writeJSON(w, http.StatusOK, webproxy.Snapshot{})
		return
	}
	writeJSON(w, http.StatusOK, s.webBal.Snapshot())
}

func (s *Server) handleEventsSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	sendEvent := func(name string, payload any) bool {
		raw, err := json.Marshal(payload)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, raw); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	if !sendEvent("snapshot", s.bal.Snapshot()) {
		return
	}
	if s.webBal != nil {
		if !sendEvent("web_snapshot", s.webBal.Snapshot()) {
			return
		}
	}
	if !sendEvent("history", s.bal.Events().History()) {
		return
	}

	ch, unsub := s.bal.Events().Subscribe()
	defer unsub()

	// Tick every 500ms so active probe progress bars stream smoothly, while keeping
	// idle updates lightweight (every 4th tick = 2s).
	snapTicker := time.NewTicker(500 * time.Millisecond)
	defer snapTicker.Stop()
	tickCount := 0

	for {
		select {
		case <-r.Context().Done():
			return
		case ev, open := <-ch:
			if !open {
				return
			}
			if !sendEvent("log", ev) {
				return
			}
		case <-snapTicker.C:
			tickCount++
			mtSnap := s.bal.Snapshot()
			var webSnap webproxy.Snapshot
			webActive := false
			if s.webBal != nil {
				webSnap = s.webBal.Snapshot()
				webActive = webSnap.Stats.ProbeProgress.Active || webSnap.Stats.ProbeProgress.Total > 0
			}
			mtActive := mtSnap.Stats.ProbeProgress.Active || mtSnap.Stats.ProbeProgress.Total > 0
			if !mtActive && !webActive && tickCount%4 != 0 {
				continue
			}
			if !sendEvent("snapshot", mtSnap) {
				return
			}
			if s.webBal != nil {
				if !sendEvent("web_snapshot", webSnap) {
					return
				}
			}
		}
	}
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 2*1024*1024)
	var req struct {
		Text    string `json:"text"`
		Replace bool   `json:"replace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}

	added, dups, invalid := s.bal.ImportText(req.Text, req.Replace)
	cfg := s.bal.Config()
	if cfg.ProxiesFile != "" {
		_ = s.bal.SaveProxiesFile(cfg.ProxiesFile)
	}

	// Smart auto-classification: any SOCKS5/HTTP links in the pasted text also go to port 1081!
	webAdded := 0
	if s.webBal != nil {
		wa, _, _ := s.webBal.ImportText(req.Text, "", false, false)
		webAdded = wa
		if wa > 0 && cfg.WebProxiesFile != "" {
			_ = s.webBal.SaveProxiesFile(cfg.WebProxiesFile)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"added":      added,
		"web_added":  webAdded,
		"duplicates": dups,
		"invalid":    invalid,
	})
}

func (s *Server) handleWebImport(w http.ResponseWriter, r *http.Request) {
	if s.webBal == nil {
		writeErr(w, http.StatusServiceUnavailable, "web proxy balancer disabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2*1024*1024)
	var req struct {
		Text    string `json:"text"`
		Replace bool   `json:"replace"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}

	webAdded, dups, invalid := s.webBal.ImportText(req.Text, "", true, req.Replace)
	cfg := s.bal.Config()
	if cfg.WebProxiesFile != "" {
		_ = s.webBal.SaveProxiesFile(cfg.WebProxiesFile)
	}

	// Also auto-route any MTProto links pasted here to the :1080 Telegram pool!
	mtAdded, _, _ := s.bal.ImportText(req.Text, false)
	if mtAdded > 0 && cfg.ProxiesFile != "" {
		_ = s.bal.SaveProxiesFile(cfg.ProxiesFile)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"added":      webAdded,
		"mt_added":   mtAdded,
		"duplicates": dups,
		"invalid":    invalid,
	})
}

func (s *Server) handleFetchSources(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var req struct {
		Sources              []string `json:"sources"`
		FetchProxy           string   `json:"fetch_proxy"`
		SaveChannels         bool     `json:"save_channels"`
		AutoFetchIntervalMin *int     `json:"auto_fetch_interval_min"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if len(req.Sources) > 50 {
		writeErr(w, http.StatusBadRequest, "too many sources (max 50 per request)")
		return
	}

	if req.SaveChannels || req.AutoFetchIntervalMin != nil {
		cfg := s.bal.Config()
		upd := balancer.RoutingUpdate{
			Strategy:             cfg.Strategy,
			TopN:                 cfg.TopN,
			HysteresisMs:         cfg.HysteresisMs,
			TargetSpeedMBps:      cfg.TargetSpeedMBps,
			PreferredCountries:   cfg.PreferredCountries,
			StrictCountryFilter:  cfg.StrictCountryFilter,
			FetchProxy:           firstNonEmpty(req.FetchProxy, cfg.FetchProxy),
			AutoFetchIntervalMin: req.AutoFetchIntervalMin,
		}
		if req.SaveChannels {
			upd.Channels = req.Sources
		}
		_ = s.bal.UpdateRoutingConfig(upd)
		if req.AutoFetchIntervalMin != nil && s.webBal != nil {
			wcur := s.webBal.Config()
			_ = s.webBal.UpdateRoutingConfig(webproxy.RoutingUpdate{
				Strategy:             wcur.Strategy,
				TopN:                 wcur.TopN,
				HysteresisMs:         wcur.HysteresisMs,
				TargetSpeedMBps:      wcur.TargetSpeedMBps,
				PreferredCountries:   wcur.WebPreferredCountries,
				StrictCountryFilter:  wcur.WebStrictCountryFilter,
				FetchProxy:           wcur.FetchProxy,
				AutoFetchIntervalMin: req.AutoFetchIntervalMin,
			})
		}
		s.persistConfig()
	}

	fetchCtx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	summary := s.bal.FetchSources(fetchCtx, req.Sources, req.FetchProxy)
	if summary.WebAdded > 0 && s.webBal != nil {
		if wf := s.bal.Config().WebProxiesFile; wf != "" {
			_ = s.webBal.SaveProxiesFile(wf)
		}
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleWebFetchSources(w http.ResponseWriter, r *http.Request) {
	if s.webBal == nil {
		writeErr(w, http.StatusServiceUnavailable, "web proxy balancer disabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	var req struct {
		Sources              []string `json:"sources"`
		FetchProxy           string   `json:"fetch_proxy"`
		SaveChannels         bool     `json:"save_channels"`
		AutoFetchIntervalMin *int     `json:"auto_fetch_interval_min"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if len(req.Sources) > 50 {
		writeErr(w, http.StatusBadRequest, "too many sources (max 50 per request)")
		return
	}

	if req.SaveChannels || req.AutoFetchIntervalMin != nil {
		cur := s.webBal.Config()
		wupd := webproxy.RoutingUpdate{
			Strategy:             cur.Strategy,
			TopN:                 cur.TopN,
			HysteresisMs:         cur.HysteresisMs,
			TargetSpeedMBps:      cur.TargetSpeedMBps,
			PreferredCountries:   cur.WebPreferredCountries,
			StrictCountryFilter:  cur.WebStrictCountryFilter,
			FetchProxy:           firstNonEmpty(req.FetchProxy, cur.FetchProxy),
			AutoFetchIntervalMin: req.AutoFetchIntervalMin,
		}
		if req.SaveChannels {
			wupd.WebSources = req.Sources
			wupd.HasWebSources = true
		}
		_ = s.webBal.UpdateRoutingConfig(wupd)
		if req.AutoFetchIntervalMin != nil {
			mcur := s.bal.Config()
			_ = s.bal.UpdateRoutingConfig(balancer.RoutingUpdate{
				Strategy:             mcur.Strategy,
				TopN:                 mcur.TopN,
				HysteresisMs:         mcur.HysteresisMs,
				TargetSpeedMBps:      mcur.TargetSpeedMBps,
				PreferredCountries:   mcur.PreferredCountries,
				StrictCountryFilter:  mcur.StrictCountryFilter,
				FetchProxy:           mcur.FetchProxy,
				AutoFetchIntervalMin: req.AutoFetchIntervalMin,
			})
		}
		s.persistConfig()
	}

	fetchCtx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()

	summary := s.webBal.FetchSources(fetchCtx, req.Sources, req.FetchProxy)
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleExportHealthy(w http.ResponseWriter, r *http.Request) {
	content := s.bal.ExportHealthy()
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="healthy-mtproto-proxies.txt"`)
	_, _ = io.WriteString(w, content)
}

func (s *Server) handleWebExportHealthy(w http.ResponseWriter, r *http.Request) {
	content := ""
	if s.webBal != nil {
		content = s.webBal.ExportHealthy()
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="healthy-web-proxies.txt"`)
	_, _ = io.WriteString(w, content)
}

func (s *Server) handleCheckAll(w http.ResponseWriter, r *http.Request) {
	if !s.checkingAll.CompareAndSwap(false, true) {
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "already_checking"})
		return
	}
	s.mu.RLock()
	parentCtx := s.baseCtx
	s.mu.RUnlock()

	go func() {
		defer s.checkingAll.Store(false)
		ctx, cancel := context.WithTimeout(parentCtx, 2*time.Minute)
		defer cancel()
		s.bal.CheckAll(ctx)
		s.bal.ResolveMissingCountries(ctx)
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "checking"})
}

func (s *Server) handleWebCheckAll(w http.ResponseWriter, r *http.Request) {
	if s.webBal == nil {
		writeErr(w, http.StatusServiceUnavailable, "web proxy balancer disabled")
		return
	}
	if !s.checkingWebAll.CompareAndSwap(false, true) {
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "already_checking"})
		return
	}
	s.mu.RLock()
	parentCtx := s.baseCtx
	s.mu.RUnlock()

	go func() {
		defer s.checkingWebAll.Store(false)
		ctx, cancel := context.WithTimeout(parentCtx, 2*time.Minute)
		defer cancel()
		s.webBal.CheckAll(ctx)
		s.webBal.ResolveMissingCountries(ctx)
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "checking"})
}

func (s *Server) handleCheckOne(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeErr(w, http.StatusBadRequest, "missing proxy id")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if !s.bal.CheckOne(ctx, id) {
		writeErr(w, http.StatusNotFound, "proxy not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleWebCheckOne(w http.ResponseWriter, r *http.Request) {
	if s.webBal == nil {
		writeErr(w, http.StatusServiceUnavailable, "web proxy balancer disabled")
		return
	}
	id := r.PathValue("id")
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if !s.webBal.CheckOne(ctx, id) {
		writeErr(w, http.StatusNotFound, "web proxy not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleToggle(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	id := r.PathValue("id")
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !s.bal.SetEnabled(id, req.Enabled) {
		writeErr(w, http.StatusNotFound, "proxy not found")
		return
	}
	if pf := s.bal.Config().ProxiesFile; pf != "" {
		_ = s.bal.SaveProxiesFile(pf)
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "enabled": req.Enabled})
}

func (s *Server) handleWebToggle(w http.ResponseWriter, r *http.Request) {
	if s.webBal == nil {
		writeErr(w, http.StatusServiceUnavailable, "web proxy balancer disabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	id := r.PathValue("id")
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !s.webBal.SetEnabled(id, req.Enabled) {
		writeErr(w, http.StatusNotFound, "web proxy not found")
		return
	}
	if wf := s.bal.Config().WebProxiesFile; wf != "" {
		_ = s.webBal.SaveProxiesFile(wf)
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "enabled": req.Enabled})
}

func (s *Server) handlePin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	id := r.PathValue("id")
	var req struct {
		Pinned bool `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !s.bal.SetPinned(id, req.Pinned) {
		writeErr(w, http.StatusNotFound, "proxy not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "pinned": req.Pinned})
}

func (s *Server) handleWebPin(w http.ResponseWriter, r *http.Request) {
	if s.webBal == nil {
		writeErr(w, http.StatusServiceUnavailable, "web proxy balancer disabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	id := r.PathValue("id")
	var req struct {
		Pinned bool `json:"pinned"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if !s.webBal.SetPinned(id, req.Pinned) {
		writeErr(w, http.StatusNotFound, "web proxy not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "pinned": req.Pinned})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.bal.RemoveProxy(id) {
		writeErr(w, http.StatusNotFound, "proxy not found")
		return
	}
	if pf := s.bal.Config().ProxiesFile; pf != "" {
		_ = s.bal.SaveProxiesFile(pf)
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

func (s *Server) handleWebDelete(w http.ResponseWriter, r *http.Request) {
	if s.webBal == nil {
		writeErr(w, http.StatusServiceUnavailable, "web proxy balancer disabled")
		return
	}
	id := r.PathValue("id")
	if !s.webBal.RemoveProxy(id) {
		writeErr(w, http.StatusNotFound, "web proxy not found")
		return
	}
	if wf := s.bal.Config().WebProxiesFile; wf != "" {
		_ = s.webBal.SaveProxiesFile(wf)
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

func (s *Server) handlePurgeDead(w http.ResponseWriter, r *http.Request) {
	removed := s.bal.PurgeDead()
	if pf := s.bal.Config().ProxiesFile; pf != "" {
		_ = s.bal.SaveProxiesFile(pf)
	}
	writeJSON(w, http.StatusOK, map[string]int{"removed": removed})
}

func (s *Server) handleWebPurgeDead(w http.ResponseWriter, r *http.Request) {
	if s.webBal == nil {
		writeErr(w, http.StatusServiceUnavailable, "web proxy balancer disabled")
		return
	}
	removed := s.webBal.PurgeDead()
	if wf := s.bal.Config().WebProxiesFile; wf != "" {
		_ = s.webBal.SaveProxiesFile(wf)
	}
	writeJSON(w, http.StatusOK, map[string]int{"removed": removed})
}

func (s *Server) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	cur := s.bal.Config()
	var req struct {
		Strategy             *config.Strategy `json:"strategy"`
		TopN                 *int             `json:"top_n"`
		HysteresisMs         *int             `json:"hysteresis_ms"`
		TargetSpeedMBps      *float64         `json:"target_speed_mbps"`
		PreferredCountries   *[]string        `json:"preferred_countries"`
		StrictCountryFilter  *bool            `json:"strict_country_filter"`
		FetchProxy           *string          `json:"fetch_proxy"`
		Channels             *[]string        `json:"channels"`
		AutoFetchIntervalMin *int             `json:"auto_fetch_interval_min"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	upd := balancer.RoutingUpdate{
		Strategy:             cur.Strategy,
		TopN:                 cur.TopN,
		HysteresisMs:         cur.HysteresisMs,
		TargetSpeedMBps:      cur.TargetSpeedMBps,
		PreferredCountries:   cur.PreferredCountries,
		StrictCountryFilter:  cur.StrictCountryFilter,
		FetchProxy:           cur.FetchProxy,
		Channels:             cur.Channels,
		AutoFetchIntervalMin: req.AutoFetchIntervalMin,
	}
	if req.Strategy != nil {
		upd.Strategy = *req.Strategy
	}
	if req.TopN != nil {
		upd.TopN = *req.TopN
	}
	if req.HysteresisMs != nil {
		upd.HysteresisMs = *req.HysteresisMs
	}
	if req.TargetSpeedMBps != nil {
		upd.TargetSpeedMBps = *req.TargetSpeedMBps
	}
	if req.PreferredCountries != nil {
		upd.PreferredCountries = *req.PreferredCountries
	}
	if req.StrictCountryFilter != nil {
		upd.StrictCountryFilter = *req.StrictCountryFilter
	}
	if req.FetchProxy != nil {
		upd.FetchProxy = *req.FetchProxy
	}
	if req.Channels != nil {
		upd.Channels = *req.Channels
	}

	if err := s.bal.UpdateRoutingConfig(upd); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.AutoFetchIntervalMin != nil && s.webBal != nil {
		wcur := s.webBal.Config()
		_ = s.webBal.UpdateRoutingConfig(webproxy.RoutingUpdate{
			Strategy:             wcur.Strategy,
			TopN:                 wcur.TopN,
			HysteresisMs:         wcur.HysteresisMs,
			TargetSpeedMBps:      wcur.TargetSpeedMBps,
			PreferredCountries:   wcur.WebPreferredCountries,
			StrictCountryFilter:  wcur.WebStrictCountryFilter,
			FetchProxy:           wcur.FetchProxy,
			AutoFetchIntervalMin: req.AutoFetchIntervalMin,
		})
	}
	s.persistConfig()
	writeJSON(w, http.StatusOK, s.bal.Snapshot().Stats)
}

func (s *Server) handleWebUpdateConfig(w http.ResponseWriter, r *http.Request) {
	if s.webBal == nil {
		writeErr(w, http.StatusServiceUnavailable, "web proxy balancer disabled")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64*1024)
	cur := s.webBal.Config()
	var req struct {
		Strategy             *config.Strategy `json:"strategy"`
		TopN                 *int             `json:"top_n"`
		HysteresisMs         *int             `json:"hysteresis_ms"`
		TargetSpeedMBps      *float64         `json:"target_speed_mbps"`
		PreferredCountries   *[]string        `json:"preferred_countries"`
		StrictCountryFilter  *bool            `json:"strict_country_filter"`
		FetchProxy           *string          `json:"fetch_proxy"`
		WebSources           *[]string        `json:"web_sources"`
		AutoFetchIntervalMin *int             `json:"auto_fetch_interval_min"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	upd := webproxy.RoutingUpdate{
		Strategy:             cur.Strategy,
		TopN:                 cur.TopN,
		HysteresisMs:         cur.HysteresisMs,
		TargetSpeedMBps:      cur.TargetSpeedMBps,
		PreferredCountries:   cur.WebPreferredCountries,
		StrictCountryFilter:  cur.WebStrictCountryFilter,
		FetchProxy:           cur.FetchProxy,
		WebSources:           cur.WebSources,
		AutoFetchIntervalMin: req.AutoFetchIntervalMin,
	}
	if req.Strategy != nil {
		upd.Strategy = *req.Strategy
	}
	if req.TopN != nil {
		upd.TopN = *req.TopN
	}
	if req.HysteresisMs != nil {
		upd.HysteresisMs = *req.HysteresisMs
	}
	if req.TargetSpeedMBps != nil {
		upd.TargetSpeedMBps = *req.TargetSpeedMBps
	}
	if req.PreferredCountries != nil {
		upd.PreferredCountries = *req.PreferredCountries
	}
	if req.StrictCountryFilter != nil {
		upd.StrictCountryFilter = *req.StrictCountryFilter
	}
	if req.FetchProxy != nil {
		upd.FetchProxy = *req.FetchProxy
	}
	if req.WebSources != nil {
		upd.WebSources = *req.WebSources
		upd.HasWebSources = true
	}

	if err := s.webBal.UpdateRoutingConfig(upd); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.AutoFetchIntervalMin != nil {
		mcur := s.bal.Config()
		_ = s.bal.UpdateRoutingConfig(balancer.RoutingUpdate{
			Strategy:             mcur.Strategy,
			TopN:                 mcur.TopN,
			HysteresisMs:         mcur.HysteresisMs,
			TargetSpeedMBps:      mcur.TargetSpeedMBps,
			PreferredCountries:   mcur.PreferredCountries,
			StrictCountryFilter:  mcur.StrictCountryFilter,
			FetchProxy:           mcur.FetchProxy,
			AutoFetchIntervalMin: req.AutoFetchIntervalMin,
		})
	}
	s.persistConfig()
	writeJSON(w, http.StatusOK, s.webBal.Snapshot().Stats)
}

func (s *Server) persistConfig() {
	if s.configPath == "" {
		return
	}
	merged := s.bal.Config()
	if s.webBal != nil {
		wcfg := s.webBal.Config()
		merged.WebPreferredCountries = wcfg.WebPreferredCountries
		merged.WebStrictCountryFilter = wcfg.WebStrictCountryFilter
		merged.WebSources = wcfg.WebSources
	}
	_ = config.Save(s.configPath, merged)
}

// csrfGuard blocks cross-origin state-mutating browser requests while allowing
// exact same-origin dashboard requests and local non-browser CLI/curl calls.
func (s *Server) csrfGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !strings.EqualFold(u.Host, r.Host) {
				writeErr(w, http.StatusForbidden, "cross-origin request blocked")
				return
			}
		} else if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" && sfs != "same-origin" && sfs != "none" {
			writeErr(w, http.StatusForbidden, "cross-site request blocked")
			return
		}
		next(w, r)
	}
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}
