package forwarded

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

type seen struct {
	addr, host string
	https      bool
}

func serve(t *testing.T, trust *Trust, remote string, headers map[string]string) seen {
	t.Helper()
	var got seen
	h := trust.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = seen{r.RemoteAddr, r.Host, HTTPS(r)}
	}))
	r := httptest.NewRequest("GET", "http://muncher.local:8585/", nil)
	r.RemoteAddr = remote
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	h.ServeHTTP(httptest.NewRecorder(), r)
	return got
}

func TestWrap(t *testing.T) {
	trust, err := Parse([]string{"10.0.0.2, 172.16.0.0/12", "loopback"})
	if err != nil {
		t.Fatal(err)
	}
	proxied := map[string]string{
		"X-Forwarded-For":   "198.51.100.7",
		"X-Forwarded-Proto": "https",
		"X-Forwarded-Host":  "media.example.com",
	}
	for _, tc := range []struct {
		name    string
		trust   *Trust
		remote  string
		headers map[string]string
		want    seen
	}{
		{"nobody trusted", nil, "10.0.0.2:5000", proxied, seen{"10.0.0.2:5000", "muncher.local:8585", false}},
		{"stranger's headers ignored", trust, "203.0.113.4:5000", proxied, seen{"203.0.113.4:5000", "muncher.local:8585", false}},
		{"trusted proxy", trust, "10.0.0.2:5000", proxied, seen{"198.51.100.7:0", "media.example.com", true}},
		{"network and IPv4-mapped", trust, "[::ffff:172.20.0.3]:5000", proxied, seen{"198.51.100.7:0", "media.example.com", true}},
		{"no headers", trust, "127.0.0.1:5000", nil, seen{"127.0.0.1:5000", "muncher.local:8585", false}},
		// A visitor who sends their own X-Forwarded-For only adds to the
		// left; the proxy's entry (the rightmost untrusted) wins.
		{"spoofed chain", trust, "10.0.0.2:5000", map[string]string{"X-Forwarded-For": "1.1.1.1, 198.51.100.7"},
			seen{"198.51.100.7:0", "muncher.local:8585", false}},
		// Two proxies: the outer one is trusted too, so the visitor is behind it.
		{"two proxies", trust, "10.0.0.2:5000", map[string]string{"X-Forwarded-For": "198.51.100.7, 172.16.5.5"},
			seen{"198.51.100.7:0", "muncher.local:8585", false}},
		{"real ip", trust, "10.0.0.2:5000", map[string]string{"X-Real-Ip": "2001:db8::7"}, seen{"[2001:db8::7]:0", "muncher.local:8585", false}},
		{"ssl on", trust, "10.0.0.2:5000", map[string]string{"X-Forwarded-Ssl": "on"}, seen{"10.0.0.2:5000", "muncher.local:8585", true}},
		{"first proto wins", trust, "10.0.0.2:5000", map[string]string{"X-Forwarded-Proto": "https, http"}, seen{"10.0.0.2:5000", "muncher.local:8585", true}},
		{"bad host ignored", trust, "10.0.0.2:5000", map[string]string{"X-Forwarded-Host": "evil.com/x?y"}, seen{"10.0.0.2:5000", "muncher.local:8585", false}},
		{"garbage chain", trust, "10.0.0.2:5000", map[string]string{"X-Forwarded-For": "not-an-ip"}, seen{"10.0.0.2:5000", "muncher.local:8585", false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := serve(t, tc.trust, tc.remote, tc.headers); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParse(t *testing.T) {
	tr, err := Parse([]string{"private"})
	if err != nil || tr.Empty() || tr.String() != "10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, fc00::/7" {
		t.Fatalf("private: %v %v", tr, err)
	}
	if tr, err := Parse(nil); err != nil || !tr.Empty() {
		t.Fatalf("empty: %v %v", tr, err)
	}
	for _, bad := range []string{"10.0.0.300", "10.0.0.0/40", "proxy.example.com"} {
		if _, err := Parse([]string{bad}); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}

func TestLocal(t *testing.T) {
	trust, err := Parse([]string{"10.0.0.2"})
	if err != nil {
		t.Fatal(err)
	}
	local := func(trust *Trust, remote string, headers map[string]string) bool {
		var got bool
		h := trust.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = Local(r) }))
		r := httptest.NewRequest("GET", "http://muncher.local:8585/", nil)
		r.RemoteAddr = remote
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		h.ServeHTTP(httptest.NewRecorder(), r)
		return got
	}
	for _, tc := range []struct {
		name    string
		trust   *Trust
		remote  string
		headers map[string]string
		want    bool
	}{
		{"private address", trust, "192.168.1.20:5000", nil, true},
		{"loopback", nil, "127.0.0.1:5000", nil, true},
		{"loopback v6", nil, "[::1]:5000", nil, true},
		{"unique local v6", nil, "[fd12::5]:5000", nil, true},
		{"public address", trust, "203.0.113.9:5000", nil, false},
		{"public address claiming a private one", trust, "203.0.113.9:5000", map[string]string{"X-Forwarded-For": "192.168.1.5"}, false},
		{"public address claiming loopback", nil, "203.0.113.9:5000", map[string]string{"X-Real-IP": "127.0.0.1"}, false},
		// Not a trusted proxy: the header is a claim, and so is the private peer.
		{"private peer, no proxy trusted, relaying", nil, "10.0.0.9:5000", map[string]string{"X-Forwarded-For": "203.0.113.9"}, false},
		{"private peer, not the trusted proxy, relaying", trust, "10.0.0.9:5000", map[string]string{"X-Forwarded-For": "203.0.113.9"}, false},
		{"private peer, not the trusted proxy, claiming home", trust, "10.0.0.9:5000", map[string]string{"X-Forwarded-For": "192.168.1.5"}, false},
		// A trusted proxy tells who the visitor is.
		{"trusted proxy, visitor outside", trust, "10.0.0.2:5000", map[string]string{"X-Forwarded-For": "203.0.113.9"}, false},
		{"trusted proxy, visitor outside, claimed home first", trust, "10.0.0.2:5000", map[string]string{"X-Forwarded-For": "192.168.1.5, 203.0.113.9"}, false},
		{"trusted proxy, visitor at home", trust, "10.0.0.2:5000", map[string]string{"X-Forwarded-For": "192.168.1.5"}, true},
		{"trusted proxy, visitor at home by X-Real-IP only", trust, "10.0.0.2:5000", map[string]string{"X-Real-IP": "192.168.1.5"}, true},
		{"trusted proxy naming no visitor", trust, "10.0.0.2:5000", nil, false},
		{"trusted proxy naming no visitor, other headers only", trust, "10.0.0.2:5000", map[string]string{"X-Forwarded-Proto": "https"}, false},
		{"trusted proxy sets X-Real-IP, visitor sends home X-Forwarded-For", trust, "10.0.0.2:5000", map[string]string{"X-Real-IP": "203.0.113.9", "X-Forwarded-For": "192.168.1.5"}, false},
		{"trusted proxy, headers agree", trust, "10.0.0.2:5000", map[string]string{"X-Real-IP": "192.168.1.5", "X-Forwarded-For": "192.168.1.5"}, true},
	} {
		if got := local(tc.trust, tc.remote, tc.headers); got != tc.want {
			t.Errorf("%s: Local = %v, want %v", tc.name, got, tc.want)
		}
	}
}
