package hatch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"muse2api/internal/model"
	"muse2api/internal/muse/protocol"
)

func requestForProxyTest(t *testing.T, raw string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestProxySpecRoutes(t *testing.T) {
	direct, err := resolveProxySpec("direct", "", "")
	if err != nil || !direct.direct {
		t.Fatalf("direct spec: %+v %v", direct, err)
	}
	if direct.proxyFunc() != nil {
		t.Fatal("direct mode must disable proxy lookup")
	}
	client := cloneHTTPClientForProxy(&http.Client{}, direct)
	tr, ok := client.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil {
		t.Fatal("direct HTTP transport must set Proxy=nil")
	}
	dialer := cloneWSDialerForProxy(nil, direct)
	if dialer.Proxy != nil {
		t.Fatal("direct WS dialer must set Proxy=nil")
	}

	custom, err := resolveProxySpec("custom", "http://user:pass@127.0.0.1:8888", "http://127.0.0.1:9999")
	if err != nil || custom.fixed == nil || custom.fixed.Port() != "8888" {
		t.Fatalf("custom spec: %+v %v", custom, err)
	}
	got, err := custom.proxyFunc()(requestForProxyTest(t, "https://muse.ai"))
	if err != nil || got.Host != "127.0.0.1:8888" || got.User.Username() != "user" {
		t.Fatalf("custom proxy func = %v %v", got, err)
	}
	dialer = cloneWSDialerForProxy(nil, custom)
	got, err = dialer.Proxy(requestForProxyTest(t, "wss://hatch.metaaivm.com/v1/noise"))
	if err != nil || got.Host != "127.0.0.1:8888" {
		t.Fatalf("custom WS proxy = %v %v", got, err)
	}

	def, err := resolveProxySpec("default", "", "socks5://127.0.0.1:1080")
	if err != nil || def.fixed == nil || def.fixed.Scheme != "socks5" {
		t.Fatalf("default spec: %+v %v", def, err)
	}
	got, err = def.proxyFunc()(requestForProxyTest(t, "https://muse.ai"))
	if err != nil || got.String() != "socks5://127.0.0.1:1080" {
		t.Fatalf("default proxy func = %v %v", got, err)
	}
}

func TestAccountProxyDrivesHTTPAndRebuildsClientOnChange(t *testing.T) {
	var proxyHits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"active","vm_id":"vm1","vm_state":"RUNNING"}`))
	}))
	defer proxy.Close()

	store := &stubStore{accounts: map[string]model.Account{
		"custom": {ID: "custom", ProxyMode: "custom", ProxyURL: proxy.URL},
		"direct": {ID: "direct", ProxyMode: "direct"},
		"legacy": {ID: "legacy"},
	}}
	site, err := url.Parse("http://muse.invalid")
	if err != nil {
		t.Fatal(err)
	}
	driver := NewDriver(DriverConfig{SiteURL: site, DefaultProxyURL: proxy.URL}, store)
	defer driver.Close()

	session, err := driver.CheckSession(context.Background(), protocol.AccountCredentials{ID: "custom", Cookies: map[string]string{"hatch_sess": "s"}})
	if err != nil || session == nil || !session.Valid {
		t.Fatalf("custom proxy check failed: %+v %v", session, err)
	}
	if proxyHits.Load() != 1 {
		t.Fatalf("custom proxy hits = %d, want 1", proxyHits.Load())
	}
	// Missing proxy mode falls back to the stored account (legacy -> default).
	if _, err := driver.CheckSession(context.Background(), protocol.AccountCredentials{ID: "legacy", Cookies: map[string]string{"hatch_sess": "s"}}); err != nil {
		t.Fatalf("legacy default check failed: %v", err)
	}
	if proxyHits.Load() != 2 {
		t.Fatalf("default proxy hits = %d, want 2", proxyHits.Load())
	}

	first, err := driver.clientFor(protocol.AccountCredentials{ID: "custom", ProxyMode: "custom", ProxyURL: proxy.URL})
	if err != nil {
		t.Fatal(err)
	}
	second, err := driver.clientFor(protocol.AccountCredentials{ID: "custom", ProxyMode: "direct"})
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("changing account proxy reused old client")
	}
}

func TestDirectModeIgnoresEnvironmentProxy(t *testing.T) {
	var hits atomic.Int32
	envProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"active","vm_id":"vm-direct","vm_state":"RUNNING"}`))
	}))
	defer envProxy.Close()
	t.Setenv("HTTP_PROXY", envProxy.URL)
	t.Setenv("HTTPS_PROXY", envProxy.URL)

	site, _ := url.Parse("http://muse.invalid")
	store := &stubStore{accounts: map[string]model.Account{"direct": {ID: "direct", ProxyMode: "direct"}}}
	driver := NewDriver(DriverConfig{SiteURL: site}, store)
	defer driver.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := driver.CheckSession(ctx, protocol.AccountCredentials{ID: "direct", Cookies: map[string]string{"hatch_sess": "s"}}); err == nil {
		t.Fatal("direct mode unexpectedly reached environment proxy")
	}
	if hits.Load() != 0 {
		t.Fatalf("direct mode used environment proxy %d times", hits.Load())
	}
}

func TestInvalidCustomProxyRejectedWithoutLeaking(t *testing.T) {
	_, err := resolveProxySpec("custom", "http://user:topsecret@host:badport", "")
	if err == nil {
		t.Fatal("invalid custom proxy accepted")
	}
	if strings.Contains(err.Error(), "topsecret") {
		t.Fatalf("error leaked proxy credentials: %v", err)
	}
}
