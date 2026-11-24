package netroute

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
)

func TestParseProxyServer(t *testing.T) {
	cases := []struct {
		value  string
		scheme string
		want   string
	}{
		{"proxy.example:8080", "https", "https://proxy.example:8080"},
		{"http=proxy.example:3128;https=proxy.example:8443", "https", "https://proxy.example:8443"},
		{"http=proxy.example:3128;https=proxy.example:8443", "http", "http://proxy.example:3128"},
		{"  proxy.example:8080  ", "https", "https://proxy.example:8080"},
		{"", "https", ""},
		{"socks=proxy.example:1080", "https", ""},
	}
	for _, c := range cases {
		if got := parseProxyServer(c.value, c.scheme); got != c.want {
			t.Errorf("parseProxyServer(%q, %q) = %q, want %q", c.value, c.scheme, got, c.want)
		}
	}
}

func TestBypassProxy(t *testing.T) {
	cases := []struct {
		host     string
		override string
		want     bool
	}{
		{"installer.nebula.xyz.ci", "", false},
		{"installer.nebula.xyz.ci", "*.ci", true},
		{"installer.nebula.xyz.ci", "*.xyz.ci", true},
		{"installer.nebula.xyz.ci", "*.local", false},
		{"intranet", "<local>", true},
		{"installer.nebula.xyz.ci", "<local>", false},
		{"installer.nebula.xyz.ci", "example.com;installer.nebula.xyz.ci", true},
	}
	for _, c := range cases {
		if got := bypassProxy(c.host, c.override); got != c.want {
			t.Errorf("bypassProxy(%q, %q) = %t, want %t", c.host, c.override, got, c.want)
		}
	}
}

// TestExplainNamesTheRoute is the diagnostics the installer shows when it
// cannot reach the server: the address it resolved and the reason each address
// was refused, so a stale record or a missing proxy is visible.
func TestExplainNamesTheRoute(t *testing.T) {
	// A port nobody listens on: the probe must report a refusal, not silence.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	report := Explain(context.Background(), "https://"+addr+"/launcher/stable/launcher-manifest.json",
		&net.OpError{Op: "dial", Net: "tcp", Err: errRefused{}})

	for _, want := range []string{"network route:", "target", "proxy", "resolve 127.0.0.1", "dial", "cause"} {
		if !strings.Contains(report, want) {
			t.Errorf("the report does not mention %q:\n%s", want, report)
		}
	}
}

func TestExplainSurvivesAnUnparsableURL(t *testing.T) {
	if got := Explain(context.Background(), "not a url", nil); !strings.Contains(got, "network route:") {
		t.Fatalf("Explain() = %q", got)
	}
}

// errRefused is a refusal, without depending on a platform's error value.
type errRefused struct{}

func (errRefused) Error() string { return "connection refused" }

// TestTransportKeepsTLSStrict is the constraint that must not be traded away
// for a diagnostic: the transport has no TLS relaxation at all.
func TestTransportKeepsTLSStrict(t *testing.T) {
	transport := Transport()
	if transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("the transport disables certificate verification")
	}
	if transport.Proxy == nil {
		t.Fatal("the transport has no proxy function")
	}
	req, err := http.NewRequest(http.MethodGet, "https://installer.nebula.xyz.ci/launcher/stable/launcher-manifest.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transport.Proxy(req); err != nil {
		// A PAC error is a real answer, not a failure of this test.
		var pac *PACError
		if !asPAC(err, &pac) {
			t.Fatalf("the proxy decision failed: %v", err)
		}
	}
}

func asPAC(err error, target **PACError) bool {
	pac, ok := err.(*PACError)
	if ok {
		*target = pac
	}
	return ok
}
