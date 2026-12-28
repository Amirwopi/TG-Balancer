package webproxy

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"tgbalancer/internal/config"
)

func TestExtractWebProxiesMixedChannelFormats(t *testing.T) {
	input := `
<a href="https://t.me/proxy?server=1.2.3.4&amp;port=443&amp;secret=dd0123456789abcdeffedcba9876543210">MTProto ignored</a>
<a href="https://t.me/ProxyMTProto">Channel ignored</a>
<a href="https://t.me/socks?server=198.51.100.10&amp;port=1080&amp;user=alice&amp;pass=s3cr3t">TG Socks</a>
<a href="tg://socks?server=198.51.100.11&port=1080">TG Socks NoAuth</a>
socks5://bob:pw@203.0.113.5:10808
socks4://203.0.113.7:4145
http://203.0.113.6:8080
SOCKS5 سرور: 198.51.100.20 پورت: 9050
`
	res := ExtractProxies(input, "@TestChan", false)
	if len(res.Proxies) != 6 {
		t.Fatalf("extracted %d web proxies, want 6: %+v", len(res.Proxies), res.Proxies)
	}
	if res.Invalid != 0 {
		t.Fatalf("invalid = %d, want 0", res.Invalid)
	}
	foundS4 := false
	for _, p := range res.Proxies {
		if p.Scheme == SchemeSOCKS4 && p.Host == "203.0.113.7" && p.Port == 4145 {
			foundS4 = true
		}
	}
	if !foundS4 {
		t.Fatalf("expected socks4 proxy 203.0.113.7:4145 in %+v", res.Proxies)
	}

	// Bare host:port list mode (web_proxies.txt)
	bare := ExtractProxies("198.51.100.30:1080\nhttp:198.51.100.31:3128\n198.51.100.32:1080:u:p\n", "", true)
	if len(bare.Proxies) != 3 {
		t.Fatalf("bare extracted %d, want 3: %+v", len(bare.Proxies), bare.Proxies)
	}
}

// startMockHTTPConnectProxy launches a real local HTTP CONNECT upstream proxy for integration tests.
func startMockHTTPConnectProxy(t *testing.T) (string, uint16) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				req, err := http.ReadRequest(br)
				if err != nil || req.Method != http.MethodConnect {
					return
				}
				target, err := net.DialTimeout("tcp", req.Host, 3*time.Second)
				if err != nil {
					_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer target.Close()
				_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
				go func() {
					_, _ = io.Copy(target, br)
					_ = target.Close()
				}()
				_, _ = io.Copy(conn, target)
			}(c)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	ta := ln.Addr().(*net.TCPAddr)
	return ta.IP.String(), uint16(ta.Port)
}

func TestMixedPort1081HTTPAndSOCKS5EndToEnd(t *testing.T) {
	// 1. Target web server simulating a destination website.
	targetSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("HELLO_THROUGH_1081"))
	}))
	defer targetSite.Close()

	// 2. Mock upstream HTTP CONNECT proxy.
	upHost, upPort := startMockHTTPConnectProxy(t)

	cfg := config.Default()
	cfg.GeoIPCacheFile = ""
	bal := New(cfg, nil)
	bal.geo = nil
	// Inject directly (bypassing loopback guard in parser for localhost unit test).
	spec := Spec{Scheme: SchemeHTTP, Host: upHost, Port: upPort}
	id := entryID(spec)
	bal.entries[id] = &Entry{ID: id, Spec: spec, Enabled: true}
	bal.order = append(bal.order, id)
	bal.probeFn = func(ctx context.Context, s Spec) (ProbeResult, error) {
		return ProbeResult{RTT: 25 * time.Millisecond, TCPDuration: 5 * time.Millisecond, StatusCode: 204}, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bal.CheckAll(ctx)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(ln.Addr().String(), "", "", bal, slog.New(slog.NewTextHandler(io.Discard, nil)))
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx, ln) }()

	// A. Test via HTTP Proxy client on port 1081!
	proxyURL, _ := url.Parse("http://" + ln.Addr().String())
	httpCli := &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)},
	}
	resp, err := httpCli.Get(targetSite.URL)
	if err != nil {
		t.Fatalf("HTTP proxy GET failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "HELLO_THROUGH_1081" {
		t.Fatalf("HTTP proxy body = %q", string(body))
	}

	// B. Test via SOCKS5 client on the SAME port 1081!
	u, _ := url.Parse(targetSite.URL)
	socksRes, err := DialThroughProxy(ctx, Spec{
		Scheme: SchemeSOCKS5,
		Host:   "127.0.0.1",
		Port:   uint16(ln.Addr().(*net.TCPAddr).Port),
	}, u.Host)
	if err != nil {
		t.Fatalf("SOCKS5 dial on 1081 failed: %v", err)
	}
	_, _ = io.WriteString(socksRes.Conn, fmt.Sprintf("GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", u.Host))
	rawResp, _ := io.ReadAll(socksRes.Conn)
	_ = socksRes.Conn.Close()
	if !strings.Contains(string(rawResp), "HELLO_THROUGH_1081") {
		t.Fatalf("SOCKS5 response unexpected: %q", string(rawResp))
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("server shutdown error: %v", err)
	}
}

// startMockSOCKS4Proxy runs a minimal local SOCKS4/SOCKS4a upstream proxy for unit testing.
func startMockSOCKS4Proxy(t *testing.T) (string, uint16) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				br := bufio.NewReader(conn)
				var hdr [8]byte
				if _, err := io.ReadFull(br, hdr[:]); err != nil || hdr[0] != 0x04 || hdr[1] != 0x01 {
					return
				}
				port := int(hdr[2])<<8 | int(hdr[3])
				// Read NUL-terminated userid
				if _, err := br.ReadBytes(0x00); err != nil {
					return
				}
				var host string
				if hdr[4] == 0 && hdr[5] == 0 && hdr[6] == 0 && hdr[7] != 0 {
					// SOCKS4a domain
					domBytes, err := br.ReadBytes(0x00)
					if err != nil {
						return
					}
					host = strings.TrimSuffix(string(domBytes), "\x00")
				} else {
					host = net.IPv4(hdr[4], hdr[5], hdr[6], hdr[7]).String()
				}
				target, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", host, port), 3*time.Second)
				if err != nil {
					_, _ = conn.Write([]byte{0x00, 0x5B, 0, 0, 0, 0, 0, 0})
					return
				}
				defer target.Close()
				_, _ = conn.Write([]byte{0x00, 0x5A, 0, 0, 0, 0, 0, 0})
				go func() {
					_, _ = io.Copy(target, br)
					_ = target.Close()
				}()
				_, _ = io.Copy(conn, target)
			}(c)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	ta := ln.Addr().(*net.TCPAddr)
	return ta.IP.String(), uint16(ta.Port)
}

func TestSOCKS4UpstreamEndToEnd(t *testing.T) {
	targetSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("HELLO_THROUGH_SOCKS4"))
	}))
	defer targetSite.Close()

	s4Host, s4Port := startMockSOCKS4Proxy(t)
	u, _ := url.Parse(targetSite.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res, err := DialThroughProxy(ctx, Spec{Scheme: SchemeSOCKS4, Host: s4Host, Port: s4Port}, u.Host)
	if err != nil {
		t.Fatalf("DialThroughProxy(socks4) failed: %v", err)
	}
	defer res.Conn.Close()

	_, _ = io.WriteString(res.Conn, fmt.Sprintf("GET / HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", u.Host))
	raw, _ := io.ReadAll(res.Conn)
	if !strings.Contains(string(raw), "HELLO_THROUGH_SOCKS4") {
		t.Fatalf("unexpected SOCKS4 response: %q", string(raw))
	}
}
