package fetcher

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxFetchBodyBytes = 8 * 1024 * 1024 // 8 MiB cap per page/list
)

// NewHTTPClient builds an *http.Client that routes through proxyAddr when set.
// proxyAddr accepts:
//   - "127.0.0.1:10808" (auto-tries HTTP proxy first, or SOCKS5 transparently!)
//   - "http://127.0.0.1:10808"
//   - "socks5://127.0.0.1:10808" or "socks5h://127.0.0.1:10808"
//   - "" (direct connection)
func NewHTTPClient(proxyAddr string, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	p := strings.TrimSpace(proxyAddr)
	if p == "" {
		return &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				DialContext: (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			},
		}
	}

	lower := strings.ToLower(p)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		if u, err := url.Parse(p); err == nil {
			return &http.Client{
				Timeout: timeout,
				Transport: &http.Transport{
					Proxy:       http.ProxyURL(u),
					DialContext: (&net.Dialer{Timeout: 8 * time.Second}).DialContext,
				},
			}
		}
	}

	if strings.HasPrefix(lower, "socks5://") || strings.HasPrefix(lower, "socks5h://") {
		if u, err := url.Parse(p); err == nil {
			user, pass := "", ""
			if u.User != nil {
				user = u.User.Username()
				pass, _ = u.User.Password()
			}
			hostPort := u.Host
			return &http.Client{
				Timeout: timeout,
				Transport: &http.Transport{
					DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
						return dialViaSOCKS5(ctx, hostPort, user, pass, addr)
					},
				},
			}
		}
	}

	// Bare host:port (like "127.0.0.1:10808" — v2rayN/Clash/Xray mixed HTTP+SOCKS5 port!):
	// Try SOCKS5 first (since 10808 is v2rayN's standard SOCKS5/mixed port) and fall back to HTTP CONNECT.
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, err := dialViaSOCKS5(ctx, p, "", "", addr)
				if err == nil {
					return conn, nil
				}
				return dialViaHTTPConnect(ctx, p, addr)
			},
		},
	}
}

// FetchSource fetches text/HTML from a public Telegram channel (@channel, t.me/channel,
// t.me/s/channel) or any raw HTTP/HTTPS proxy subscription URL.
func FetchSource(ctx context.Context, client *http.Client, source string) (string, string, error) {
	targetURL, err := NormalizeSourceURL(source)
	if err != nil {
		return "", "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", targetURL, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/134.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "text/html,text/plain,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9,fa;q=0.8")

	resp, err := client.Do(req)
	if err != nil {
		return "", targetURL, fmt.Errorf("fetch %s: %w", targetURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", targetURL, fmt.Errorf("fetch %s: HTTP %d", targetURL, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBodyBytes))
	if err != nil {
		return "", targetURL, fmt.Errorf("read %s: %w", targetURL, err)
	}
	return string(body), targetURL, nil
}

var (
	channelNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,63}$`)
	beforeHrefRe  = regexp.MustCompile(`(?i)href="(/s/[A-Za-z0-9_]+\?before=\d+)"`)
)

// ChannelTag extracts a short human-readable source tag like "@ProxyDaemi" from a source string.
func ChannelTag(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "@") {
		return s
	}
	if channelNameRe.MatchString(s) && !strings.Contains(s, ".") {
		return "@" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "t.me" || host == "telegram.me" || host == "telegram.dog" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) == 2 && parts[0] == "s" && channelNameRe.MatchString(parts[1]) {
			return "@" + parts[1]
		}
		if len(parts) == 1 && channelNameRe.MatchString(parts[0]) {
			return "@" + parts[0]
		}
	}
	if host == "github.com" || host == "www.github.com" || host == "raw.githubusercontent.com" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
			return parts[0] + "/" + parts[1]
		}
	}
	return host
}

// ExtractBeforeURL inspects Telegram t.me/s/<channel> HTML and returns the next
// older-messages pagination URL (?before=<id>) if present.
func ExtractBeforeURL(htmlBody, currentURL string) string {
	u, err := url.Parse(currentURL)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host != "t.me" && host != "telegram.me" && host != "telegram.dog" {
		return ""
	}
	m := beforeHrefRe.FindStringSubmatch(htmlBody)
	if len(m) < 2 {
		return ""
	}
	return "https://" + host + m[1]
}

// NormalizeSourceURL converts "@ProxyChannel", "ProxyChannel", "t.me/ProxyChannel",
// "https://t.me/s/ProxyChannel", or any HTTP(S) URL into a fetchable URL.
func NormalizeSourceURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("empty source")
	}

	// @channel or bare channel username
	if strings.HasPrefix(s, "@") {
		name := strings.TrimPrefix(s, "@")
		if !channelNameRe.MatchString(name) {
			return "", fmt.Errorf("invalid Telegram channel username %q", raw)
		}
		return "https://t.me/s/" + name, nil
	}
	if channelNameRe.MatchString(s) && !strings.Contains(s, ".") {
		return "https://t.me/s/" + s, nil
	}

	if strings.HasPrefix(strings.ToLower(s), "t.me/") ||
		strings.HasPrefix(strings.ToLower(s), "telegram.me/") {
		s = "https://" + s
	}

	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("unsupported source URL %q", raw)
	}

	host := strings.ToLower(u.Hostname())
	if host == "t.me" || host == "telegram.me" || host == "telegram.dog" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) == 1 && channelNameRe.MatchString(parts[0]) {
			u.Path = "/s/" + parts[0]
		}
	}
	// Convert GitHub UI blob links (github.com/<owner>/<repo>/blob/<ref>/<file>)
	// into direct raw.githubusercontent.com URLs so proxy lists download as plain text.
	if host == "github.com" || host == "www.github.com" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) >= 5 && strings.EqualFold(parts[2], "blob") {
			u.Scheme = "https"
			u.Host = "raw.githubusercontent.com"
			u.Path = "/" + parts[0] + "/" + parts[1] + "/" + strings.Join(parts[3:], "/")
			u.RawQuery = ""
			u.Fragment = ""
		}
	}
	return u.String(), nil
}

// dialViaSOCKS5 implements a minimal RFC 1928 SOCKS5 CONNECT client (domain resolution at proxy).
func dialViaSOCKS5(ctx context.Context, proxyAddr, user, pass, targetAddr string) (net.Conn, error) {
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, err
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		return nil, fmt.Errorf("invalid target port %q", portStr)
	}

	d := &net.Dialer{Timeout: 6 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}

	stopCancel := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	}

	cleanup := func(e error) (net.Conn, error) {
		stopCancel()
		_ = conn.Close()
		return nil, e
	}

	// Greeting
	methods := []byte{0x00}
	if user != "" {
		methods = []byte{0x00, 0x02}
	}
	greet := append([]byte{0x05, byte(len(methods))}, methods...)
	if _, err := conn.Write(greet); err != nil {
		return cleanup(err)
	}
	var mresp [2]byte
	if _, err := io.ReadFull(conn, mresp[:]); err != nil {
		return cleanup(err)
	}
	if mresp[0] != 0x05 {
		return cleanup(fmt.Errorf("not a SOCKS5 proxy (ver 0x%02x)", mresp[0]))
	}
	if mresp[1] == 0x02 {
		if len(user) > 255 || len(pass) > 255 {
			return cleanup(errors.New("SOCKS5 credentials too long"))
		}
		auth := make([]byte, 0, 3+len(user)+len(pass))
		auth = append(auth, 0x01, byte(len(user)))
		auth = append(auth, user...)
		auth = append(auth, byte(len(pass)))
		auth = append(auth, pass...)
		if _, err := conn.Write(auth); err != nil {
			return cleanup(err)
		}
		var aresp [2]byte
		if _, err := io.ReadFull(conn, aresp[:]); err != nil {
			return cleanup(err)
		}
		if aresp[1] != 0x00 {
			return cleanup(errors.New("SOCKS5 authentication failed"))
		}
	} else if mresp[1] != 0x00 {
		return cleanup(fmt.Errorf("SOCKS5 unsupported auth method 0x%02x", mresp[1]))
	}

	// CONNECT request
	req := []byte{0x05, 0x01, 0x00}
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return cleanup(errors.New("SOCKS5 hostname too long"))
		}
		req = append(req, 0x03, byte(len(host)))
		req = append(req, host...)
	}
	req = binary.BigEndian.AppendUint16(req, uint16(portNum))

	if _, err := conn.Write(req); err != nil {
		return cleanup(err)
	}

	var reply [4]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		return cleanup(err)
	}
	if reply[0] != 0x05 || reply[1] != 0x00 {
		return cleanup(fmt.Errorf("SOCKS5 CONNECT rejected (rep=0x%02x)", reply[1]))
	}

	switch reply[3] {
	case 0x01:
		var skip [6]byte
		if _, err := io.ReadFull(conn, skip[:]); err != nil {
			return cleanup(err)
		}
	case 0x04:
		var skip [18]byte
		if _, err := io.ReadFull(conn, skip[:]); err != nil {
			return cleanup(err)
		}
	case 0x03:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return cleanup(err)
		}
		skip := make([]byte, int(l[0])+2)
		if _, err := io.ReadFull(conn, skip); err != nil {
			return cleanup(err)
		}
	default:
		return cleanup(fmt.Errorf("SOCKS5 invalid reply ATYP 0x%02x", reply[3]))
	}

	stopCancel()
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// dialViaHTTPConnect implements an HTTP CONNECT tunnel fallback for HTTP-only proxies.
func dialViaHTTPConnect(ctx context.Context, proxyAddr, targetAddr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 6 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	}

	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", targetAddr, targetAddr)
	if _, err := io.WriteString(conn, req); err != nil {
		stopCancel()
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		stopCancel()
		_ = conn.Close()
		return nil, err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		stopCancel()
		_ = conn.Close()
		return nil, fmt.Errorf("HTTP CONNECT %s returned %d", proxyAddr, resp.StatusCode)
	}
	stopCancel()
	_ = conn.SetDeadline(time.Time{})
	return &bufferedConn{Conn: conn, r: br}, nil
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) {
	return b.r.Read(p)
}
