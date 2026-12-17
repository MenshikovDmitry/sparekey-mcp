// Package clientip finds the real client address behind trusted reverse
// proxies (SPAREKEY_TRUSTED_PROXIES).
package clientip

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// Trusted is the set of proxy addresses whose X-Forwarded-For is believed.
// Empty means no proxy is trusted and RemoteAddr is the client.
type Trusted []netip.Prefix

// Parse reads a comma or space separated list of CIDRs or single IPs.
func Parse(s string) (Trusted, error) {
	var t Trusted
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
		if p, err := netip.ParsePrefix(f); err == nil {
			t = append(t, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil {
			return nil, fmt.Errorf("SPAREKEY_TRUSTED_PROXIES: %q is not an IP address or CIDR", f)
		}
		a = a.Unmap()
		t = append(t, netip.PrefixFrom(a, a.BitLen()))
	}
	return t, nil
}

func (t Trusted) has(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range t {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func remote(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Client returns the client's address. X-Forwarded-For is read only when
// the connection comes from a trusted proxy, and then from the right: the
// first address that is not itself a trusted proxy is the client, since
// everything left of it could have been sent by the client.
func (t Trusted) Client(r *http.Request) string {
	host := remote(r)
	a, err := netip.ParseAddr(host)
	if err != nil || !t.has(a) {
		return host
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		for _, h := range strings.Split(v, ",") {
			if h = strings.TrimSpace(h); h != "" {
				hops = append(hops, h)
			}
		}
	}
	for i := len(hops) - 1; i >= 0; i-- {
		x, err := netip.ParseAddr(hops[i])
		if err != nil {
			return host // garbled header: fall back to the proxy itself
		}
		if !t.has(x) {
			return x.Unmap().String()
		}
	}
	return host
}
