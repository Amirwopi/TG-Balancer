package fetcher

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNormalizeSourceURL(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"@ProxyMTProto", "https://t.me/s/ProxyMTProto"},
		{"ProxyMTProto", "https://t.me/s/ProxyMTProto"},
		{"t.me/ProxyMTProto", "https://t.me/s/ProxyMTProto"},
		{"https://t.me/ProxyMTProto", "https://t.me/s/ProxyMTProto"},
		{"https://t.me/s/ProxyMTProto", "https://t.me/s/ProxyMTProto"},
		{"https://github.com/Amirwopi/Proxy-Pulse/blob/main/all.txt", "https://raw.githubusercontent.com/Amirwopi/Proxy-Pulse/main/all.txt"},
		{"https://example.com/proxies.txt", "https://example.com/proxies.txt"},
	}

	if got := ChannelTag("https://github.com/Amirwopi/Proxy-Pulse/blob/main/all.txt"); got != "Amirwopi/Proxy-Pulse" {
		t.Errorf("ChannelTag(github blob) = %q, want Amirwopi/Proxy-Pulse", got)
	}

	for _, tc := range tests {
		got, err := NormalizeSourceURL(tc.in)
		if err != nil {
			t.Errorf("NormalizeSourceURL(%q) error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeSourceURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFetchSourceDirect(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("tg://proxy?server=1.2.3.4&port=443&secret=dd0123456789abcdeffedcba9876543210\n"))
	}))
	defer ts.Close()

	cli := NewHTTPClient("", 5*time.Second)
	body, resolved, err := FetchSource(context.Background(), cli, ts.URL)
	if err != nil {
		t.Fatalf("FetchSource: %v", err)
	}
	if resolved != ts.URL {
		t.Fatalf("resolved = %q, want %q", resolved, ts.URL)
	}
	if len(body) == 0 {
		t.Fatal("expected non-empty body")
	}
}
