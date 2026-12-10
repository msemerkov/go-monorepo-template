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
// trustedProxies is 0, the chain is shorter or the element is not an IP.
func ClientIP(r *http.Request, trustedProxies int) string {
	if trustedProxies > 0 {
		chain := forwardedFor(r)
		if len(chain) >= trustedProxies {
			if addr, err := netip.ParseAddr(chain[len(chain)-trustedProxies]); err == nil {
				return addr.String()
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// forwardedFor joins every X-Forwarded-For header in order and drops blank
// elements.
func forwardedFor(r *http.Request) []string {
	var chain []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for part := range strings.SplitSeq(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				chain = append(chain, part)
			}
		}
	}
	return chain
}
