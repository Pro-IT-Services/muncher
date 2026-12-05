// Package forwarded believes a reverse proxy's X-Forwarded-* headers, but
// only from the proxies the admin named (MUNCHER_TRUSTED_PROXIES, or
// trusted_proxies in config.yaml). From anyone else the headers are
// ignored, so nobody can claim another address or HTTPS by sending them.
//
// Behind a trusted proxy, a request's RemoteAddr becomes the visitor's
// address, its Host the name the visitor used, and HTTPS reports whether the
// visitor came over HTTPS. Everything that reads those (sign-in limits, the
// device list, the cross-site check, the Secure cookie flag) then works as if
// there were no proxy.
package forwarded

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Trust is a set of proxy addresses whose forwarding headers are believed.
// The zero value (and nil) trusts nobody.
type Trust struct {
	nets []netip.Prefix
}

// Parse reads a list of addresses and networks: "10.0.0.5",
// "172.16.0.0/12", "fd00::/8", and the shorthands "loopback" (127.0.0.0/8,
// ::1) and "private" (the private and unique-local ranges). Entries may also
// be comma or space separated.
func Parse(list []string) (*Trust, error) {
	t := &Trust{}
	for _, item := range list {
		for _, s := range strings.FieldsFunc(item, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
			switch strings.ToLower(s) {
			case "loopback":
				t.nets = append(t.nets, netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128"))
				continue
			case "private":
				for _, p := range []string{"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7"} {
					t.nets = append(t.nets, netip.MustParsePrefix(p))
				}
				continue
			}
			if strings.Contains(s, "/") {
				p, err := netip.ParsePrefix(s)
				if err != nil {
					return nil, fmt.Errorf("trusted proxy %q: not an address or network", s)
				}
				t.nets = append(t.nets, p.Masked())
				continue
			}
			a, err := netip.ParseAddr(s)
			if err != nil {
				return nil, fmt.Errorf("trusted proxy %q: not an address or network", s)
			}
			a = a.Unmap()
			t.nets = append(t.nets, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return t, nil
}

// Empty reports whether no proxy is trusted.
func (t *Trust) Empty() bool { return t == nil || len(t.nets) == 0 }

// String lists the trusted networks, for the log.
func (t *Trust) String() string {
	if t.Empty() {
		return ""
	}
	parts := make([]string, len(t.nets))
	for i, p := range t.nets {
		parts[i] = p.String()
	}
	return strings.Join(parts, ", ")
}

// Trusted reports whether an address is one of the trusted proxies.
func (t *Trust) Trusted(a netip.Addr) bool {
	if t == nil || !a.IsValid() {
		return false
	}
	a = a.Unmap()
	for _, p := range t.nets {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

type ctxKey struct{}

type info struct {
	https   bool
	trusted bool // the connection came from a trusted proxy
	// known: the proxy named the visitor (X-Forwarded-For or X-Real-IP), and
	// the two did not contradict each other. Only then is the address believed
	// for deciding who is on the home network.
	known bool
}

// HTTPS reports whether the visitor reached the server over HTTPS: directly,
// or through a trusted proxy that says so.
func HTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	i, _ := r.Context().Value(ctxKey{}).(info)
	return i.https
}

// Scheme is "https" or "http", as HTTPS reports.
func Scheme(r *http.Request) string {
	if HTTPS(r) {
		return "https"
	}
	return "http"
}

// Wrap applies the headers of trusted proxies to each request before h
// sees it. Requests from anyone else pass unchanged.
func (t *Trust) Wrap(h http.Handler) http.Handler {
	if t.Empty() {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, ok := addrOf(r.RemoteAddr)
		if !ok || !t.Trusted(peer) {
			h.ServeHTTP(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		client, named := t.client(r.Header, peer)
		if named && client != peer {
			r2.RemoteAddr = net.JoinHostPort(client.String(), "0")
		}
		known := named
		if real, ok := addrOf(strings.TrimSpace(r.Header.Get("X-Real-Ip"))); ok && len(r.Header.Values("X-Forwarded-For")) > 0 && real != client {
			known = false // the two headers name different visitors
		}
		if host := first(r.Header.Get("X-Forwarded-Host")); host != "" && validHost(host) {
			r2.Host = host
		}
		https := false
		switch strings.ToLower(first(r.Header.Get("X-Forwarded-Proto"))) {
		case "https", "wss":
			https = true
		case "":
			https = strings.EqualFold(r.Header.Get("X-Forwarded-Ssl"), "on")
		}
		r2 = r2.WithContext(context.WithValue(r2.Context(), ctxKey{}, info{https: https, trusted: true, known: known}))
		h.ServeHTTP(w, r2)
	})
}

// client walks X-Forwarded-For from the right (the hop nearest to us) past
// trusted proxies; the first address that is not one is the visitor. When
// every hop is trusted, the leftmost is. X-Real-IP is used when there is no
// X-Forwarded-For.
func (t *Trust) client(h http.Header, peer netip.Addr) (netip.Addr, bool) {
	var hops []string
	for _, v := range h.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	if len(hops) == 0 {
		if a, ok := addrOf(strings.TrimSpace(h.Get("X-Real-Ip"))); ok {
			return a, true
		}
		return peer, false
	}
	var last netip.Addr
	for i := len(hops) - 1; i >= 0; i-- {
		a, ok := addrOf(strings.TrimSpace(hops[i]))
		if !ok {
			// Garbage in the chain: stop at what we could read.
			break
		}
		last = a
		if !t.Trusted(a) {
			return a, true
		}
	}
	if last.IsValid() {
		return last, true
	}
	return peer, false
}

// addrOf reads "1.2.3.4", "1.2.3.4:567", "[::1]:80" or "::1".
func addrOf(s string) (netip.Addr, bool) {
	if s == "" {
		return netip.Addr{}, false
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.Addr().Unmap(), true
	}
	a, err := netip.ParseAddr(strings.Trim(s, "[]"))
	if err != nil {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

// first is a header's first comma-separated value: the one the visitor's
// side of the chain set.
func first(v string) string {
	v, _, _ = strings.Cut(v, ",")
	return strings.TrimSpace(v)
}

// validHost accepts a host name or address with an optional port, nothing
// that could smuggle a path or another header.
func validHost(h string) bool {
	if len(h) > 255 {
		return false
	}
	for _, c := range h {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.' || c == '-' || c == ':' || c == '[' || c == ']' || c == '_':
		default:
			return false
		}
	}
	return true
}

// Local reports whether the visitor is on the home network: their address,
// as Wrap has settled it, is a loopback or private one. A request that
// carries forwarding headers from a peer that is not a trusted proxy is not
// local, however private the peer looks: it is either a proxy the admin has
// not named (so the visitor's address is unknown) or someone claiming
// an address. Either way nothing is granted on its word.
func Local(r *http.Request) bool {
	a, ok := addrOf(r.RemoteAddr)
	if !ok || !(a.IsLoopback() || a.IsPrivate()) {
		return false
	}
	if i, _ := r.Context().Value(ctxKey{}).(info); i.trusted {
		return i.known
	}
	for _, h := range []string{"X-Forwarded-For", "X-Real-Ip", "Forwarded", "X-Forwarded-Host", "X-Forwarded-Proto"} {
		if r.Header.Get(h) != "" {
			return false
		}
	}
	return true
}

// Trusted reports whether a request came through a trusted proxy, whether
// or not the proxy named the visitor.
func Trusted(r *http.Request) bool {
	i, _ := r.Context().Value(ctxKey{}).(info)
	return i.trusted
}
