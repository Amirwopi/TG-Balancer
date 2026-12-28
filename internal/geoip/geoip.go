package geoip

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tgbalancer/internal/fetcher"
)

// Info stores GeoIP country metadata for an IP address.
type Info struct {
	IP          string `json:"ip"`
	CountryCode string `json:"country_code"`
	CountryName string `json:"country_name"`
}

// Resolver resolves proxy hostnames/IPs to ISO-2 country codes using a
// persistent JSON disk cache and batch ip-api.com lookups (optionally via fetchProxy).
type Resolver struct {
	mu         sync.RWMutex
	cache      map[string]Info // keyed by IP string
	hostIP     map[string]string
	cachePath  string
	fetchProxy string
	dirty      bool
}

// New creates a GeoIP Resolver and loads any existing disk cache from cachePath.
func New(cachePath, fetchProxy string) *Resolver {
	r := &Resolver{
		cache:      make(map[string]Info),
		hostIP:     make(map[string]string),
		cachePath:  strings.TrimSpace(cachePath),
		fetchProxy: strings.TrimSpace(fetchProxy),
	}
	r.loadCache()
	return r
}

// SetFetchProxy updates the optional proxy used for GeoIP HTTP batch requests.
func (r *Resolver) SetFetchProxy(proxyAddr string) {
	r.mu.Lock()
	r.fetchProxy = strings.TrimSpace(proxyAddr)
	r.mu.Unlock()
}

// LookupCached returns cached GeoIP info for host if already known.
func (r *Resolver) LookupCached(host string) (Info, bool) {
	h := strings.TrimSpace(strings.Trim(host, "[]"))
	r.mu.RLock()
	defer r.mu.RUnlock()

	if ip, ok := r.hostIP[h]; ok {
		if info, found := r.cache[ip]; found {
			return info, true
		}
	}
	if info, found := r.cache[h]; found {
		return info, true
	}
	return Info{}, false
}

// ResolveBatch resolves a batch of proxy hosts (IPs or domains) to country info.
// Already-cached hosts are returned immediately without network I/O.
func (r *Resolver) ResolveBatch(ctx context.Context, hosts []string) map[string]Info {
	result := make(map[string]Info, len(hosts))
	missingIPs := make([]string, 0)
	ipToHosts := make(map[string][]string)

	for _, rawHost := range hosts {
		h := strings.TrimSpace(strings.Trim(rawHost, "[]"))
		if h == "" {
			continue
		}
		if info, ok := r.LookupCached(h); ok {
			result[rawHost] = info
			continue
		}

		ipStr := h
		if parsed := net.ParseIP(h); parsed != nil {
			ipStr = parsed.String()
		} else {
			dnsCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			ips, err := net.DefaultResolver.LookupIPAddr(dnsCtx, h)
			cancel()
			if err != nil || len(ips) == 0 {
				continue
			}
			ipStr = ips[0].IP.String()
			for _, candidate := range ips {
				if v4 := candidate.IP.To4(); v4 != nil {
					ipStr = v4.String()
					break
				}
			}
		}

		r.mu.Lock()
		r.hostIP[h] = ipStr
		cached, exists := r.cache[ipStr]
		r.mu.Unlock()

		if exists {
			result[rawHost] = cached
			continue
		}
		if _, queued := ipToHosts[ipStr]; !queued {
			missingIPs = append(missingIPs, ipStr)
		}
		ipToHosts[ipStr] = append(ipToHosts[ipStr], rawHost)
	}

	if len(missingIPs) == 0 {
		return result
	}

	// Query ip-api.com batch endpoint in chunks of 90 (limit is 100/request).
	r.mu.RLock()
	proxyAddr := r.fetchProxy
	r.mu.RUnlock()

	for start := 0; start < len(missingIPs); start += 90 {
		if ctx.Err() != nil {
			break
		}
		end := min(start+90, len(missingIPs))
		chunk := missingIPs[start:end]

		fetched, err := queryIPAPIBatch(ctx, chunk, proxyAddr)
		if err != nil && proxyAddr != "" {
			// Fall back to direct if configured fetch proxy isn't running.
			fetched, err = queryIPAPIBatch(ctx, chunk, "")
		}
		if err != nil {
			continue
		}

		r.mu.Lock()
		for _, info := range fetched {
			r.cache[info.IP] = info
			r.dirty = true
			for _, rawHost := range ipToHosts[info.IP] {
				result[rawHost] = info
			}
		}
		r.mu.Unlock()
	}

	_ = r.SaveCache()
	return result
}

type ipAPIBatchItem struct {
	Query       string `json:"query"`
	Status      string `json:"status"`
	Country     string `json:"country"`
	CountryCode string `json:"countryCode"`
}

func queryIPAPIBatch(ctx context.Context, ips []string, proxyAddr string) ([]Info, error) {
	bodyBytes, err := json.Marshal(ips)
	if err != nil {
		return nil, err
	}

	cli := fetcher.NewHTTPClient(proxyAddr, 10*time.Second)
	defer cli.CloseIdleConnections()
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		"http://ip-api.com/batch?fields=query,status,country,countryCode",
		bytes.NewReader(bodyBytes),
	)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ip-api batch status %d", resp.StatusCode)
	}

	var items []ipAPIBatchItem
	if err := json.NewDecoder(resp.Body).Decode(&items); err != nil {
		return nil, err
	}

	out := make([]Info, 0, len(items))
	for _, it := range items {
		if it.Status != "success" || it.CountryCode == "" {
			continue
		}
		out = append(out, Info{
			IP:          it.Query,
			CountryCode: strings.ToUpper(it.CountryCode),
			CountryName: it.Country,
		})
	}
	return out, nil
}

func (r *Resolver) loadCache() {
	if r.cachePath == "" {
		return
	}
	raw, err := os.ReadFile(r.cachePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		return
	}
	var saved map[string]Info
	if err := json.Unmarshal(raw, &saved); err != nil {
		return
	}
	r.mu.Lock()
	for k, v := range saved {
		r.cache[k] = v
	}
	r.mu.Unlock()
}

// SaveCache writes the GeoIP lookup cache atomically to disk if modified.
func (r *Resolver) SaveCache() error {
	r.mu.Lock()
	if !r.dirty || r.cachePath == "" {
		r.mu.Unlock()
		return nil
	}
	snapshot := make(map[string]Info, len(r.cache))
	for k, v := range r.cache {
		snapshot[k] = v
	}
	path := r.cachePath
	r.dirty = false
	r.mu.Unlock()

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// CountryFlag converts an ISO-2 code like "DE" into its regional-indicator flag emoji "🇩🇪".
func CountryFlag(code string) string {
	c := strings.ToUpper(strings.TrimSpace(code))
	if len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
		return "🌐"
	}
	r1 := rune(0x1F1E6 + int(c[0]-'A'))
	r2 := rune(0x1F1E6 + int(c[1]-'A'))
	return string([]rune{r1, r2})
}
