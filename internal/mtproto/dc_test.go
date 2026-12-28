package mtproto

import "testing"

func TestDCLookupAndResolution(t *testing.T) {
	tests := []struct {
		host   string
		wantTG bool
		wantDC int16
	}{
		{"149.154.175.50", true, 1},
		{"149.154.167.51", true, 2},
		{"149.154.167.91", true, 4}, // DC4 inside 149.154.167.0/24!
		{"149.154.167.43", true, 4}, // DC4 exception
		{"149.154.175.100", true, 3},
		{"91.108.56.130", true, 5},
		{"2001:67c:4e8:f002::a", true, 2},
		{"2001:67c:4e8:f004::a", true, 4},
		{"149.154.167.40", true, 10002},
		{"8.8.8.8", false, 0},
		{"example.com", false, 0},
	}

	for _, tc := range tests {
		if got := IsTelegramHost(tc.host); got != tc.wantTG {
			t.Errorf("IsTelegramHost(%q) = %v, want %v", tc.host, got, tc.wantTG)
		}
		dc, _, ok := LookupDCByHost(tc.host)
		if tc.wantDC != 0 && (!ok || dc != tc.wantDC) {
			t.Errorf("LookupDCByHost(%q) = (%d, %v), want (%d, true)", tc.host, dc, ok, tc.wantDC)
		}
	}

	// Preserve negative media DC from obfuscated2 header.
	if got := ResolveTargetDC(-2, "149.154.167.51"); got != -2 {
		t.Fatalf("ResolveTargetDC(-2, DC2) = %d, want -2", got)
	}
	// Fall back to IP lookup when header DC is 0.
	if got := ResolveTargetDC(0, "149.154.167.91"); got != 4 {
		t.Fatalf("ResolveTargetDC(0, DC4 IP) = %d, want 4", got)
	}
	// Trust valid header DC even on unlisted Telegram IP.
	if got := ResolveTargetDC(5, "149.154.160.12"); got != 5 {
		t.Fatalf("ResolveTargetDC(5, unlisted) = %d, want 5", got)
	}
}
