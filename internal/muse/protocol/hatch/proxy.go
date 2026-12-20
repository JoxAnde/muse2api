package hatch

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"muse2api/internal/model"
)

// proxySpec describes the effective outbound route for one account.
// key is an internal cache key; it may contain credentials and must never be
// logged or returned to clients.
type proxySpec struct {
	key    string
	fixed  *url.URL
	useEnv bool
	direct bool
}

// resolveProxySpec picks the outbound proxy for an account:
//   - default: use the global default proxy URL when configured, otherwise
//     keep the historical ProxyFromEnvironment behavior;
//   - direct: explicitly disable all proxies (ignores HTTPS_PROXY/HTTP_PROXY);
//   - custom: use the account's own proxy URL.
func resolveProxySpec(mode, rawURL, defaultURL string) (proxySpec, error) {
	switch model.NormalizeProxyMode(mode) {
	case model.ProxyModeDirect:
		return proxySpec{key: "direct\x00", direct: true}, nil
	case model.ProxyModeCustom:
		if err := model.ValidateProxyURL(rawURL); err != nil {
			return proxySpec{}, err
		}
		u, err := url.Parse(strings.TrimSpace(rawURL))
		if err != nil {
			return proxySpec{}, errors.New("账号自定义代理地址无效")
		}
		return proxySpec{key: "custom\x00" + u.String(), fixed: u}, nil
	case model.ProxyModeDefault:
		raw := strings.TrimSpace(defaultURL)
		if raw == "" {
			return proxySpec{key: "default-env\x00", useEnv: true}, nil
		}
		if err := model.ValidateProxyURL(raw); err != nil {
			return proxySpec{}, errors.New("默认代理地址无效")
		}
		u, err := url.Parse(raw)
		if err != nil {
			return proxySpec{}, errors.New("默认代理地址无效")
		}
		return proxySpec{key: "default-fixed\x00" + u.String(), fixed: u}, nil
	default:
		return proxySpec{}, errors.New("账号代理模式无效")
	}
}

func (p proxySpec) proxyFunc() func(*http.Request) (*url.URL, error) {
	switch {
	case p.direct:
		// A nil Proxy function disables environment proxy lookup entirely.
		return nil
	case p.fixed != nil:
		return http.ProxyURL(p.fixed)
	case p.useEnv:
		return http.ProxyFromEnvironment
	default:
		return nil
	}
}

func cloneHTTPClientForProxy(base *http.Client, spec proxySpec) *http.Client {
	var tr *http.Transport
	if base != nil {
		if existing, ok := base.Transport.(*http.Transport); ok && existing != nil {
			tr = existing.Clone()
		}
	}
	if tr == nil {
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			tr = dt.Clone()
		} else {
			tr = &http.Transport{}
		}
	}
	tr.Proxy = spec.proxyFunc()
	client := &http.Client{Timeout: 30 * time.Second}
	if base != nil {
		*client = *base
	}
	client.Transport = tr
	return client
}

func cloneWSDialerForProxy(base *websocket.Dialer, spec proxySpec) *websocket.Dialer {
	dialer := &websocket.Dialer{HandshakeTimeout: 20 * time.Second}
	if base != nil {
		*dialer = *base
	}
	dialer.Proxy = spec.proxyFunc()
	return dialer
}
