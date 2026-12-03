package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalCaller(t *testing.T) {
	for _, c := range []struct {
		addr, header string
		want         bool
	}{
		{"127.0.0.1:5000", "", true},
		{"[::1]:5000", "", true},
		{"192.168.1.20:5000", "", true},
		{"10.0.0.5:5000", "", true},
		{"[fe80::1]:5000", "", true},
		{"203.0.113.9:5000", "", false},                       // the internet
		{"127.0.0.1:5000", "203.0.113.9", false},              // a reverse proxy relaying someone
		{"192.168.1.20:5000", "host:evil.example.com", false}, // DNS rebinding
		{"192.168.1.20:5000", "host:nas.local:8585", true},
		{"192.168.1.20:5000", "host:mediaserver:8585", true},
	} {
		r := httptest.NewRequest("GET", "/api/v1/system/info", nil)
		r.RemoteAddr = c.addr
		r.Host = "192.168.1.5:8585"
		if h, ok := strings.CutPrefix(c.header, "host:"); ok {
			r.Host = h
		} else if c.header != "" {
			r.Header.Set("X-Forwarded-For", c.header)
		}
		if got := localCallerIn(r, false); got != c.want {
			t.Errorf("localCaller(%s, forwarded %q) = %v, want %v", c.addr, c.header, got, c.want)
		}
		// In a container only loopback counts: Docker relays the internet
		// from the bridge's private address.
		ip := strings.Trim(c.addr[:strings.LastIndex(c.addr, ":")], "[]")
		want := c.want && (ip == "127.0.0.1" || ip == "::1")
		if got := localCallerIn(r, true); got != want {
			t.Errorf("in a container, localCaller(%s, forwarded %q) = %v, want %v", c.addr, c.header, got, want)
		}
	}
}
