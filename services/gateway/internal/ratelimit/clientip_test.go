package ratelimit_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"example.com/acme/services/gateway/internal/ratelimit"
)

func TestClientIP(t *testing.T) {
	tests := []struct {
		name    string
		peer    string
		xff     []string
		trusted int
		want    string
	}{
		{name: "no header", peer: "10.0.0.9:51000", trusted: 1, want: "10.0.0.9"},
		{name: "one proxy", peer: "10.0.0.9:51000", xff: []string{"198.51.100.1, 203.0.113.7"}, trusted: 1, want: "203.0.113.7"},
		{name: "two proxies", peer: "10.0.0.9:51000", xff: []string{"198.51.100.1, 203.0.113.7"}, trusted: 2, want: "198.51.100.1"},
		{name: "chain shorter than N", peer: "10.0.0.9:51000", xff: []string{"198.51.100.1, 203.0.113.7"}, trusted: 3, want: "10.0.0.9"},
		{name: "N is zero", peer: "10.0.0.9:51000", xff: []string{"203.0.113.7"}, trusted: 0, want: "10.0.0.9"},
		{
			name: "headers joined in order", peer: "10.0.0.9:51000",
			xff: []string{"192.0.2.1", "198.51.100.1, 203.0.113.7"}, trusted: 3, want: "192.0.2.1",
		},
		{
			name: "blank elements dropped", peer: "10.0.0.9:51000",
			xff: []string{"192.0.2.1, , ,203.0.113.7", "", " "}, trusted: 2, want: "192.0.2.1",
		},
		{name: "elements trimmed", peer: "10.0.0.9:51000", xff: []string{"192.0.2.1,\t203.0.113.7 "}, trusted: 1, want: "203.0.113.7"},
		{name: "not an IP", peer: "10.0.0.9:51000", xff: []string{"203.0.113.7, unknown"}, trusted: 1, want: "10.0.0.9"},
		{name: "IP with port", peer: "10.0.0.9:51000", xff: []string{"203.0.113.7:443"}, trusted: 1, want: "10.0.0.9"},
		{name: "forged leading elements", peer: "10.0.0.9:51000", xff: []string{"1.2.3.4, 5.6.7.8, 203.0.113.7"}, trusted: 1, want: "203.0.113.7"},
		{name: "IPv6 element", peer: "10.0.0.9:51000", xff: []string{"2001:db8::1"}, trusted: 1, want: "2001:db8::1"},
		{name: "IPv6 peer", peer: "[2001:db8::2]:443", trusted: 1, want: "2001:db8::2"},
		{name: "only blanks", peer: "10.0.0.9:51000", xff: []string{" , ,"}, trusted: 1, want: "10.0.0.9"},
		{name: "IPv4-mapped IPv6 in XFF", peer: "10.0.0.9:51000", xff: []string{"::ffff:203.0.113.7"}, trusted: 1, want: "203.0.113.7"},
		{name: "IPv4-mapped IPv6 peer with port", peer: "[::ffff:203.0.113.7]:443", trusted: 1, want: "203.0.113.7"},
		{name: "IPv4-mapped IPv6 bare peer", peer: "::ffff:203.0.113.7", trusted: 1, want: "203.0.113.7"},
		{name: "non-canonical IPv6 in XFF", peer: "10.0.0.9:51000", xff: []string{"2001:0db8:0000:0000:0000:0000:0000:0001"}, trusted: 1, want: "2001:db8::1"},
		{name: "non-canonical IPv6 peer with port", peer: "[2001:0db8::0001]:443", trusted: 1, want: "2001:db8::1"},
		{name: "non-canonical IPv6 bare peer", peer: "2001:0db8::0001", trusted: 1, want: "2001:db8::1"},
		{name: "zone ID in XFF rejected", peer: "[::ffff:10.0.0.9]:51000", xff: []string{"2001:db8::1%eth0"}, trusted: 1, want: "10.0.0.9"},
		{name: "link-local zone ID in XFF rejected", peer: "[2001:0db8::0002]:443", xff: []string{"fe80::1%lo0"}, trusted: 1, want: "2001:db8::2"},
		{name: "negative trustedProxies", peer: "[::ffff:10.0.0.9]:51000", xff: []string{"203.0.113.7"}, trusted: -1, want: "10.0.0.9"},
		{name: "unparseable bare peer", peer: "unix", xff: []string{"unknown"}, trusted: 1, want: "unix"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/example", nil)
			r.RemoteAddr = tt.peer
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			if got := ratelimit.ClientIP(r, tt.trusted); got != tt.want {
				t.Errorf("ClientIP = %q, want %q", got, tt.want)
			}
		})
	}
}
