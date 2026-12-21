package netroute

// The route a player chose, at the one place every request of the installer
// passes: the transport the downloader, the update check and the distribution
// server already ask for. The checks dial that transport's own DialContext against
// a SOCKS5 proxy this file starts, so they prove the request really takes the
// tunnel — with the name resolved by the proxy — without an upstream server and
// without a certificate a test cannot hold.

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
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
	if direct.Transport().DialContext != nil {
		t.Fatal("the direct route replaces the platform's own dial")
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

// socksProxy is a SOCKS5 proxy: one greeting, one CONNECT, and the name it was
// asked for. It records the names so a check can prove that the name travelled
// to the proxy rather than being resolved on this machine, which is what remote
// DNS means.
type socksProxy struct {
	address string
	asked   chan string
	opened  atomic.Int32
}

func newSocksProxy(t *testing.T, refuse byte) *socksProxy {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	proxy := &socksProxy{address: listener.Addr().String(), asked: make(chan string, 16)}
	go proxy.serve(listener, refuse)
	return proxy
}

func (s *socksProxy) serve(listener net.Listener, refuse byte) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		s.opened.Add(1)
		go s.handle(conn, refuse)
	}
}

func (s *socksProxy) handle(conn net.Conn, refuse byte) {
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
	if head[3] != 0x03 {
		// Only the name form is answered: a route that resolved the name here
		// would send an address, and this check is about a name that travels.
		return
	}
	// The name's length is head[4]: the CONNECT request is
	// 05 01 00 03 <length> <name…> <port>, so reading one more byte here
	// took the first character of the name and blocked on the rest.
	label := make([]byte, int(head[4]))
	if _, err := io.ReadFull(reader, label); err != nil {
		return
	}
	if _, err := io.ReadFull(reader, make([]byte, 2)); err != nil {
		return
	}
	s.asked <- string(label)
	reply := byte(0x00)
	if refuse != 0x00 {
		reply = refuse
	}
	_, _ = conn.Write([]byte{0x05, reply, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
}

// dial is one request's own first step: the transport's dial of one address.
func dial(rule *Rule, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return rule.Transport().DialContext(ctx, "tcp", address)
}

func TestTheTorRouteDialsThroughTheProxy(t *testing.T) {
	proxy := newSocksProxy(t, 0x00)
	rule, err := NewRule(netproxy.Config{
		Mode: netproxy.ModeTor, Address: proxy.address, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}

	conn, err := dial(rule, "nebula.xyz.ci:443")
	if err != nil {
		t.Fatalf("the dial did not go through the proxy: %v", err)
	}
	_ = conn.Close()
	if proxy.opened.Load() == 0 {
		t.Fatal("the proxy was never used")
	}
	select {
	case name := <-proxy.asked:
		if name != "nebula.xyz.ci" {
			t.Fatalf("the proxy was asked for %q, want nebula.xyz.ci", name)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the proxy was never asked for a name")
	}
}

func TestARefusingProxyIsAnErrorAndNeverADirectRequest(t *testing.T) {
	proxy := newSocksProxy(t, 0x05)
	rule, err := NewRule(netproxy.Config{
		Mode: netproxy.ModeAuto, Address: proxy.address, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	if _, err := dial(rule, "nebula.xyz.ci:443"); !errors.Is(err, netproxy.ErrRefused) {
		t.Fatalf("a refused connection = %v, want ErrRefused", err)
	}
}

func TestAutoFallsBackOnlyWhenTheProxyIsNotRunning(t *testing.T) {
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := closed.Addr().String()
	_ = closed.Close()

	direct := directListener(t)
	rule, err := NewRule(netproxy.Config{
		Mode: netproxy.ModeAuto, Address: address, Timeout: time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	conn, err := dial(rule, direct.address)
	if err != nil {
		t.Fatalf("auto did not fall back to a direct connection: %v", err)
	}
	_ = conn.Close()
	<-direct.accepted

	// The same unreachable proxy with tor is an error: tor means tor.
	strict, err := NewRule(netproxy.Config{
		Mode: netproxy.ModeTor, Address: address, Timeout: time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	if _, err := dial(strict, direct.address); err == nil {
		t.Fatal("tor fell back to a direct connection")
	}
}

// directListener accepts one connection and holds it, so a direct route can be
// seen without a server that speaks a protocol.
type oneListener struct {
	address  string
	accepted chan struct{}
}

func directListener(t *testing.T) *oneListener {
	t.Helper()
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })
	one := &oneListener{address: server.Addr().String(), accepted: make(chan struct{}, 1)}
	go func() {
		conn, err := server.Accept()
		if err != nil {
			return
		}
		one.accepted <- struct{}{}
		_ = conn.Close()
	}()
	return one
}

// TestChangingTheModeChangesTheRequest is the whole point of the rule: the
// transport the downloader and the installer already ask for follows the mode in
// force now, so a mode chosen at startup is the mode of every later request
// instead of a label in a window.
func TestChangingTheModeChangesTheRequest(t *testing.T) {
	t.Cleanup(func() { SetRule(DirectRule()) })
	if Current().Mode() != netproxy.ModeDirect {
		t.Fatalf("an unset rule is %q, want direct", Current().Mode())
	}
	if Transport().DialContext != nil {
		t.Fatal("a direct route replaces the platform's own dial")
	}

	proxy := newSocksProxy(t, 0x00)
	rule, err := NewRule(netproxy.Config{
		Mode: netproxy.ModeTor, Address: proxy.address, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	SetRule(rule)
	if Current().Mode() != netproxy.ModeTor {
		t.Fatalf("the rule in force is %q, want tor", Current().Mode())
	}

	conn, err := dial(Current(), "nebula.xyz.ci:443")
	if err != nil {
		t.Fatalf("the shared transport did not follow the route: %v", err)
	}
	_ = conn.Close()
	if proxy.opened.Load() == 0 {
		t.Fatal("the shared transport did not use the proxy of the route")
	}

	SetRule(nil)
	if Current().Mode() != netproxy.ModeDirect || Transport().DialContext != nil {
		t.Fatal("a nil rule did not put the direct route back")
	}
}

// TestTheDiagnosticsNameTheMode is what a player reads when a request fails: the
// mode they chose, and not only the browser's proxy they did not choose. The
// target is a closed loopback port, so the report is built without the network.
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
	SetRule(DirectRule())
	if direct := Explain(context.Background(), target, nil); strings.Contains(direct, "tor:") {
		t.Fatalf("a direct route is reported as tor:\n%s", direct)
	}
}
