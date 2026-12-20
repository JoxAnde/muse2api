package model

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
)

const (
	ProxyModeDefault = "default"
	ProxyModeDirect  = "direct"
	ProxyModeCustom  = "custom"
)

// NormalizeProxyMode maps empty/legacy values to the default-follow mode.
// Unknown values are returned normalized-but-unchanged so validators can
// reject them explicitly.
func NormalizeProxyMode(mode string) string {
	m := strings.ToLower(strings.TrimSpace(mode))
	if m == "" {
		return ProxyModeDefault
	}
	return m
}

// ValidateProxyURL accepts HTTP(S) and SOCKS5 proxy URLs, including optional
// embedded credentials. Errors never echo the raw URL because it may contain
// a proxy password.
func ValidateProxyURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("代理地址不能为空")
	}
	for _, r := range raw {
		if r <= 0x20 || r == 0x7f {
			return errors.New("代理地址格式无效")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("代理地址格式无效")
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5":
	default:
		return errors.New("代理地址仅支持 http、https 或 socks5")
	}
	if u.Opaque != "" || u.Host == "" || u.Hostname() == "" {
		return errors.New("代理地址缺少主机")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return errors.New("代理地址端口无效")
		}
	}
	return nil
}

// NormalizeProxySettings validates a mode/URL pair and clears proxy_url for
// non-custom modes. It returns errors that are safe to surface to admins
// without leaking embedded proxy credentials.
func NormalizeProxySettings(mode, proxyURL string) (string, string, error) {
	m := NormalizeProxyMode(mode)
	switch m {
	case ProxyModeDefault, ProxyModeDirect:
		return m, "", nil
	case ProxyModeCustom:
		raw := strings.TrimSpace(proxyURL)
		if err := ValidateProxyURL(raw); err != nil {
			return "", "", err
		}
		return ProxyModeCustom, raw, nil
	default:
		return "", "", errors.New("代理模式仅支持跟随默认、直连或自定义")
	}
}
