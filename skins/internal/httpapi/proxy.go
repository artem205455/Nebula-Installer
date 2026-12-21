package httpapi

// The address a rate limit is counted against, behind the reverse proxy that
// publishes the API (docs/CONTRACT-SKINS.md §5 and §9.8).
//
// RemoteAddr is the peer of the TCP connection. Behind a proxy that is the
// proxy itself, so every client would share one window unless a forwarded
// address were believed — and a forwarded address is believed only from a peer
// on the trusted list. A client is not on that list, so the header it forged
// is never read, which is what stops a caller from choosing the window it is
// counted in.

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ipResolver turns one request into the address its rate limit belongs to.
type ipResolver struct {
	trusted []netip.Prefix
}

// newIPResolver builds one resolver. An empty list trusts no proxy, so every
// request is counted by the peer it came from.
func newIPResolver(trusted []netip.Prefix) *ipResolver {
	copied := make([]netip.Prefix, 0, len(trusted))
	for _, prefix := range trusted {
		copied = append(copied, prefix.Masked())
	}
	return &ipResolver{trusted: copied}
}

// ip resolves the address of one request.
//
// The chain is followed from the closest hop to the client, and the first hop
// that is not a trusted proxy is the answer: everything to its left was
// written by the client and is not believed.
func (r *ipResolver) ip(request *http.Request) string {
	peer := hostOf(request.RemoteAddr)
	if peer == "" {
		return "unknown"
	}
	address, err := netip.ParseAddr(peer)
	if err != nil {
		// A peer that is not an address cannot be a trusted proxy, so its
		// headers are not read and its own value is the key.
		return peer
	}
	address = address.Unmap()
	if !r.trusts(address) {
		return address.String()
	}

	current := address
	hops := r.forwarded(request)
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(hops[i])
		if err != nil {
			// The chain cannot be followed: the closest hop that was
			// proven, which is a trusted proxy, is the key. A broken
			// chain is counted against the proxy rather than against a
			// value nobody proved.
			return current.String()
		}
		hop = hop.Unmap()
		if r.trusts(hop) {
			current = hop
			continue
		}
		return hop.String()
	}
	// Every hop that was sent is a trusted proxy, so the leftmost is the
	// furthest the chain was proven.
	return current.String()
}

// forwarded is the chain a trusted proxy sent, in the order it was written:
// the client's own claim first, the proxy's hop last.
func (r *ipResolver) forwarded(request *http.Request) []string {
	var hops []string
	for _, header := range request.Header.Values("X-Forwarded-For") {
		for _, entry := range strings.Split(header, ",") {
			entry = strings.TrimSpace(entry)
			if entry != "" {
				hops = append(hops, entry)
			}
		}
	}
	if len(hops) == 0 {
		if real := strings.TrimSpace(request.Header.Get("X-Real-IP")); real != "" {
			hops = append(hops, real)
		}
	}
	return hops
}

// trusts reports whether an address is one of the configured proxies.
func (r *ipResolver) trusts(address netip.Addr) bool {
	for _, prefix := range r.trusted {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

// hostOf is the host part of an address with a port, or the address itself
// when it has no port.
func hostOf(address string) string {
	address = strings.TrimSpace(address)
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return strings.Trim(address, "[]")
	}
	return strings.Trim(host, "[]")
}
