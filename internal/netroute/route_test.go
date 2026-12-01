package netroute

// The route a player chose, as a real HTTP request takes it: the transport of
// Tor mode really goes through the SOCKS5 proxy, auto really falls back only
// when the proxy is not running, and a route change reaches the transport the
// downloader and the installer already use. Every server here is local, so the
// checks need no Tor and no network.

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nebula-client/installer/internal/netproxy"
)

func TestTheRouteIsReadFromTheEnvironment(t *testing.T) {
	env := map[string]string{}
	getenv := func(key string) string { return env[key] }

	rule, err := FromEnv(getenv)
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if rule.Mode() != netproxy.ModeDirect {
		t.Fatalf("an unset mode is %q, want direct", rule.Mode())
	}
	if rule.dialer != nil {
		t.Fatal("a direct route carries a dialer of its own")
	}

	env[netproxy.EnvMode] = " TOR "
	env[netproxy.EnvAddress] = "127.0.0.1:19050"
	rule, err = FromEnv(getenv)
	if err != nil {
		t.Fatalf("FromEnv: %v", err)
	}
	if rule.Mode() != netproxy.ModeTor {
		t.Fatalf("the mode is %q, want tor", rule.Mode())
	}
	if rule.dialer == nil {
		t.Fatal("a tor route has no dialer")
	}

	// A mode nobody implemented stops the start: a typo in a service file must
	// be visible before a package is fetched over the route it did not choose.
	env[netproxy.EnvMode] = "onion"
	if _, err := FromEnv(getenv); err == nil {
		t.Fatal("an unknown mode was accepted")
	}
}

func TestTheDirectRouteKeepsTheBrowsersProxyAndTorDoesNot(t *testing.T) {
	direct := DirectRule()
	if direct.Transport().Proxy == nil {
		t.Fatal("the direct route ignores the browser's proxy")
	}

	tor, err := NewRule(netproxy.Config{Mode: netproxy.ModeTor, Address: netproxy.DefaultAddress})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	transport := tor.Transport()
	if transport.Proxy != nil {
		t.Fatal("a tunnelled route hands the request to a second proxy")
	}
	if transport.DialContext == nil {
		t.Fatal("a tunnelled route does not dial through the proxy")
	}
	// The constraint that must not be traded away for a tunnel: the server at
	// the other end is still the one whose certificate is checked.
	if transport.TLSClientConfig != nil && transport.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("a tunnelled route stops verifying certificates")
	}
}

// socksTunnel is a SOCKS5 proxy that answers one CONNECT per connection and
// copies bytes both ways, so a whole HTTP request can be made through it. It
// records the name the client asked for, which is what remote DNS means.
type socksTunnel struct {
	address string
	asked   chan string
	opened  atomic.Int32
}

func newSocksTunnel(t *testing.T, refuse byte) *socksTunnel {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	tunnel := &socksTunnel{address: listener.Addr().String(), asked: make(chan string, 16)}
	go tunnel.serve(listener, refuse)
	return tunnel
}

func (s *socksTunnel) serve(listener net.Listener, refuse byte) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		s.opened.Add(1)
		go s.handle(conn, refuse)
	}
}

func (s *socksTunnel) handle(conn net.Conn, refuse byte) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	reader := bufio.NewReader(conn)

	greeting := make([]byte, 3)
	if _, err := io.ReadFull(reader, greeting); err != nil {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	head := make([]byte, 5)
	if _, err := io.ReadFull(reader, head); err != nil {
		return
	}
	var name string
	switch head[3] {
	case 0x01:
		ip := make([]byte, 4)
		if _, err := io.ReadFull(reader, ip); err != nil {
			return
		}
		name = net.IP(ip).String()
	case 0x03:
		length := make([]byte, 1)
		if _, err := io.ReadFull(reader, length); err != nil {
			return
		}
		label := make([]byte, int(length[0]))
		if _, err := io.ReadFull(reader, label); err != nil {
			return
		}
		name = string(label)
	default:
		return
	}
	port := make([]byte, 2)
	if _, err := io.ReadFull(reader, port); err != nil {
		return
	}
	s.asked <- name

	if refuse != 0x00 {
		_, _ = conn.Write([]byte{0x05, refuse, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	number := int(port[0])<<8 | int(port[1])
	target, err := net.DialTimeout("tcp", net.JoinHostPort(name, strconv.Itoa(number)), 5*time.Second)
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x04, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer target.Close()
	if _, err := conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})

	go func() {
		_, _ = io.Copy(target, reader)
		_ = target.(*net.TCPConn).CloseWrite()
	}()
	_, _ = io.Copy(conn, target)
}

// server serves one short body, and the URL the route is asked for names it by
// a name rather than an address, so the proxy is the one that resolves it.
func server(t *testing.T) string {
	t.Helper()
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "nebula")
	}))
	t.Cleanup(httpServer.Close)
	parsed, err := url.Parse(httpServer.URL)
	if err != nil {
		t.Fatalf("parse the test server's URL: %v", err)
	}
	return "http://localhost:" + parsed.Port() + "/launcher/stable/launcher-manifest.json"
}

// fetch runs one request through a route and returns the body.
func fetch(t *testing.T, rule *Rule, target string) (string, error) {
	t.Helper()
	response, err := rule.Client(5 * time.Second).Get(target)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1024))
	return string(body), err
}

// TestTheDiagnosticsNameTheMode is what a player reads when a request fails: the
// mode they chose, not the browser's proxy they did not choose. The target is a
// closed loopback port, so the report is built without asking the network.
func TestTheDiagnosticsNameTheMode(t *testing.T) {
	t.Cleanup(func() { SetRule(DirectRule()) })
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	target := "https://" + closed.Addr().String() + "/launcher/stable/launcher-manifest.json"
	_ = closed.Close()

	tor, err := NewRule(netproxy.Config{Mode: netproxy.ModeTor, Address: netproxy.DefaultAddress})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	SetRule(tor)
	report := Explain(context.Background(), target, nil)
	if !strings.Contains(report, "tor:") {
		t.Fatalf("the report does not name the mode:\n%s", report)
	}
	// The report is a diagnostic, and a diagnosis that hides the only setting
	// the player changed is not one.
	SetRule(DirectRule())
	if direct := Explain(context.Background(), target, nil); strings.Contains(direct, "tor:") {
		t.Fatalf("a direct route is reported as tor:\n%s", direct)
	}
}

func TestTheTorRouteReallyGoesThroughTheProxy(t *testing.T) {
	target := server(t)
	tunnel := newSocksTunnel(t, 0x00)
	rule, err := NewRule(netproxy.Config{Mode: netproxy.ModeTor, Address: tunnel.address, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}

	body, err := fetch(t, rule, target)
	if err != nil {
		t.Fatalf("the request did not go through the proxy: %v", err)
	}
	if body != "nebula" {
		t.Fatalf("the body is %q", body)
	}
	if got := tunnel.opened.Load(); got == 0 {
		t.Fatal("the proxy was never used")
	}
	// The proxy was asked for the name, so no DNS query for it left this
	// machine.
	select {
	case name := <-tunnel.asked:
		if name != "localhost" {
			t.Fatalf("the proxy was asked for %q, want localhost", name)
		}
	default:
		t.Fatal("the proxy was never asked for a name")
	}
}

func TestARefusingProxyIsAnErrorAndNeverADirectRequest(t *testing.T) {
	tunnel := newSocksTunnel(t, 0x05)
	rule, err := NewRule(netproxy.Config{Mode: netproxy.ModeAuto, Address: tunnel.address, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	target := server(t)
	body, err := fetch(t, rule, target)
	if err == nil {
		t.Fatalf("a refusing proxy let the request through directly: %q", body)
	}
}

func TestAutoFallsBackOnlyWhenTheProxyIsNotRunning(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := closed.Addr().String()
	_ = closed.Close()

	rule, err := NewRule(netproxy.Config{Mode: netproxy.ModeAuto, Address: address, Timeout: time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	target := server(t)
	body, err := fetch(t, rule, target)
	if err != nil {
		t.Fatalf("auto did not fall back to a direct request: %v", err)
	}
	if body != "nebula" {
		t.Fatalf("the body is %q", body)
	}
}

// TestChangingTheModeChangesTheRequest is the whole point of the rule: the
// transport the downloader and the installer already ask for follows the mode
// that is in force now, so a mode chosen at startup is the mode of every later
// request instead of a label in a window.
func TestChangingTheModeChangesTheRequest(t *testing.T) {
	t.Cleanup(func() { SetRule(DirectRule()) })

	target := server(t)
	tunnel := newSocksTunnel(t, 0x00)
	rule, err := NewRule(netproxy.Config{Mode: netproxy.ModeTor, Address: tunnel.address, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	SetRule(rule)

	response, err := (&http.Client{Transport: Transport()}).Get(target)
	if err != nil {
		t.Fatalf("the shared transport did not follow the route: %v", err)
	}
	defer response.Body.Close()
	if _, err := io.ReadAll(io.LimitReader(response.Body, 1024)); err != nil {
		t.Fatalf("read the body: %v", err)
	}
	if tunnel.opened.Load() == 0 {
		t.Fatal("the shared transport did not use the proxy of the route")
	}

	SetRule(nil)
	if Current().Mode() != netproxy.ModeDirect {
		t.Fatalf("a nil rule is %q, want direct", Current().Mode())
	}
}
