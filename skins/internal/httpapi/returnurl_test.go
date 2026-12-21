package httpapi

import (
	"testing"
)

// TestValidReturnURLAcceptsTheLauncher is the callback of §6.2: a loopback
// address with a port, a path and, when the launcher adds one, a query.
func TestValidReturnURLAcceptsTheLauncher(t *testing.T) {
	for _, raw := range []string{
		"http://localhost:51234/nebula",
		"http://localhost:1/",
		"https://localhost:443/nebula",
		"http://localhost:51234",
		"http://localhost:51234/a/b?code=1",
		"http://127.0.0.1:51234/nebula",
		"http://127.0.0.5:8080/callback",
		"http://[::1]:51234/nebula",
		"  http://127.0.0.1:51234/nebula  ",
	} {
		got, ok := validReturnURL(raw)
		if !ok {
			t.Fatalf("%q must be accepted", raw)
		}
		if got == "" {
			t.Fatalf("validReturnURL(%q) answered nothing", raw)
		}
	}
}

// TestValidReturnURLRefusesAnotherHost is the rule that matters: a linking
// code must not be able to send a person to a machine of an attacker's.
func TestValidReturnURLRefusesAnotherHost(t *testing.T) {
	for _, raw := range []string{
		"http://example.com:51234/nebula",
		// Even this product's own API address is not a callback: the
		// launcher's listener is on the loopback and nowhere else.
		"https://installer.nebula.xyz.ci:39079/api/skins/",
		"http://localhost.evil.example:51234/",
		"http://10.0.0.1:51234/nebula",
		"http://192.168.1.2:51234/nebula",
		"http://8.8.8.8:53/nebula",
		"http://169.254.169.254:80/",
		"https://[2001:db8::1]:443/nebula",
		"ftp://localhost:51234/nebula",
		"file:///etc/passwd",
		"//localhost:51234/nebula",
		"localhost:51234/nebula",
		"",
		"not a url at all",
	} {
		if got, ok := validReturnURL(raw); ok {
			t.Fatalf("%q must be refused, and it was read as %q", raw, got)
		}
	}
}

// TestValidReturnURLRefusesAnAmbiguousAddress is the rest of §9.1: a port the
// launcher cannot listen on, a credential in the address, a fragment and a
// path that climbs out of the callback.
func TestValidReturnURLRefusesAnAmbiguousAddress(t *testing.T) {
	for _, raw := range []string{
		"http://user:pass@localhost:51234/nebula",
		"http://localhost/nebula",
		"http://localhost:0/nebula",
		"http://localhost:65536/nebula",
		"http://localhost:-1/nebula",
		"http://localhost:+80/nebula",
		"http://localhost: 80/nebula",
		"http://localhost:51234/../etc/passwd",
		"http://localhost:51234/%2e%2e/etc/passwd",
		"http://localhost:51234//evil.example",
		"http://localhost:51234/a\\b",
		"http://localhost:51234/nebula#fragment",
		"http://[::1]/nebula",
		"http://[::1]:51234/../x",
	} {
		if got, ok := validReturnURL(raw); ok {
			t.Fatalf("%q must be refused, and it was read as %q", raw, got)
		}
	}
}

// TestValidReturnURLRefusesALongAddress is the column of §3: a VARCHAR(255).
func TestValidReturnURLRefusesALongAddress(t *testing.T) {
	long := "http://localhost:51234/" + longPath(240)
	if len(long) <= maxReturnURL {
		t.Fatalf("the address is only %d characters, so it does not test the limit", len(long))
	}
	if _, ok := validReturnURL(long); ok {
		t.Fatal("an address longer than 255 characters must be refused")
	}
}

// longPath is a path of the given length for a test.
func longPath(length int) string {
	path := make([]byte, 0, length)
	for len(path) < length {
		path = append(path, 'a')
	}
	return string(path)
}
