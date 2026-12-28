package webui

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"tgbalancer/internal/balancer"
	"tgbalancer/internal/config"
	"tgbalancer/internal/webproxy"
)

func TestWebUIEndpointsAndCSRFGuard(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.ProxiesFile = filepath.Join(dir, "proxies.txt")
	cfg.WebProxiesFile = filepath.Join(dir, "web_proxies.txt")
	cfg.GeoIPCacheFile = ""

	bal := balancer.New(cfg)
	webBal := webproxy.New(cfg, bal.Events())
	srv := New("127.0.0.1:0", filepath.Join(dir, "config.json"), bal, webBal, slog.New(slog.NewTextHandler(io.Discard, nil)))
	handler := srv.Handler()

	// 1. Cross-origin POST (including different localhost port) must be blocked by CSRF guard.
	for _, origin := range []string{"https://evil.example.com", "http://localhost:3000"} {
		badReq := httptest.NewRequest(http.MethodPost, "/api/proxies/import", bytes.NewBufferString(`{"text":""}`))
		badReq.Host = "127.0.0.1:9090"
		badReq.Header.Set("Origin", origin)
		badRec := httptest.NewRecorder()
		handler.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for cross-origin POST from %q, got %d", origin, badRec.Code)
		}
	}

	// 2. Import proxy via API.
	key := "0123456789abcdeffedcba9876543210"
	impBody := `{"text":"tg://proxy?server=1.2.3.4&port=443&secret=dd` + key + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/proxies/import", bytes.NewBufferString(impBody))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d, body = %s", rec.Code, rec.Body.String())
	}

	// 3. Snapshot shows 1 proxy.
	sReq := httptest.NewRequest(http.MethodGet, "/api/snapshot", nil)
	sRec := httptest.NewRecorder()
	handler.ServeHTTP(sRec, sReq)
	if sRec.Code != http.StatusOK {
		t.Fatalf("snapshot status = %d", sRec.Code)
	}
	var snap balancer.Snapshot
	if err := json.Unmarshal(sRec.Body.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal snapshot: %v", err)
	}
	if snap.Stats.TotalProxies != 1 {
		t.Fatalf("total proxies = %d, want 1", snap.Stats.TotalProxies)
	}

	// 4. Update routing config with speed target & country filter.
	cfgBody := `{"strategy":"top-n-weighted","top_n":4,"target_speed_mbps":2.5,"preferred_countries":["DE","NL"]}`
	cReq := httptest.NewRequest(http.MethodPut, "/api/config", bytes.NewBufferString(cfgBody))
	cRec := httptest.NewRecorder()
	handler.ServeHTTP(cRec, cReq)
	if cRec.Code != http.StatusOK {
		t.Fatalf("update config status = %d, body = %s", cRec.Code, cRec.Body.String())
	}
	gotCfg := bal.Config()
	if gotCfg.Strategy != config.StrategyTopNWeighted || gotCfg.TopN != 4 || gotCfg.TargetSpeedMBps != 2.5 || len(gotCfg.PreferredCountries) != 2 {
		t.Fatalf("config not applied: %+v", gotCfg)
	}

	// 5. Dual auto-classification import: paste HTTP, SOCKS5 & SOCKS4!
	webImp := `{"text":"socks5://198.51.100.10:1080\nsocks4://198.51.100.12:4145\nhttp://198.51.100.11:8080\n"}`
	wReq := httptest.NewRequest(http.MethodPost, "/api/web/proxies/import", bytes.NewBufferString(webImp))
	wRec := httptest.NewRecorder()
	handler.ServeHTTP(wRec, wReq)
	if wRec.Code != http.StatusOK {
		t.Fatalf("web import status = %d, body = %s", wRec.Code, wRec.Body.String())
	}

	wsReq := httptest.NewRequest(http.MethodGet, "/api/web/snapshot", nil)
	wsRec := httptest.NewRecorder()
	handler.ServeHTTP(wsRec, wsReq)
	if wsRec.Code != http.StatusOK {
		t.Fatalf("web snapshot status = %d", wsRec.Code)
	}
	var webSnap webproxy.Snapshot
	if err := json.Unmarshal(wsRec.Body.Bytes(), &webSnap); err != nil {
		t.Fatalf("unmarshal web snapshot: %v", err)
	}
	if webSnap.Stats.TotalProxies != 3 {
		t.Fatalf("web proxies total = %d, want 3", webSnap.Stats.TotalProxies)
	}

	// Test /api/web/proxies/fetch with local mock HTTP list server.
	mockList := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "http://203.0.113.20:8080\nsocks4://203.0.113.21:4145\nsocks5://203.0.113.22:1080\n")
	}))
	defer mockList.Close()
	wfBody := `{"sources":["` + mockList.URL + `"],"fetch_proxy":"","save_channels":true}`
	wfReq := httptest.NewRequest(http.MethodPost, "/api/web/proxies/fetch", bytes.NewBufferString(wfBody))
	wfRec := httptest.NewRecorder()
	handler.ServeHTTP(wfRec, wfReq)
	if wfRec.Code != http.StatusOK {
		t.Fatalf("web fetch status = %d, body = %s", wfRec.Code, wfRec.Body.String())
	}
	if webBal.Snapshot().Stats.TotalProxies != 6 {
		t.Fatalf("after web fetch total = %d, want 6", webBal.Snapshot().Stats.TotalProxies)
	}

	// Update web pool routing config independently of Telegram pool, while syncing auto-fetch interval.
	wcReq := httptest.NewRequest(http.MethodPut, "/api/web/config", bytes.NewBufferString(`{"preferred_countries":["US"],"strict_country_filter":true,"auto_fetch_interval_min":360}`))
	wcRec := httptest.NewRecorder()
	handler.ServeHTTP(wcRec, wcReq)
	if wcRec.Code != http.StatusOK {
		t.Fatalf("web config status = %d, body = %s", wcRec.Code, wcRec.Body.String())
	}
	if !webBal.Config().WebStrictCountryFilter || len(webBal.Config().WebPreferredCountries) != 1 || webBal.Config().WebPreferredCountries[0] != "US" {
		t.Fatalf("web config not applied: %+v", webBal.Config())
	}
	if webBal.Config().AutoFetchIntervalMin != 360 || bal.Config().AutoFetchIntervalMin != 360 {
		t.Fatalf("expected 360 min auto-fetch synced across both pools, got mt=%d web=%d", bal.Config().AutoFetchIntervalMin, webBal.Config().AutoFetchIntervalMin)
	}

	// 6. Static index.html serves cleanly with dual-pool UI elements.
	idxReq := httptest.NewRequest(http.MethodGet, "/", nil)
	idxRec := httptest.NewRecorder()
	handler.ServeHTTP(idxRec, idxReq)
	if idxRec.Code != http.StatusOK || !bytes.Contains(idxRec.Body.Bytes(), []byte("TG-BALANCER")) || !bytes.Contains(idxRec.Body.Bytes(), []byte("webListenAddr")) {
		t.Fatalf("index.html status = %d", idxRec.Code)
	}
}
