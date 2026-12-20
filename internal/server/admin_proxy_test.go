package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"muse2api/internal/model"
)

func TestAdminAccountProxySettings(t *testing.T) {
	s, h := testServer(t, &fakeDriver{})
	cookie := adminLogin(t, h)
	id := s.store.ListAccounts()[0].ID

	rec := adminRequest(h, "GET", "/admin/accounts", "", cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"proxy_mode":"default"`) {
		t.Fatalf("default proxy mode missing: %d %s", rec.Code, rec.Body.String())
	}

	payload, _ := json.Marshal(map[string]any{"proxy_mode": "custom", "proxy_url": "socks5://user:pass@127.0.0.1:1080"})
	rec = adminRequest(h, "PATCH", "/admin/accounts/"+id, string(payload), cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"proxy_mode":"custom"`) {
		t.Fatalf("set custom proxy failed: %d %s", rec.Code, rec.Body.String())
	}
	got, err := s.store.GetAccount(id)
	if err != nil || got.ProxyMode != model.ProxyModeCustom || got.ProxyURL != "socks5://user:pass@127.0.0.1:1080" {
		t.Fatalf("persisted proxy mismatch: %+v %v", got, err)
	}

	// Invalid mode and URL must fail without echoing proxy credentials.
	rec = adminRequest(h, "PATCH", "/admin/accounts/"+id, `{"proxy_mode":"weird"}`, cookie)
	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "pass") {
		t.Fatalf("invalid mode: %d %s", rec.Code, rec.Body.String())
	}
	rec = adminRequest(h, "PATCH", "/admin/accounts/"+id, `{"proxy_mode":"custom","proxy_url":"ftp://user:topsecret@host:21"}`, cookie)
	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "topsecret") {
		t.Fatalf("invalid url: %d %s", rec.Code, rec.Body.String())
	}
	got, _ = s.store.GetAccount(id)
	if got.ProxyMode != model.ProxyModeCustom || got.ProxyURL != "socks5://user:pass@127.0.0.1:1080" {
		t.Fatalf("failed patch mutated stored proxy: %+v", got)
	}

	// Switching to direct clears the stored custom URL.
	rec = adminRequest(h, "PATCH", "/admin/accounts/"+id, `{"proxy_mode":"direct"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("set direct failed: %d %s", rec.Code, rec.Body.String())
	}
	got, _ = s.store.GetAccount(id)
	if got.ProxyMode != model.ProxyModeDirect || got.ProxyURL != "" {
		t.Fatalf("direct did not clear proxy url: %+v", got)
	}
}
