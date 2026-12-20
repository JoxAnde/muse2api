package model

import (
	"strings"
	"testing"
)

func TestNormalizeProxySettingsModes(t *testing.T) {
	m, u, err := NormalizeProxySettings("", "")
	if err != nil || m != ProxyModeDefault || u != "" {
		t.Fatalf("empty mode = %q %q %v", m, u, err)
	}
	m, u, err = NormalizeProxySettings("direct", "http://ignored:8080")
	if err != nil || m != ProxyModeDirect || u != "" {
		t.Fatalf("direct should clear url: %q %q %v", m, u, err)
	}
	for _, raw := range []string{
		"http://127.0.0.1:8080",
		"https://user:pass@proxy.example:8443",
		"socks5://user:pass@127.0.0.1:1080",
	} {
		m, u, err = NormalizeProxySettings("custom", raw)
		if err != nil || m != ProxyModeCustom || u != raw {
			t.Fatalf("custom %q = %q %q %v", raw, m, u, err)
		}
	}
	if _, _, err := NormalizeProxySettings("weird", ""); err == nil {
		t.Fatal("unknown mode accepted")
	}
}

func TestValidateProxyURLRejectsBadSchemesAndHidesCredentials(t *testing.T) {
	for _, raw := range []string{"", "ftp://proxy.example:21", "http://", "http://proxy:badport", "socks4://host:1080", "http://user:secret@host:99999"} {
		err := ValidateProxyURL(raw)
		if err == nil {
			t.Fatalf("accepted invalid proxy %q", raw)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatalf("error leaked credentials: %v", err)
		}
	}
	if err := ValidateProxyURL("socks5://user:secret@host:1080"); err != nil {
		t.Fatalf("valid socks5 rejected: %v", err)
	}
}
