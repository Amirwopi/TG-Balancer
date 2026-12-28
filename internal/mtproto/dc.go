package mtproto

import (
	"net"
	"net/netip"
	"strings"
)

// Exact IPv4/IPv6 Telegram DC addresses compiled from Telegram Desktop, TDLib,
// MTProxy config, and known DC exceptions (notably DC4 hosts inside 149.154.167.0/24).
var exactDCByAddr = map[netip.Addr]int{
	// DC 1 (Miami)
	netip.MustParseAddr("149.154.175.50"):        1,
	netip.MustParseAddr("149.154.175.53"):        1,
	netip.MustParseAddr("149.154.175.55"):        1,
	netip.MustParseAddr("149.154.175.58"):        1,
	netip.MustParseAddr("149.154.175.59"):        1,
	netip.MustParseAddr("2001:b28:f23d:f001::a"): 1,
	netip.MustParseAddr("2001:b28:f23d:f001::e"): 1,

	// DC 2 (Amsterdam)
	netip.MustParseAddr("149.154.167.50"):       2,
	netip.MustParseAddr("149.154.167.51"):       2,
	netip.MustParseAddr("149.154.167.151"):      2,
	netip.MustParseAddr("149.154.167.220"):      2,
	netip.MustParseAddr("149.154.167.222"):      2,
	netip.MustParseAddr("149.154.167.223"):      2,
	netip.MustParseAddr("95.161.76.100"):        2,
	netip.MustParseAddr("2001:67c:4e8:f002::a"): 2,
	netip.MustParseAddr("2001:67c:4e8:f002::b"): 2,
	netip.MustParseAddr("2001:67c:4e8:f002::e"): 2,

	// DC 3 (Miami)
	netip.MustParseAddr("149.154.175.100"):       3,
	netip.MustParseAddr("149.154.175.101"):       3,
	netip.MustParseAddr("2001:b28:f23d:f003::a"): 3,
	netip.MustParseAddr("2001:b28:f23d:f003::e"): 3,

	// DC 4 (Amsterdam — includes exceptions inside 149.154.167.0/24)
	netip.MustParseAddr("149.154.167.43"):       4,
	netip.MustParseAddr("149.154.167.91"):       4,
	netip.MustParseAddr("149.154.167.92"):       4,
	netip.MustParseAddr("149.154.167.255"):      4,
	netip.MustParseAddr("149.154.165.120"):      4,
	netip.MustParseAddr("149.154.166.120"):      4,
	netip.MustParseAddr("91.108.4.136"):         4,
	netip.MustParseAddr("91.108.4.200"):         4,
	netip.MustParseAddr("2001:67c:4e8:f004::a"): 4,
	netip.MustParseAddr("2001:67c:4e8:f004::b"): 4,
	netip.MustParseAddr("2001:67c:4e8:f004::e"): 4,

	// DC 5 (Singapore)
	netip.MustParseAddr("149.154.171.5"):         5,
	netip.MustParseAddr("91.108.56.100"):         5,
	netip.MustParseAddr("91.108.56.130"):         5,
	netip.MustParseAddr("91.108.56.140"):         5,
	netip.MustParseAddr("91.108.56.165"):         5,
	netip.MustParseAddr("91.108.56.183"):         5,
	netip.MustParseAddr("2001:b28:f23f:f005::a"): 5,
	netip.MustParseAddr("2001:b28:f23f:f005::e"): 5,

	// CDN / Special DC 203
	netip.MustParseAddr("91.105.192.100"): 203,

	// Test DCs (10000 + DC)
	netip.MustParseAddr("149.154.175.10"):  10001,
	netip.MustParseAddr("149.154.167.40"):  10002,
	netip.MustParseAddr("149.154.175.117"): 10003,
}

type dcPrefix struct {
	prefix netip.Prefix
	dc     int
}

var dcPrefixes = []dcPrefix{
	// Specific DC sub-blocks first
	{netip.MustParsePrefix("149.154.175.48/28"), 1},
	{netip.MustParsePrefix("149.154.175.96/28"), 3},
	{netip.MustParsePrefix("149.154.161.0/24"), 2},
	{netip.MustParsePrefix("149.154.162.0/24"), 2},
	{netip.MustParsePrefix("149.154.163.0/24"), 2},
	{netip.MustParsePrefix("149.154.164.0/24"), 4},
	{netip.MustParsePrefix("149.154.165.0/24"), 4},
	{netip.MustParsePrefix("149.154.166.0/24"), 4},
	{netip.MustParsePrefix("149.154.167.0/24"), 2},
	{netip.MustParsePrefix("149.154.170.0/24"), 5},
	{netip.MustParsePrefix("149.154.171.0/24"), 5},
	{netip.MustParsePrefix("91.108.4.0/22"), 4},
	{netip.MustParsePrefix("91.108.8.0/22"), 4},
	{netip.MustParsePrefix("91.108.12.0/22"), 4},
	{netip.MustParsePrefix("91.108.16.0/22"), 2},
	{netip.MustParsePrefix("91.108.20.0/22"), 2},
	{netip.MustParsePrefix("91.108.56.0/22"), 5},
	{netip.MustParsePrefix("95.161.76.0/22"), 2},
	{netip.MustParsePrefix("91.105.192.0/23"), 203},
	{netip.MustParsePrefix("185.76.151.0/24"), 2},

	// IPv6 Telegram DC prefixes
	{netip.MustParsePrefix("2001:b28:f23d:f001::/64"), 1},
	{netip.MustParsePrefix("2001:67c:4e8:f002::/64"), 2},
	{netip.MustParsePrefix("2001:b28:f23d:f003::/64"), 3},
	{netip.MustParsePrefix("2001:67c:4e8:f004::/64"), 4},
	{netip.MustParsePrefix("2001:b28:f23f:f005::/64"), 5},
}

// Broad Telegram AS62041 / AS62014 / AS59930 IP allocations used to identify
// whether a SOCKS5 target belongs to Telegram's network.
var telegramNetworkPrefixes = []netip.Prefix{
	netip.MustParsePrefix("91.108.4.0/22"),
	netip.MustParsePrefix("91.108.8.0/22"),
	netip.MustParsePrefix("91.108.12.0/22"),
	netip.MustParsePrefix("91.108.16.0/22"),
	netip.MustParsePrefix("91.108.20.0/22"),
	netip.MustParsePrefix("91.108.56.0/22"),
	netip.MustParsePrefix("91.105.192.0/23"),
	netip.MustParsePrefix("95.161.76.0/22"),
	netip.MustParsePrefix("149.154.160.0/20"),
	netip.MustParsePrefix("185.76.151.0/24"),
	netip.MustParsePrefix("2001:b28:f23d::/48"),
	netip.MustParsePrefix("2001:b28:f23f::/48"),
	netip.MustParsePrefix("2001:67c:4e8::/48"),
	netip.MustParsePrefix("2001:b28:f23c::/48"),
	netip.MustParsePrefix("2a0a:f280::/32"),
}

// IsValidDCID reports whether dc is a valid Telegram Data Center ID
// (positive main DC, negative media DC, CDN DC 203, or test DC 10001..10005).
func IsValidDCID(dc int16) bool {
	abs := int(dc)
	if abs < 0 {
		abs = -abs
	}
	if abs >= 1 && abs <= 5 {
		return true
	}
	if abs == 203 {
		return true
	}
	if abs >= 10001 && abs <= 10005 {
		return true
	}
	return false
}

// IsTelegramHost reports whether host (an IP address or Telegram DC hostname)
// belongs to Telegram's MTProto infrastructure.
func IsTelegramHost(host string) bool {
	h := strings.TrimSpace(strings.Trim(host, "[]"))
	if h == "" {
		return false
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		addr = addr.Unmap()
		if _, ok := exactDCByAddr[addr]; ok {
			return true
		}
		for _, p := range telegramNetworkPrefixes {
			if p.Contains(addr) {
				return true
			}
		}
		return false
	}

	lower := strings.ToLower(h)
	return strings.HasSuffix(lower, ".web.telegram.org") ||
		strings.HasSuffix(lower, ".telegram.org")
}

// LookupDCByHost returns the Telegram DC ID for a given IP or hostname,
// along with whether the match was exact (high confidence) and found.
func LookupDCByHost(host string) (dc int16, exact bool, ok bool) {
	h := strings.TrimSpace(strings.Trim(host, "[]"))
	if addr, err := netip.ParseAddr(h); err == nil {
		addr = addr.Unmap()
		if d, exists := exactDCByAddr[addr]; exists {
			return int16(d), true, true
		}
		for _, entry := range dcPrefixes {
			if entry.prefix.Contains(addr) {
				return int16(entry.dc), false, true
			}
		}
		return 0, false, false
	}

	// Hostname fallback (e.g. pluto/venus/aurora/vesta/flora or kws1..5)
	lower := strings.ToLower(h)
	switch {
	case strings.Contains(lower, "pluto") || strings.Contains(lower, "kws1"):
		return 1, false, true
	case strings.Contains(lower, "venus") || strings.Contains(lower, "kws2"):
		return 2, false, true
	case strings.Contains(lower, "aurora") || strings.Contains(lower, "kws3"):
		return 3, false, true
	case strings.Contains(lower, "vesta") || strings.Contains(lower, "kws4"):
		return 4, false, true
	case strings.Contains(lower, "flora") || strings.Contains(lower, "kws5"):
		return 5, false, true
	}
	return 0, false, false
}

// ResolveTargetDC combines the DC ID embedded in the client's obfuscated2
// header (if present) with the SOCKS5 destination host.
func ResolveTargetDC(headerDC int16, destHost string) int16 {
	ipDC, exact, hasIPDC := LookupDCByHost(destHost)
	headerValid := IsValidDCID(headerDC)

	if hasIPDC && exact {
		// If the header matches the exact IP's DC (including negative media sign),
		// preserve the header DC so media connections (-2, -4) keep their sign.
		if headerValid && absInt16(headerDC) == absInt16(ipDC) {
			return headerDC
		}
		if headerValid {
			// Official Telegram Desktop always sets the authoritative DC ID in the header.
			return headerDC
		}
		return ipDC
	}

	if headerValid {
		return headerDC
	}
	if hasIPDC {
		return ipDC
	}
	return 2 // Telegram default DC
}

func absInt16(v int16) int16 {
	if v < 0 {
		return -v
	}
	return v
}

// ParseHostFromAddr extracts the host part from "host:port" or returns addr as-is.
func ParseHostFromAddr(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return strings.Trim(addr, "[]")
	}
	return host
}
