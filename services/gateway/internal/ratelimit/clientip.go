package ratelimit

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ClientIP returns the trustedProxies-th X-Forwarded-For element counted from
// the end: each trusted proxy appends the peer it saw, while the leading
// elements are the client's to forge. It falls back to the TCP peer when
// trustedProxies <= 0, the chain is shorter, or the element is not a valid IP.
func ClientIP(r *http.Request, trustedProxies int) string {
	if trustedProxies > 0 {
		if raw, ok := nthForwardedFromEnd(r, trustedProxies); ok {
			if ip, ok := parseIP(raw); ok {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip, ok := parseIP(host); ok {
		return ip
	}
	return host
}

func parseIP(s string) (string, bool) {
	addr, err := netip.ParseAddr(s)
	if err != nil || addr.Zone() != "" {
		return "", false
	}
	return addr.Unmap().String(), true
}

func nthForwardedFromEnd(r *http.Request, n int) (string, bool) {
	vals := r.Header.Values("X-Forwarded-For")
	for i := len(vals) - 1; i >= 0; i-- {
		var seg string
		var ok bool
		if seg, n, ok = nthInHeader(vals[i], n); ok {
			return seg, true
		}
	}
	return "", false
}

func nthInHeader(v string, n int) (string, int, bool) {
	for {
		idx := strings.LastIndexByte(v, ',')
		part := strings.TrimSpace(v[idx+1:])
		if part != "" {
			n--
			if n == 0 {
				return part, 0, true
			}
		}
		if idx < 0 {
			return "", n, false
		}
		v = v[:idx]
	}
}
