package httpapi

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

// prefixOf reads one prefix for a test.
func prefixOf(t *testing.T, raw string) netip.Prefix {
	t.Helper()
	prefix, err := netip.ParsePrefix(raw)
	if err != nil {
		t.Fatalf("ParsePrefix(%q): %v", raw, err)
	}
	return prefix
}

// TestTheClientIsThePeerWithoutATrustedProxy is §9.8: a forwarded header
// from an address that is not a configured proxy is not read at all, so the
// header a client writes on its own cannot choose its window.
func TestTheClientIsThePeerWithoutATrustedProxy(t *testing.T) {
	resolver := newIPResolver(nil)
	cases := []struct {
		name    string
		headers map[string]string
	}{
		{"no header", nil},
		{"a forwarded address", map[string]string{"X-Forwarded-For": "203.0.113.7"}},
		{"a real address", map[string]string{"X-Real-IP": "203.0.113.7"}},
		{"a chain", map[string]string{"X-Forwarded-For": "203.0.113.7, 10.0.0.1"}},
	}
	for _, testCase := range cases {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = "198.51.100.9:1234"
		for name, value := range testCase.headers {
			request.Header.Set(name, value)
		}
		if got := resolver.ip(request); got != "198.51.100.9" {
			t.Fatalf("%s: ip = %q, want the peer", testCase.name, got)
		}
	}
}

// TestTheClientIsTheFirstHopThatIsNotATrustedProxy is the chain of §9.8: the
// rightmost hop that is not a proxy is the client, and everything to its left
// was written by that client and is not believed.
func TestTheClientIsTheFirstHopThatIsNotATrustedProxy(t *testing.T) {
	trusted := []netip.Prefix{
		prefixOf(t, "10.0.0.0/8"),
		prefixOf(t, "192.0.2.0/24"),
		prefixOf(t, "::1/128"),
	}
	resolver := newIPResolver(trusted)
	cases := []struct {
		name      string
		peer      string
		forwarded []string
		real      string
		want      string
	}{
		{"one proxy", "10.0.0.1:443", []string{"203.0.113.7"}, "", "203.0.113.7"},
		{"two proxies", "10.0.0.1:443", []string{"203.0.113.7, 10.0.0.2"}, "", "203.0.113.7"},
		{"a forged hop before the proven one", "10.0.0.1:443", []string{"198.51.100.1, 203.0.113.7, 192.0.2.9"}, "", "203.0.113.7"},
		{"two headers", "10.0.0.1:443", []string{"198.51.100.1", "203.0.113.7, 10.0.0.2"}, "", "203.0.113.7"},
		{"a real address", "10.0.0.1:443", nil, "203.0.113.7", "203.0.113.7"},
		{"a real address beside a chain", "10.0.0.1:443", []string{"203.0.113.7"}, "198.51.100.9", "203.0.113.7"},
		{"nothing forwarded", "10.0.0.1:443", nil, "", "10.0.0.1"},
		{"a chain that cannot be followed", "10.0.0.1:443", []string{"not-an-address"}, "", "10.0.0.1"},
		{"an IPv4 address in an IPv6 form", "10.0.0.1:443", []string{"::ffff:203.0.113.7"}, "", "203.0.113.7"},
		{"an IPv6 client", "[::1]:443", []string{"2001:db8::1"}, "", "2001:db8::1"},
		{"an IPv6 proxy in brackets", "[10.0.0.1]:443", []string{"203.0.113.7"}, "", "203.0.113.7"},
		{"every hop is a proxy", "10.0.0.1:443", []string{"10.0.0.2, 192.0.2.9"}, "", "10.0.0.2"},
	}
	for _, testCase := range cases {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = testCase.peer
		for _, header := range testCase.forwarded {
			request.Header.Add("X-Forwarded-For", header)
		}
		if testCase.real != "" {
			request.Header.Set("X-Real-IP", testCase.real)
		}
		if got := resolver.ip(request); got != testCase.want {
			t.Fatalf("%s: ip = %q, want %q", testCase.name, got, testCase.want)
		}
	}
}

// TestAMappedRangeMatchesNothingHere is the boundary of the trusted list: the
// configuration writes a range that names IPv4 addresses in the IPv6 form as
// the four-byte range it is (§9.8), and an address is always read in four
// bytes, so a mapped range that reached this resolver anyway matches no
// address. Trusting no proxy is the safe answer, and the configuration
// refuses the form that would trust every address.
func TestAMappedRangeMatchesNothingHere(t *testing.T) {
	resolver := newIPResolver([]netip.Prefix{prefixOf(t, "::ffff:10.0.0.0/104")})
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "10.0.0.1:443"
	if got := resolver.ip(request); got != "10.0.0.1" {
		t.Fatalf("ip = %q, want the peer: a mapped range must not match", got)
	}
}

// TestThePeerWithoutAPortIsItsOwnKey is the fallback: a value that cannot be
// split into host and port is still an address, or is used as it is.
func TestThePeerWithoutAPortIsItsOwnKey(t *testing.T) {
	resolver := newIPResolver(nil)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "203.0.113.7"
	if got := resolver.ip(request); got != "203.0.113.7" {
		t.Fatalf("ip = %q, want the address without a port", got)
	}
	request.RemoteAddr = ""
	if got := resolver.ip(request); got != "unknown" {
		t.Fatalf("ip = %q, want unknown", got)
	}
	request.RemoteAddr = "unix-socket"
	if got := resolver.ip(request); got != "unix-socket" {
		t.Fatalf("ip = %q, want the peer as it is", got)
	}
}
