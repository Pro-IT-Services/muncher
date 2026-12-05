package notify

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// Outgoing connections go to addresses an admin typed in, so they are
// checked where it matters: when the socket is opened, against the address
// actually dialled. A name that resolves to a private address at that moment
// (DNS rebinding, or just a wrong record) is refused like a literal one.

// ErrBlockedAddress means the address is not one Muncher may connect to.
var ErrBlockedAddress = errors.New("this address is on a private or reserved network; allow the local network for this channel if the server is meant to be there")

// Prefixes that are never allowed, whatever the admin says: they are not a
// "local network" but the link-local range (cloud metadata services live
// there), multicast, and addresses that are not hosts at all.
var neverPrefixes = mustPrefixes(
	"0.0.0.0/8", "169.254.0.0/16", "224.0.0.0/4", "240.0.0.0/4",
	"fe80::/10", "ff00::/8", "fd00:ec2::/32", "100::/64", "2001:db8::/32",
	// Metadata and management services of other clouds: Azure WireServer,
	// Alibaba, Oracle. Some sit inside ranges the local network may use.
	"168.63.129.16/32", "100.100.100.200/32", "192.0.0.192/32",
)

// Prefixes refused unless the channel allows the local network.
var localPrefixes = mustPrefixes(
	"127.0.0.0/8", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10",
	"192.0.0.0/24", "198.18.0.0/15", "::1/128", "fc00::/7",
)

var (
	nat64      = netip.MustParsePrefix("64:ff9b::/96")
	nat64Local = netip.MustParsePrefix("64:ff9b:1::/48") // RFC 8215: the IPv4 address sits in bytes 6, 7, 9 and 10
)

// ErrCleartext means plain http was asked for somewhere other than the local network.
var ErrCleartext = errors.New("plain http is only allowed to an address on the local network, with the local network allowed for this channel; use https")

// refused reports whether err is one of the address refusals.
func refused(err error) bool {
	return errors.Is(err, ErrBlockedAddress) || errors.Is(err, ErrCleartext)
}

func isLocal(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || inAny(ip, localPrefixes)
}

func mustPrefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, s := range list {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

func inAny(ip netip.Addr, list []netip.Prefix) bool {
	for _, p := range list {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// CheckIP reports whether a connection to ip is allowed.
func CheckIP(ip netip.Addr, allowLocal bool) error {
	ip = ip.Unmap().WithZone("")
	// NAT64 and 6to4 addresses carry an IPv4 address: judge that one.
	if ip.Is6() {
		b := ip.As16()
		switch {
		case nat64Local.Contains(ip):
			return CheckIP(netip.AddrFrom4([4]byte{b[6], b[7], b[9], b[10]}), allowLocal)
		case nat64.Contains(ip):
			return CheckIP(netip.AddrFrom4([4]byte{b[12], b[13], b[14], b[15]}), allowLocal)
		case b[0] == 0x20 && b[1] == 0x02:
			return CheckIP(netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}), allowLocal)
		}
	}
	if ip.IsUnspecified() || ip.IsMulticast() || inAny(ip, neverPrefixes) {
		return ErrBlockedAddress
	}
	if !allowLocal && (ip.IsLoopback() || ip.IsPrivate() || inAny(ip, localPrefixes)) {
		return ErrBlockedAddress
	}
	return nil
}

// control is a net.Dialer hook: it sees the address about to be connected.
func control(allowLocal bool) func(network, address string, _ syscall.RawConn) error {
	return func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return ErrBlockedAddress
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return ErrBlockedAddress
		}
		return CheckIP(ip, allowLocal)
	}
}

// controlHTTP is control for plain http: only the local network, and only
// when the channel allows it. Tokens and keys are not sent in clear anywhere else.
func controlHTTP(allowLocal bool) func(network, address string, _ syscall.RawConn) error {
	base := control(allowLocal)
	return func(network, address string, c syscall.RawConn) error {
		if !allowLocal {
			return ErrCleartext
		}
		if err := base(network, address, c); err != nil {
			return err
		}
		host, _, _ := net.SplitHostPort(address)
		if ip, err := netip.ParseAddr(host); err != nil || !isLocal(ip) {
			return ErrCleartext
		}
		return nil
	}
}

// Dialer returns a dialer that refuses forbidden addresses.
func Dialer(allowLocal bool) *net.Dialer {
	return &net.Dialer{Timeout: 10 * time.Second, Control: control(allowLocal)}
}

// Reply sizes and times.
const (
	maxReply    = 64 << 10
	httpTimeout = 15 * time.Second
	maxRedirect = 3
)

// HTTPClient returns a client for one channel: http and https only, short
// timeouts, no proxy, connections checked as above, and redirects only to
// the same host (a stored token is never handed to another server).
func HTTPClient(allowLocal bool, tlsConf *tls.Config) *http.Client {
	return HTTPClientFor(allowLocal, tlsConf, httpTimeout)
}

// HTTPClientFor is HTTPClient with another limit on the time a request may
// take, headers and body together.
func HTTPClientFor(allowLocal bool, tlsConf *tls.Config, timeout time.Duration) *http.Client {
	mk := func(d *net.Dialer) *http.Transport {
		return &http.Transport{
			Proxy:                  nil,
			DialContext:            d.DialContext,
			TLSClientConfig:        tlsConf,
			TLSHandshakeTimeout:    10 * time.Second,
			ResponseHeaderTimeout:  timeout,
			MaxResponseHeaderBytes: 32 << 10,
			DisableKeepAlives:      true,
		}
	}
	plain := Dialer(allowLocal)
	plain.Control = controlHTTP(allowLocal)
	return &http.Client{
		Transport: schemeTransport{https: mk(Dialer(allowLocal)), http: mk(plain)},
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirect {
				return errors.New("too many redirects")
			}
			first := via[0].URL
			if req.URL.Host != first.Host {
				return errors.New("the address redirects to another host")
			}
			if first.Scheme == "https" && req.URL.Scheme != "https" {
				return errors.New("the address redirects from https to http")
			}
			return nil
		},
	}
}

// schemeTransport sends http over a dialer that accepts only the local network.
type schemeTransport struct{ https, http *http.Transport }

func (t schemeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme == "http" {
		return t.http.RoundTrip(r)
	}
	return t.https.RoundTrip(r)
}

// CheckURL validates an address for a channel: https (http only to the
// local network, when allowLocal is set), a host, no credentials, query or
// fragment. It returns the address without a trailing slash.
func CheckURL(raw string, allowLocal bool) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", errors.New("the address must be an http:// or https:// URL")
	}
	if u.User != nil {
		return "", errors.New("put credentials in the token field, not in the address")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("the address must not have a query or fragment")
	}
	if u.Scheme == "http" {
		if !allowLocal {
			return "", ErrCleartext
		}
		if err := localHost(u.Hostname()); err != nil {
			return "", err
		}
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

// localHost checks that a host (an address, or a name that resolves) is on the local network.
func localHost(host string) error {
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(found) == 0 {
			return errors.New("the address could not be looked up; plain http needs a name that resolves to the local network")
		}
		ips = found
	}
	for _, ip := range ips {
		if CheckIP(ip, true) != nil || !isLocal(ip) {
			return ErrCleartext
		}
	}
	return nil
}

// plainError strips the address (and with it any token in it) from a
// transport error.
func plainError(err error) error {
	if errors.Is(err, ErrBlockedAddress) {
		return ErrBlockedAddress
	}
	if errors.Is(err, ErrCleartext) {
		return ErrCleartext
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return fmt.Errorf("%s: %w", op.Op, op.Err)
	}
	return err
}
