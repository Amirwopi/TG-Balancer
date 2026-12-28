package webproxy

import (
	"errors"
	"fmt"
	"html"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Scheme identifies the upstream web proxy protocol.
type Scheme string

const (
	SchemeSOCKS5 Scheme = "socks5"
	SchemeSOCKS4 Scheme = "socks4"
	SchemeHTTP   Scheme = "http"
)

// Spec defines an upstream SOCKS5, SOCKS4/4a, or HTTP/HTTPS proxy server for general web traffic.
type Spec struct {
	Scheme   Scheme
	Host     string
	Port     uint16
	Username string
	Password string
	Label    string
}

// Address returns host:port formatted safely for IPv4, IPv6, and domains.
func (s Spec) Address() string {
	return net.JoinHostPort(s.Host, strconv.Itoa(int(s.Port)))
}

// CanonicalKey returns a deterministic deduplication key.
func (s Spec) CanonicalKey() string {
	return fmt.Sprintf("%s://%s:%s@%s:%d", s.Scheme, s.Username, s.Password, strings.ToLower(s.Host), s.Port)
}

// URI returns the canonical proxy URI (socks5://... or http://...).
func (s Spec) URI() string {
	u := &url.URL{
		Scheme: string(s.Scheme),
		Host:   s.Address(),
	}
	if s.Username != "" || s.Password != "" {
		u.User = url.UserPassword(s.Username, s.Password)
	}
	return u.String()
}

// MaskedAuth returns a display-safe credential indicator without leaking passwords.
func (s Spec) MaskedAuth() string {
	if s.Username == "" && s.Password == "" {
		return "no-auth"
	}
	if s.Username != "" {
		return s.Username + ":****"
	}
	return "auth"
}

// ParseResult reports extraction counts for SOCKS5/HTTP proxies.
type ParseResult struct {
	Proxies    []Spec
	Duplicates int
	Invalid    int
}

var (
	socksTelegramRe = regexp.MustCompile(`(?i)(?:tg://socks\?[^\s"'<>()]+|(?:https?://)?(?:t\.me|telegram\.me|telegram\.dog)/socks\?[^\s"'<>()]+)`)
	socksSchemeRe   = regexp.MustCompile(`(?i)socks(?:5h?|4a?)?://[^\s"'<>()]+`)
	// Match explicit http(s)://[user:pass@]host:port proxies (must have an explicit port and no non-root path).
	httpProxyRe = regexp.MustCompile(`(?i)https?://(?:[^/\s"'<>()@]+@)?(?:\[[0-9a-f:]+\]|[a-z0-9._-]+):\d{1,5}(?:/?(?:[\s"'<>(),]|$))`)
	htmlTagRe   = regexp.MustCompile(`<[^>]+>`)
	// Matches text blocks explicitly tagged as SOCKS5, SOCKS4, or HTTP proxy in EN/FA posts.
	kvWebBlockRe = regexp.MustCompile(`(?is)(socks5?|socks4a?|http)\b[^:\n]{0,30}(?:server|host|ip|address|سرور|آدرس)\s*[:=]\s*([a-z0-9.\-:\[\]_]+)\s*(?:[,|\s]|<[^>]+>){1,20}(?:port|پورت)\s*[:=]\s*(\d{1,5})(?:\s*(?:[,|\s]|<[^>]+>){1,20}(?:user|username|نام\s*کاربری)\s*[:=]\s*([^\s,<]+)\s*(?:[,|\s]|<[^>]+>){1,20}(?:pass|password|رمز)\s*[:=]\s*([^\s,<]+))?`)
)

// ExtractProxies extracts and deduplicates SOCKS5 and HTTP proxies from text,
// Telegram channel HTML, or raw proxy lists.
// When allowBareHostPort is true, bare lines like "1.2.3.4:1080" or "1.2.3.4:1080:user:pass"
// are also accepted (defaulting to SOCKS5).
func ExtractProxies(text, defaultLabel string, allowBareHostPort bool) ParseResult {
	text = stripInvisible(unescapeHTMLDeep(text))
	seen := make(map[string]struct{})
	var res ParseResult

	addSpec := func(spec Spec) {
		if spec.Label == "" && defaultLabel != "" {
			spec.Label = defaultLabel
		}
		key := spec.CanonicalKey()
		if _, dup := seen[key]; dup {
			res.Duplicates++
			return
		}
		seen[key] = struct{}{}
		res.Proxies = append(res.Proxies, spec)
	}

	// 1. Scan key-value text blocks explicitly mentioning SOCKS5 / SOCKS4 / HTTP.
	plainText := htmlTagRe.ReplaceAllString(text, " ")
	for _, m := range kvWebBlockRe.FindAllStringSubmatch(plainText, -1) {
		if len(m) >= 4 {
			scheme := SchemeSOCKS5
			tag := strings.ToLower(m[1])
			switch {
			case tag == "http":
				scheme = SchemeHTTP
			case strings.HasPrefix(tag, "socks4"):
				scheme = SchemeSOCKS4
			}
			user, pass := "", ""
			if len(m) >= 6 {
				user = strings.TrimSpace(m[4])
				pass = strings.TrimSpace(m[5])
			}
			if spec, err := buildSpec(scheme, m[2], m[3], user, pass, defaultLabel); err == nil {
				addSpec(spec)
			}
		}
	}

	// 2. Scan line-by-line for Telegram tg://socks, socks5://, explicit http://host:port, and bare lists.
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}

		matchedAny := false

		for _, m := range socksTelegramRe.FindAllString(line, -1) {
			matchedAny = true
			if spec, err := ParseProxyLine(m, false); err == nil {
				addSpec(spec)
			} else {
				res.Invalid++
			}
		}

		for _, m := range socksSchemeRe.FindAllString(line, -1) {
			matchedAny = true
			if spec, err := ParseProxyLine(m, false); err == nil {
				addSpec(spec)
			} else {
				res.Invalid++
			}
		}

		for _, m := range httpProxyRe.FindAllString(line, -1) {
			trimmed := strings.TrimRight(strings.TrimSpace(m), ".,;)>\"'/")
			if isIgnoredWebHost(trimmed) {
				continue
			}
			matchedAny = true
			if spec, err := ParseProxyLine(trimmed, false); err == nil {
				addSpec(spec)
			}
		}

		if matchedAny {
			continue
		}

		if allowBareHostPort && !(strings.Contains(line, "<") && strings.Contains(line, ">")) {
			// Skip MTProto lines cleanly when user pastes mixed MTProto + Web lists.
			low := strings.ToLower(line)
			if strings.Contains(low, "tg://proxy?") || strings.Contains(low, "t.me/proxy?") ||
				strings.Contains(low, "mtproto://") || strings.Contains(low, "webproxy?") {
				continue
			}
			if spec, err := ParseProxyLine(line, true); err == nil {
				addSpec(spec)
			} else if strings.Contains(line, ":") {
				res.Invalid++
			}
		}
	}

	return res
}

// ParseProxyLine parses a single SOCKS5 or HTTP proxy entry.
func ParseProxyLine(line string, allowBareHostPort bool) (Spec, error) {
	s := strings.TrimSpace(stripInvisible(unescapeHTMLDeep(line)))
	if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "//") {
		return Spec{}, errors.New("empty or comment")
	}

	s = strings.TrimRight(s, ".,;)>\"'")
	if !strings.HasPrefix(s, "[") {
		s = strings.TrimLeft(s, "<(\"'")
	}

	// Support inline label comment: socks5://1.2.3.4:1080 # US-Fast
	label := ""
	if idx := strings.Index(s, " #"); idx >= 0 {
		label = strings.TrimSpace(s[idx+2:])
		s = strings.TrimSpace(s[:idx])
	}

	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "tg://socks?"),
		strings.HasPrefix(lower, "https://t.me/socks?"),
		strings.HasPrefix(lower, "http://t.me/socks?"),
		strings.HasPrefix(lower, "https://telegram.me/socks?"),
		strings.HasPrefix(lower, "http://telegram.me/socks?"),
		strings.HasPrefix(lower, "https://telegram.dog/socks?"),
		strings.HasPrefix(lower, "http://telegram.dog/socks?"):
		return parseTelegramSocksURL(s, label)

	case strings.HasPrefix(lower, "t.me/socks?"),
		strings.HasPrefix(lower, "telegram.me/socks?"),
		strings.HasPrefix(lower, "telegram.dog/socks?"):
		return parseTelegramSocksURL("https://"+s, label)

	case strings.HasPrefix(lower, "socks5://"),
		strings.HasPrefix(lower, "socks5h://"),
		strings.HasPrefix(lower, "socks://"):
		return parseStandardProxyURL(SchemeSOCKS5, s, label)

	case strings.HasPrefix(lower, "socks4://"),
		strings.HasPrefix(lower, "socks4a://"):
		return parseStandardProxyURL(SchemeSOCKS4, s, label)

	case strings.HasPrefix(lower, "http://"),
		strings.HasPrefix(lower, "https://"):
		return parseStandardProxyURL(SchemeHTTP, s, label)
	}

	if !allowBareHostPort {
		return Spec{}, errors.New("unrecognized web proxy format")
	}

	return parseBareProxy(s, label)
}

func parseTelegramSocksURL(raw, label string) (Spec, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Spec{}, fmt.Errorf("parse telegram socks URL: %w", err)
	}
	q := u.Query()
	host := queryGetFold(q, "server")
	if host == "" {
		host = queryGetFold(q, "host")
	}
	port := queryGetFold(q, "port")
	user := queryGetFold(q, "user")
	if user == "" {
		user = queryGetFold(q, "username")
	}
	pass := queryGetFold(q, "pass")
	if pass == "" {
		pass = queryGetFold(q, "password")
	}
	if label == "" {
		label = strings.TrimSpace(u.Fragment)
	}
	return buildSpec(SchemeSOCKS5, host, port, user, pass, label)
}

func parseStandardProxyURL(scheme Scheme, raw, label string) (Spec, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Spec{}, fmt.Errorf("parse proxy URL: %w", err)
	}
	// Reject regular web page URLs that have paths (e.g. https://t.me/channel).
	if p := strings.Trim(u.Path, "/"); p != "" {
		return Spec{}, fmt.Errorf("URL path %q is not a proxy endpoint", u.Path)
	}
	if u.Port() == "" {
		return Spec{}, errors.New("missing proxy port")
	}
	user, pass := "", ""
	if u.User != nil {
		user = u.User.Username()
		pass, _ = u.User.Password()
	}
	if label == "" {
		label = strings.TrimSpace(u.Fragment)
	}
	return buildSpec(scheme, u.Hostname(), u.Port(), user, pass, label)
}

func parseBareProxy(s, label string) (Spec, error) {
	scheme := SchemeSOCKS5
	lower := strings.ToLower(s)
	switch {
	case strings.HasPrefix(lower, "http:"):
		scheme = SchemeHTTP
		s = strings.TrimPrefix(s[5:], "//")
	case strings.HasPrefix(lower, "socks5:"):
		scheme = SchemeSOCKS5
		s = strings.TrimPrefix(s[7:], "//")
	case strings.HasPrefix(lower, "socks4a:"):
		scheme = SchemeSOCKS4
		s = strings.TrimPrefix(s[8:], "//")
	case strings.HasPrefix(lower, "socks4:"):
		scheme = SchemeSOCKS4
		s = strings.TrimPrefix(s[7:], "//")
	case strings.HasPrefix(lower, "socks:"):
		scheme = SchemeSOCKS5
		s = strings.TrimPrefix(s[6:], "//")
	}

	// Support user:pass@host:port
	user, pass := "", ""
	if at := strings.LastIndex(s, "@"); at > 0 {
		creds := s[:at]
		s = s[at+1:]
		if cp := strings.SplitN(creds, ":", 2); len(cp) == 2 {
			user, pass = cp[0], cp[1]
		} else {
			user = creds
		}
	}

	// Bracketed IPv6 [::1]:1080 or [::1]:1080:user:pass
	if strings.HasPrefix(s, "[") {
		if end := strings.Index(s, "]"); end > 1 && end+2 <= len(s) && s[end+1] == ':' {
			host := s[1:end]
			rest := strings.Split(s[end+2:], ":")
			if len(rest) == 1 {
				return buildSpec(scheme, host, rest[0], user, pass, label)
			}
			if len(rest) == 3 {
				return buildSpec(scheme, host, rest[0], rest[1], rest[2], label)
			}
		}
	}

	parts := strings.Split(s, ":")
	switch len(parts) {
	case 2:
		return buildSpec(scheme, parts[0], parts[1], user, pass, label)
	case 4:
		// Guard against MTProto host:port:secret (3 parts won't hit case 4).
		return buildSpec(scheme, parts[0], parts[1], parts[2], parts[3], label)
	}
	return Spec{}, errors.New("unrecognized bare proxy format")
}

func buildSpec(scheme Scheme, host, portStr, user, pass, label string) (Spec, error) {
	host = strings.TrimSuffix(strings.Trim(strings.TrimSpace(stripInvisible(host)), "[]"), ".")
	if host == "" || strings.ContainsAny(host, " \t\r\n/\\") {
		return Spec{}, fmt.Errorf("invalid proxy host %q", host)
	}
	// Reject loopback targets to prevent self-routing loops when scraping pages.
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return Spec{}, fmt.Errorf("loopback proxy %q ignored", host)
	}
	if strings.EqualFold(host, "localhost") {
		return Spec{}, errors.New("localhost proxy ignored")
	}

	portNum, err := strconv.Atoi(strings.TrimSpace(stripInvisible(portStr)))
	if err != nil || portNum < 1 || portNum > 65535 {
		return Spec{}, fmt.Errorf("invalid port %q", portStr)
	}

	if scheme != SchemeSOCKS5 && scheme != SchemeSOCKS4 && scheme != SchemeHTTP {
		return Spec{}, fmt.Errorf("unsupported scheme %q", scheme)
	}
	return Spec{
		Scheme:   scheme,
		Host:     host,
		Port:     uint16(portNum),
		Username: strings.TrimSpace(user),
		Password: strings.TrimSpace(pass),
		Label:    strings.TrimSpace(label),
	}, nil
}

func isIgnoredWebHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return true
	}
	h := strings.ToLower(u.Hostname())
	return h == "" || h == "localhost" || h == "127.0.0.1" || h == "::1" ||
		h == "t.me" || h == "telegram.me" || h == "telegram.org" || strings.HasSuffix(h, ".telegram.org") ||
		h == "www.w3.org" || h == "schema.org"
}

func queryGetFold(q url.Values, key string) string {
	if v := q.Get(key); v != "" {
		return strings.TrimSpace(v)
	}
	for k, vals := range q {
		if strings.EqualFold(k, key) && len(vals) > 0 {
			return strings.TrimSpace(vals[0])
		}
	}
	return ""
}

func stripInvisible(s string) string {
	return strings.NewReplacer(
		"\u200b", "",
		"\u200c", "",
		"\u200d", "",
		"\u200e", "",
		"\u200f", "",
		"\ufeff", "",
	).Replace(s)
}

func unescapeHTMLDeep(s string) string {
	for i := 0; i < 3; i++ {
		next := html.UnescapeString(s)
		if next == s {
			return next
		}
		s = next
	}
	return s
}
