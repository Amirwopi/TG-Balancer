package mtproto

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// SecretType distinguishes the three MTProto proxy secret modes.
type SecretType string

const (
	SecretTypeSimple  SecretType = "plain"   // 16-byte raw secret
	SecretTypeSecured SecretType = "dd"      // 0xdd + 16-byte secret (random padding)
	SecretTypeTLS     SecretType = "faketls" // 0xee + 16-byte secret + cloak domain
)

// Secret represents a parsed and validated MTProto proxy secret.
type Secret struct {
	Type      SecretType
	Key       [16]byte
	CloakHost string
	Raw       []byte // Canonical binary secret (16 bytes for plain, 17 for dd, 17+len(host) for ee)
}

// Hex returns the canonical lowercase hexadecimal representation of the secret.
func (s Secret) Hex() string {
	return hex.EncodeToString(s.Raw)
}

// Masked returns a safe display representation that never leaks the full secret key.
func (s Secret) Masked() string {
	h := s.Hex()
	if len(h) <= 10 {
		return "****"
	}
	return h[:6] + "..." + h[len(h)-4:]
}

// RequiresPaddedIntermediate reports whether the upstream MTProto proxy requires
// the 0xdddddddd Padded Intermediate transport framing.
func (s Secret) RequiresPaddedIntermediate() bool {
	return s.Type == SecretTypeSecured || s.Type == SecretTypeTLS
}

// ParseSecret decodes a Telegram MTProto secret from hex, base64, or base64url,
// including zero-padded 31/32-byte secrets distributed by some Telegram channels.
func ParseSecret(input string) (Secret, error) {
	s := strings.TrimSpace(stripInvisible(input))
	if s == "" {
		return Secret{}, errors.New("empty secret")
	}
	if unesc, err := url.QueryUnescape(s); err == nil && unesc != "" {
		s = strings.TrimSpace(unesc)
	}

	raw, err := decodeSecretBytes(s)
	if err != nil {
		return Secret{}, err
	}
	return parseSecretBytes(raw)
}

func decodeSecretBytes(s string) ([]byte, error) {
	// 1. Try hex first when every character is a valid hex digit and length is even.
	if len(s)%2 == 0 && isHexString(s) {
		if b, err := hex.DecodeString(s); err == nil {
			if _, perr := parseSecretBytes(b); perr == nil {
				return b, nil
			}
		}
	}

	// 2. Try base64 / base64url variants (Telegram channels frequently distribute
	// ee, dd, and plain secrets in base64 or base64url, sometimes with trailing zero padding).
	candidates := []func(string) ([]byte, error){
		base64.RawURLEncoding.DecodeString,
		base64.URLEncoding.DecodeString,
		base64.RawStdEncoding.DecodeString,
		base64.StdEncoding.DecodeString,
	}
	trimmed := strings.TrimRight(s, "=")
	for _, fn := range candidates {
		for _, cand := range []string{s, trimmed} {
			if b, err := fn(cand); err == nil {
				if _, perr := parseSecretBytes(b); perr == nil {
					return b, nil
				}
			}
		}
	}

	return nil, fmt.Errorf("invalid MTProto secret format (length %d)", len(s))
}

func parseSecretBytes(raw []byte) (Secret, error) {
	// Handle trailing NULL-byte padding used by some MTProxy link generators
	// (e.g. 31/32-byte base64 secrets whose bytes [16:] are all 0x00).
	raw = trimZeroPaddedSecret(raw)

	switch {
	case len(raw) == 16:
		var out Secret
		out.Type = SecretTypeSimple
		copy(out.Key[:], raw)
		out.Raw = append([]byte(nil), raw...)
		return out, nil

	case len(raw) == 17 && raw[0] == 0xdd:
		var out Secret
		out.Type = SecretTypeSecured
		copy(out.Key[:], raw[1:17])
		out.Raw = append([]byte(nil), raw...)
		return out, nil

	case len(raw) >= 18 && raw[0] == 0xee:
		host := strings.TrimSpace(strings.TrimRight(string(raw[17:]), "\x00."))
		if !isValidCloakHost(host) {
			return Secret{}, fmt.Errorf("invalid Fake-TLS cloak domain %q", host)
		}
		var out Secret
		out.Type = SecretTypeTLS
		copy(out.Key[:], raw[1:17])
		out.CloakHost = host
		out.Raw = append([]byte(nil), raw[:17]...)
		out.Raw = append(out.Raw, []byte(host)...)
		return out, nil

	default:
		return Secret{}, fmt.Errorf("unsupported secret length %d or prefix", len(raw))
	}
}

func trimZeroPaddedSecret(raw []byte) []byte {
	if len(raw) > 17 && raw[0] == 0xdd && allZero(raw[17:]) {
		return raw[:17]
	}
	if len(raw) > 16 && raw[0] != 0xee && allZero(raw[16:]) {
		return raw[:16]
	}
	return raw
}

func allZero(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return len(b) > 0
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isValidCloakHost(host string) bool {
	if len(host) == 0 || len(host) > 253 {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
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

// ProxySpec is a parsed upstream MTProto proxy definition.
type ProxySpec struct {
	Host   string
	Port   uint16
	Secret Secret
	Label  string
}

// Address returns host:port properly formatted for both IPv4/domain and IPv6.
func (p ProxySpec) Address() string {
	return net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port)))
}

// CanonicalKey returns a deterministic deduplication key.
func (p ProxySpec) CanonicalKey() string {
	return fmt.Sprintf("%s:%d:%s", strings.ToLower(p.Host), p.Port, p.Secret.Hex())
}

// TelegramURL returns a canonical tg://proxy URI.
func (p ProxySpec) TelegramURL() string {
	q := url.Values{}
	q.Set("server", p.Host)
	q.Set("port", strconv.Itoa(int(p.Port)))
	q.Set("secret", p.Secret.Hex())
	return "tg://proxy?" + q.Encode()
}

// ParseProxyLine parses a single MTProto proxy string in any supported format:
//   - tg://proxy?server=...&port=...&secret=...
//   - https://t.me/proxy?server=...&port=...&secret=...
//   - t.me/proxy?server=...&port=...&secret=...
//   - mtproto://secret@host:port
//   - host:port:secret  (also supports [ipv6]:port:secret)
//   - host port secret  (whitespace or comma separated)
func ParseProxyLine(line string) (ProxySpec, error) {
	s := strings.TrimSpace(stripInvisible(unescapeHTMLDeep(line)))
	if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, "//") {
		return ProxySpec{}, errors.New("empty or comment line")
	}

	// Strip common trailing punctuation from pasted chat messages,
	// preserving leading '[' for bracketed IPv6 endpoints like [2001:db8::1]:443:secret.
	s = strings.TrimRight(s, ".,;)>\"'")
	if !strings.HasPrefix(s, "[") {
		s = strings.TrimLeft(s, "<(\"'")
	} else if !strings.Contains(s, "]:") {
		s = strings.Trim(s, "[]")
	}

	lower := strings.ToLower(s)
	switch {
	// Require '?' after /proxy so channel URLs like https://t.me/ProxyMTProto
	// or https://t.me/ProxyDaemi are never misclassified as proxy links.
	case strings.HasPrefix(lower, "tg://proxy?"),
		strings.HasPrefix(lower, "https://t.me/proxy?"),
		strings.HasPrefix(lower, "http://t.me/proxy?"),
		strings.HasPrefix(lower, "https://telegram.me/proxy?"),
		strings.HasPrefix(lower, "http://telegram.me/proxy?"),
		strings.HasPrefix(lower, "https://telegram.dog/proxy?"),
		strings.HasPrefix(lower, "http://telegram.dog/proxy?"):
		return parseTelegramProxyURL(s)

	case strings.HasPrefix(lower, "t.me/proxy?"),
		strings.HasPrefix(lower, "telegram.me/proxy?"),
		strings.HasPrefix(lower, "telegram.dog/proxy?"):
		return parseTelegramProxyURL("https://" + s)

	case strings.HasPrefix(lower, "mtproto://"), strings.HasPrefix(lower, "mtproxy://"):
		return parseMTProtoScheme(s)
	}

	// Try delimited form: host:port:secret or whitespace/comma separated.
	return parseDelimitedProxy(s)
}

func queryGetFold(q url.Values, key string) string {
	if v := q.Get(key); v != "" {
		return v
	}
	for k, vals := range q {
		if strings.EqualFold(k, key) && len(vals) > 0 {
			return vals[0]
		}
	}
	return ""
}

func parseTelegramProxyURL(raw string) (ProxySpec, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ProxySpec{}, fmt.Errorf("parse proxy URL: %w", err)
	}
	q := u.Query()
	host := strings.TrimSpace(queryGetFold(q, "server"))
	if host == "" {
		host = strings.TrimSpace(queryGetFold(q, "host"))
	}
	portStr := strings.TrimSpace(queryGetFold(q, "port"))
	secretStr := strings.TrimSpace(queryGetFold(q, "secret"))
	label := strings.TrimSpace(u.Fragment)

	return buildProxySpec(host, portStr, secretStr, label)
}

func parseMTProtoScheme(raw string) (ProxySpec, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return ProxySpec{}, fmt.Errorf("parse mtproto URL: %w", err)
	}
	secretStr := ""
	if u.User != nil {
		secretStr = u.User.Username()
	}
	if secretStr == "" {
		secretStr = queryGetFold(u.Query(), "secret")
	}
	return buildProxySpec(u.Hostname(), u.Port(), secretStr, strings.TrimSpace(u.Fragment))
}

func parseDelimitedProxy(s string) (ProxySpec, error) {
	// Support inline comments: host:port:secret # My Label
	label := ""
	if idx := strings.Index(s, " #"); idx >= 0 {
		label = strings.TrimSpace(s[idx+2:])
		s = strings.TrimSpace(s[:idx])
	}

	// Bracketed IPv6: [2001:db8::1]:443:secret
	if strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end > 1 && end+2 < len(s) && s[end+1] == ':' {
			host := s[1:end]
			rest := s[end+2:]
			parts := strings.SplitN(rest, ":", 2)
			if len(parts) == 2 {
				return buildProxySpec(host, parts[0], parts[1], label)
			}
		}
	}

	// Standard host:port:secret
	if parts := strings.Split(s, ":"); len(parts) == 3 {
		return buildProxySpec(parts[0], parts[1], parts[2], label)
	}

	// Comma or whitespace separated: host,port,secret or host port secret
	cleaned := strings.ReplaceAll(s, ",", " ")
	fields := strings.Fields(cleaned)
	if len(fields) >= 3 {
		return buildProxySpec(fields[0], fields[1], fields[2], label)
	}

	return ProxySpec{}, fmt.Errorf("unrecognized proxy format")
}

func buildProxySpec(host, portStr, secretStr, label string) (ProxySpec, error) {
	host = strings.Trim(strings.TrimSpace(stripInvisible(host)), "[]")
	// Normalize trailing DNS root dot (e.g. "upd.road-digger.info.").
	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return ProxySpec{}, errors.New("missing server host")
	}
	if strings.ContainsAny(host, " \t\r\n/\\") {
		return ProxySpec{}, fmt.Errorf("invalid server host %q", host)
	}

	portNum, err := strconv.Atoi(strings.TrimSpace(stripInvisible(portStr)))
	if err != nil || portNum < 1 || portNum > 65535 {
		return ProxySpec{}, fmt.Errorf("invalid port %q", portStr)
	}

	secret, err := ParseSecret(secretStr)
	if err != nil {
		return ProxySpec{}, err
	}

	return ProxySpec{
		Host:   host,
		Port:   uint16(portNum),
		Secret: secret,
		Label:  label,
	}, nil
}

var (
	proxyLinkRe = regexp.MustCompile(`(?i)(?:tg://proxy\?[^\s"'<>()]+|(?:https?://)?(?:t\.me|telegram\.me|telegram\.dog)/proxy\?[^\s"'<>()]+|mtprot[oy]://[^\s"'<>()]+)`)
	webProxyRe  = regexp.MustCompile(`(?i)(?:tg://|(?:https?://)?(?:t\.me|telegram\.me|telegram\.dog)/)webproxy\?[^\s"'<>()]+`)
	htmlTagRe   = regexp.MustCompile(`<[^>]+>`)
	// Matches text blocks like:
	//   "Server: online.prxtg.top Port: 443 Secret: eeb0e34b..."
	//   "سرور: 1.2.3.4 \n پورت: 443 \n سکرت: dd..."
	kvBlockRe = regexp.MustCompile(`(?is)(?:server|host|ip|address|سرور|آدرس)\s*[:=]\s*([a-z0-9.\-:\[\]_]+)\s*(?:[,|\s]|<[^>]+>){1,24}(?:port|پورت)\s*[:=]\s*(\d{1,5})\s*(?:[,|\s]|<[^>]+>){1,24}(?:secret|pass|key|سکرت|رمز)\s*[:=]\s*([A-Za-z0-9_\-+=/%]{16,256})`)
)

// ParseResult reports the outcome of extracting proxies from free-form text or a file.
type ParseResult struct {
	Proxies    []ProxySpec
	Duplicates int
	Invalid    int
	WebProxies int // Count of tg://webproxy links recognized & skipped (non-TCP relay format)
}

// ExtractProxies extracts and deduplicates all MTProto proxies from a file,
// HTML page (t.me/s/<channel>), or arbitrary pasted text.
func ExtractProxies(text string) ParseResult {
	return ExtractProxiesWithLabel(text, "")
}

// ExtractProxiesWithLabel extracts and deduplicates proxies, applying defaultLabel
// when a parsed proxy does not already carry an inline label.
func ExtractProxiesWithLabel(text, defaultLabel string) ParseResult {
	text = stripInvisible(unescapeHTMLDeep(text))
	seen := make(map[string]struct{})
	var res ParseResult

	addSpec := func(spec ProxySpec) {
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

	// Count recognized webproxy links so they aren't miscounted as broken links.
	res.WebProxies = len(webProxyRe.FindAllString(text, -1))

	// 1. Scan for multi-field / single-line "Server: ... Port: ... Secret: ..." blocks
	// (common in channels like @ProxyMTProto and Persian text-only posts).
	plainText := htmlTagRe.ReplaceAllString(text, " ")
	for _, m := range kvBlockRe.FindAllStringSubmatch(plainText, -1) {
		if len(m) == 4 {
			if spec, err := buildProxySpec(m[1], m[2], m[3], defaultLabel); err == nil {
				addSpec(spec)
			}
		}
	}

	// 2. Scan line-by-line for embedded URLs and host:port:secret formats.
	lines := strings.Split(text, "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}

		// Extract all embedded URLs on this line (handles multiple links in one HTML/chat line).
		matches := proxyLinkRe.FindAllString(line, -1)
		if len(matches) > 0 {
			for _, m := range matches {
				spec, err := ParseProxyLine(m)
				if err != nil {
					res.Invalid++
					continue
				}
				addSpec(spec)
			}
			continue
		}

		// Skip HTML markup lines so we don't count HTML attributes as invalid host:port:secret.
		if strings.Contains(line, "<") && strings.Contains(line, ">") {
			continue
		}

		spec, err := ParseProxyLine(line)
		if err != nil {
			low := strings.ToLower(line)
			if strings.Contains(low, "tg://proxy?") || strings.Contains(low, "t.me/proxy?") ||
				(strings.Count(line, ":") >= 2 && !strings.Contains(low, "http://") && !strings.Contains(low, "https://")) {
				res.Invalid++
			}
			continue
		}
		addSpec(spec)
	}

	return res
}
