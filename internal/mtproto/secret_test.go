package mtproto

import (
	"encoding/base64"
	"encoding/hex"
	"testing"
)

func TestParseSecretVariants(t *testing.T) {
	rawKey := []byte{0x01, 0x23, 0x45, 0x67, 0x89, 0xab, 0xcd, 0xef, 0xfe, 0xdc, 0xba, 0x98, 0x76, 0x54, 0x32, 0x10}
	plainHex := hex.EncodeToString(rawKey)
	ddHex := "dd" + plainHex
	eeRaw := append([]byte{0xee}, append(append([]byte(nil), rawKey...), []byte("www.google.com")...)...)
	eeHex := hex.EncodeToString(eeRaw)
	eeB64URL := base64.RawURLEncoding.EncodeToString(eeRaw)
	eeB64Std := base64.StdEncoding.EncodeToString(eeRaw)

	tests := []struct {
		name      string
		input     string
		wantType  SecretType
		wantHost  string
		wantHex   string
		expectErr bool
	}{
		{"plain hex", plainHex, SecretTypeSimple, "", plainHex, false},
		{"dd hex", ddHex, SecretTypeSecured, "", ddHex, false},
		{"ee hex", eeHex, SecretTypeTLS, "www.google.com", eeHex, false},
		{"ee base64url", eeB64URL, SecretTypeTLS, "www.google.com", eeHex, false},
		{"ee base64std", eeB64Std, SecretTypeTLS, "www.google.com", eeHex, false},
		{"empty", "", "", "", "", true},
		{"too short", "abcd", "", "", "", true},
		{"bad prefix", "aa" + plainHex, "", "", "", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseSecret(tc.input)
			if tc.expectErr {
				if err == nil {
					t.Fatalf("expected error for %q, got %+v", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Type != tc.wantType {
				t.Fatalf("type = %q, want %q", got.Type, tc.wantType)
			}
			if got.CloakHost != tc.wantHost {
				t.Fatalf("host = %q, want %q", got.CloakHost, tc.wantHost)
			}
			if got.Hex() != tc.wantHex {
				t.Fatalf("hex = %q, want %q", got.Hex(), tc.wantHex)
			}
		})
	}
}

func TestExtractProxiesMixedFormats(t *testing.T) {
	rawKey := "0123456789abcdeffedcba9876543210"
	eeHex := "ee" + rawKey + hex.EncodeToString([]byte("cloudflare.com"))
	eeBytes, _ := hex.DecodeString(eeHex)
	eeB64 := base64.RawURLEncoding.EncodeToString(eeBytes)

	input := `
# Comment line
سلام این پروکسی جدید امروزه:
https://t.me/proxy?server=1.2.3.4&amp;port=443&amp;secret=` + eeB64 + `
tg://proxy?server=1.2.3.4&port=443&secret=` + eeHex + `
tg://proxy?server=5.6.7.8&port=8443&secret=dd` + rawKey + `
9.10.11.12:443:` + rawKey + `
[2001:db8::1]:443:dd` + rawKey + `
mtproto://` + rawKey + `@proxy.example.com:2083
broken:99999:notasecret
`
	res := ExtractProxies(input)
	if len(res.Proxies) != 5 {
		t.Fatalf("extracted %d proxies, want 5: %+v", len(res.Proxies), res.Proxies)
	}
	if res.Duplicates != 1 {
		t.Fatalf("duplicates = %d, want 1", res.Duplicates)
	}
	if res.Invalid != 1 {
		t.Fatalf("invalid = %d, want 1", res.Invalid)
	}
}

func TestSmartChannelFormatsFromRealChannels(t *testing.T) {
	input := `
<a href="https://t.me/ProxyMTProto">Channel</a>
<a href="https://t.me/ProxyDaemi/55391">Post</a>
<a href="https://t.me/webproxy?server=ir.criteriohumanorh.com&amp;secret=dd3748fc2eb27a7c86a9c8a3abbc41160f">Web</a>
<a href="https://t.me/proxy?server=77.42.47.223&amp;port=53287&amp;secret=Lbcp8Ff3yVSRkp0aKbkTSwAAAAAAAAAAAAAAAAAAAAA">ZeroPadded43</a>
<a href="https://t.me/proxy?server=5.222.148.172&amp;port=52267&amp;secret=Lbcp8Ff3yVSRkp0aKbkTSwAAAAAAAAAAAAAAAAAAAA">ZeroPadded42</a>
<a href="tg://proxy?server=upd.road-digger.info.&amp;amp;port=443&amp;amp;secret=3YnjRIGHSb16wSEzAiDCXQk=">TrailingDot</a>
<div>Server: online.prxtg.top Port: 443 Secret: eeb0e34b2c1bef72ac06b44351571b978e6f6e6c696e652e70727874672e746f70</div>
<div>سرور: 198.51.100.20 پورت: 8443 سکرت: dd0123456789abcdeffedcba9876543210</div>
`
	res := ExtractProxiesWithLabel(input, "@TestChan")
	if len(res.Proxies) != 5 {
		t.Fatalf("extracted %d proxies, want 5: %+v", len(res.Proxies), res.Proxies)
	}
	if res.Invalid != 0 {
		t.Fatalf("invalid = %d, want 0 (channel links & webproxy must not count as invalid)", res.Invalid)
	}
	if res.WebProxies != 1 {
		t.Fatalf("webproxies = %d, want 1", res.WebProxies)
	}
	for _, p := range res.Proxies {
		if p.Label != "@TestChan" {
			t.Errorf("expected channel label @TestChan on %s, got %q", p.Address(), p.Label)
		}
		if p.Host == "upd.road-digger.info." {
			t.Errorf("trailing DNS dot was not stripped: %q", p.Host)
		}
	}
}
