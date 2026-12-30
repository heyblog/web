package edgerequest

import (
	"errors"
	"net/http"
	"net/netip"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// PublicIP rejects private, special-use and transition ranges, including mapped IPv4.
func PublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	if ip.Is6() && (ip.As16()[0]&0xe0) != 0x20 {
		return false
	}
	for _, raw := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "2001::/32", "2002::/16", "64:ff9b::/96", "64:ff9b:1::/48"} {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil || prefix.Contains(ip) {
			return false
		}
	}
	return true
}

// SafeHeaders restricts task-controlled headers. Service authentication never enters this map.
func SafeHeaders(headers http.Header) (http.Header, error) {
	result := make(http.Header)
	for name, values := range headers {
		key := strings.ToLower(name)
		switch key {
		case "user-agent", "accept", "accept-language", "if-none-match", "if-modified-since", "cache-control", "pragma", "x-heyblog-proof":
		default:
			if !strings.HasPrefix(key, "x-") || strings.HasPrefix(key, "x-forwarded-") || strings.HasPrefix(key, "x-heyblog-") || strings.Contains(key, "authorization") || strings.Contains(key, "token") || strings.Contains(key, "secret") {
				return nil, &Error{Kind: Security, Cause: errors.New("request header is reserved")}
			}
		}
		if len(name) > 128 || !httpguts.ValidHeaderFieldName(name) || len(values) != 1 || len(values[0]) > 8192 || !httpguts.ValidHeaderFieldValue(values[0]) {
			return nil, &Error{Kind: Security, Cause: errors.New("invalid request header")}
		}
		result.Set(name, values[0])
	}
	result.Set("Cache-Control", "no-cache, no-store")
	result.Set("Pragma", "no-cache")
	return result, nil
}

// ConfiguredHeaders validates operator-provided headers before signing.
// Authentication and the bot identity are supplied by the API separately.
func ConfiguredHeaders(values map[string]string) (http.Header, error) {
	if len(values) > 16 {
		return nil, errors.New("too many headers")
	}
	headers := make(http.Header, len(values))
	for key, value := range values {
		if !httpguts.ValidHeaderFieldName(key) || !httpguts.ValidHeaderFieldValue(value) || len(value) > 1024 {
			return nil, errors.New("invalid request header")
		}
		switch http.CanonicalHeaderKey(key) {
		case "Authorization", "Cookie", "Host", "Connection", "Content-Length", "Transfer-Encoding", "Proxy-Authorization", "User-Agent", "X-Heyblog-Proof", "X-Web-Token", "X-Api-Key", "X-Apikey":
			return nil, errors.New("reserved request header")
		}
		if strings.HasPrefix(strings.ToLower(key), "x-heyblog-") {
			return nil, errors.New("reserved request header")
		}
		if _, exists := headers[http.CanonicalHeaderKey(key)]; exists {
			return nil, errors.New("duplicate request header")
		}
		headers.Set(key, value)
	}
	if _, err := SafeHeaders(headers); err != nil {
		return nil, errors.New("unsupported request header")
	}
	return headers, nil
}
