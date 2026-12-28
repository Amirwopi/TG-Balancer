//go:build android || linux

package netutil

import (
	"bufio"
	"context"
	"net"
	"os"
	"runtime"
	"strings"
	"time"
)

var defaultFallbackDNS = []string{
	"1.1.1.1:53",
	"8.8.8.8:53",
	"9.9.9.9:53",
}

// InitPlatformDNS configures a reliable pure-Go DNS resolver when running on
// Android (Termux/ADB/Magisk) or minimal Linux environments where /etc/resolv.conf
// does not exist (otherwise CGO_ENABLED=0 binaries fail DNS against 127.0.0.1:53).
func InitPlatformDNS() []string {
	servers := collectDNSServers()
	if len(servers) == 0 {
		return nil
	}

	net.DefaultResolver = &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := &net.Dialer{Timeout: 3 * time.Second}
			var lastErr error
			for _, srv := range servers {
				conn, err := d.DialContext(ctx, network, srv)
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}
	return servers
}

func collectDNSServers() []string {
	// 1. Explicit user override via TGBALANCER_DNS="1.1.1.1:53,8.8.8.8:53".
	if env := strings.TrimSpace(os.Getenv("TGBALANCER_DNS")); env != "" {
		return parseDNSList(strings.Split(env, ","))
	}

	isAndroid := runtime.GOOS == "android" ||
		os.Getenv("ANDROID_ROOT") != "" ||
		os.Getenv("TERMUX_VERSION") != ""

	resolvOK := false
	if st, err := os.Stat("/etc/resolv.conf"); err == nil && st.Size() > 0 {
		resolvOK = true
	}

	// Standard Linux with a working /etc/resolv.conf needs no override.
	if !isAndroid && resolvOK {
		return nil
	}

	var servers []string
	// Try Termux resolv.conf first if available.
	for _, path := range []string{
		"/data/data/com.termux/files/usr/etc/resolv.conf",
		"/etc/resolv.conf",
	} {
		servers = append(servers, parseResolvConf(path)...)
	}
	servers = append(servers, defaultFallbackDNS...)
	return dedupeStrings(servers)
}

func parseResolvConf(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && strings.EqualFold(fields[0], "nameserver") {
			if addr := normalizeDNSAddr(fields[1]); addr != "" {
				out = append(out, addr)
			}
		}
	}
	return out
}

func parseDNSList(items []string) []string {
	var out []string
	for _, it := range items {
		if addr := normalizeDNSAddr(it); addr != "" {
			out = append(out, addr)
		}
	}
	return dedupeStrings(out)
}

func normalizeDNSAddr(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(s); err == nil {
		return s
	}
	if ip := net.ParseIP(strings.Trim(s, "[]")); ip != nil {
		return net.JoinHostPort(ip.String(), "53")
	}
	return ""
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
