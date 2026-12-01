package netroute

// The route a player chose, as a real HTTP request takes it: the transport of
// Tor mode really goes through the SOCKS5 proxy, auto really falls back only
// when the proxy is not running, and a route change reaches the transport the
// downloader and the installer already use. Every server here is local, and the
// proxy answers the request itself, so nothing depends on an upstream
// connection or on a name that resolves twice.

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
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

// socksProxy is a SOCKS5 proxy that answers the CONNECT and then the one HTTP
// request itself. It records the name it was asked for, which is what remote DNS
// means, and it needs no upstream server: the answer a test reads is written
// here, so a test never depends on an address a container may resolve
// differently.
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
		return
	}
	length := make([]byte, 1)
	if _, err := io.ReadFull(reader, length); err != nil {
		return
	}
	label := make([]byte, int(length[0]))
	if _, err := io.ReadFull(reader, label); err != nil {
		return
	}
	port := make([]byte, 2)
	if _, err := io.ReadFull(reader, port); err != nil {
		return
	}
	s.asked <- string(label)
	if refuse != 0x00 {
		_, _ = conn.Write([]byte{0x05, refuse, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}

	// The request's head, and none of its body: every request this test makes
	// is a GET.
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	const body = "nebula"
	// The answer names the port that was asked for, so a test can see that the
	// tunnel carried the request that was made.
	asked := strconv.Itoa(int(port[0])<<8 | int(port[1]))
	answer := fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n"+
		"X-Proxy-Resolved: %s\r\n\r\n%s", len(body), asked, body)
	_, _ = conn.Write([]byte(answer))
}

// oneShotServer answers exactly one HTTP request, for the route that has no
// proxy: it is the direct connection auto falls back to.
func oneShotServer(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		reader := bufio.NewReader(conn)
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			if line == "\r\n" || line == "\n" {
				break
			}
		}
		const body = "nebula"
		_, _ = conn.Write([]byte(fmt.Sprintf(
			"HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
			len(body), body)))
	}()
	return listener.Addr().String()
}

// fetch runs one request through a route and returns its body.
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

func TestTheTorRouteReallyGoesThroughTheProxy(t *testing.T) {
	proxy := newSocksProxy(t, 0x00)
	rule, err := NewRule(netproxy.Config{
		Mode: netproxy.ModeTor, Address: proxy.address, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}

	body, err := fetch(t, rule, "http://localhost:4444/launcher/stable/launcher-manifest.json")
	if err != nil {
		t.Fatalf("the request did not go through the proxy: %v", err)
	}
	if body != "nebula" {
		t.Fatalf("the body is %q", body)
	}
	if proxy.opened.Load() == 0 {
		t.Fatal("the proxy was never used")
	}
	select {
	case name := <-proxy.asked:
		// The proxy was asked for the name, so no DNS query for it left this
		// machine.
		if name != "localhost" {
			t.Fatalf("the proxy was asked for %q, want localhost", name)
		}
	default:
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
	body, err := fetch(t, rule, "http://localhost:4444/launcher/stable/launcher-manifest.json")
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

	rule, err := NewRule(netproxy.Config{
		Mode: netproxy.ModeAuto, Address: address, Timeout: time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	direct := oneShotServer(t)
	body, err := fetch(t, rule, "http://"+direct+"/launcher/stable/launcher-manifest.json")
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

	proxy := newSocksProxy(t, 0x00)
	rule, err := NewRule(netproxy.Config{
		Mode: netproxy.ModeTor, Address: proxy.address, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("NewRule: %v", err)
	}
	SetRule(rule)

	client := &http.Client{Transport: Transport(), Timeout: 5 * time.Second}
	response, err := client.Get("http://localhost:4444/launcher/stable/launcher-manifest.json")
	if err != nil {
		t.Fatalf("the shared transport did not follow the route: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1024))
	if err != nil {
		t.Fatalf("read the body: %v", err)
	}
	if string(body) != "nebula" {
		t.Fatalf("the body is %q", body)
	}
	if proxy.opened.Load() == 0 {
		t.Fatal("the shared transport did not use the proxy of the route")
	}

	SetRule(nil)
	if Current().Mode() != netproxy.ModeDirect {
		t.Fatalf("a nil rule is %q, want direct", Current().Mode())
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
