package netproxy

// The network rule: the three modes, the hosts that never go through the
// proxy, the SOCKS5 handshake and the fallback auto makes. Nothing here needs
// Tor or a network, so these checks run everywhere the module is built.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func TestOnlyThreeModesAreRead(t *testing.T) {
	for _, value := range []string{"", "direct", "TOR", " auto "} {
		if _, err := Normalise(value); err != nil {
			t.Fatalf("%q was refused: %v", value, err)
		}
	}
	if mode, _ := Normalise(""); mode != ModeDirect {
		t.Fatalf("an empty mode is %q, want direct", mode)
	}
	for _, value := range []string{"onion", "socks", "tr"} {
		if _, err := Normalise(value); err == nil {
			t.Fatalf("%q was accepted", value)
		}
	}
}

func TestMicrosoftAndMinecraftNeverGoThroughTheProxy(t *testing.T) {
	direct := []string{
		"login.microsoftonline.com:443",
		"login.live.com:443",
		"xsts.auth.xboxlive.com:443",
		"piston-meta.mojang.com:443",
		"libraries.minecraft.net:443",
	}
	for _, address := range direct {
		if !bypassed(address) {
			t.Fatalf("%q would go through the proxy", address)
		}
	}
	for _, address := range []string{"nebula.xyz.ci:443", "installer.nebula.xyz.ci:39079"} {
		if bypassed(address) {
			t.Fatalf("%q would go directly", address)
		}
	}
}

// fakeProxy answers one SOCKS5 greeting and one CONNECT with a refusal the test
// chooses, and records the name it was asked for.
func fakeProxy(t *testing.T, reply, reserved byte) (string, *bytes.Buffer) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	asked := &bytes.Buffer{}
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		reader := bufio.NewReader(conn)
		greeting := make([]byte, 3)
		if _, err := io.ReadFull(reader, greeting); err != nil {
			return
		}
		_, _ = conn.Write([]byte{0x05, 0x00})
		head := make([]byte, 5)
		if _, err := io.ReadFull(reader, head); err != nil {
			return
		}
		name := make([]byte, int(head[4]))
		if _, err := io.ReadFull(reader, name); err != nil {
			return
		}
		asked.Write(name)
		_, _ = conn.Write([]byte{0x05, reply, reserved, 0x01, 0, 0, 0, 0, 0, 0})
	}()
	return listener.Addr().String(), asked
}

// A proxy that puts something in RSV is not speaking SOCKS5, and its answer must
// not be read as one: a reply this package misread is a connection to an address
// nobody asked for.
func TestAReservedByteInTheAnswerIsRefused(t *testing.T) {
	address, _ := fakeProxy(t, 0x00, 0x01)
	dialer, err := New(Config{Mode: ModeTor, Address: address, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := dialer.Dial("tcp", "nebula.xyz.ci:443"); err == nil {
		t.Fatal("an answer with a reserved byte was accepted")
	}
}

func TestTheProxyResolvesTheNameAndARefusalIsAnError(t *testing.T) {
	address, asked := fakeProxy(t, 0x00, 0x00)
	dialer, err := New(Config{Mode: ModeTor, Address: address, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	conn, err := dialer.Dial("tcp", "nebula.xyz.ci:443")
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	_ = conn.Close()
	// The name is sent to the proxy, so the DNS query never left the machine.
	if got := asked.String(); got != "nebula.xyz.ci" {
		t.Fatalf("the proxy was asked for %q, want nebula.xyz.ci", got)
	}

	// A proxy that answers and refuses is an error, and never a fallback,
	// whatever the mode: a quiet fallback there is the leak. Each mode gets
	// its own proxy, because one connection is one attempt.
	for _, mode := range []string{ModeTor, ModeAuto} {
		refusing, _ := fakeProxy(t, 0x05, 0x00)
		rule, err := New(Config{Mode: mode, Address: refusing, Timeout: 5 * time.Second})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		if _, err := rule.Dial("tcp", "nebula.xyz.ci:443"); !errors.Is(err, ErrRefused) {
			t.Fatalf("%s: a refused connection = %v, want ErrRefused", mode, err)
		}
	}
}

func TestAutoFallsBackOnlyWhenTheProxyIsNotRunning(t *testing.T) {
	// A port nothing listens on is the case auto is for.
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	address := closed.Addr().String()
	_ = closed.Close()

	direct := func(_ context.Context, _, _ string) (net.Conn, error) {
		one, two := net.Pipe()
		_ = two.Close()
		return one, nil
	}
	// The proxy is dialled the ordinary way, so a port nothing listens on is a
	// dial that fails; the direct route is the fake above.
	proxyRoute := (&net.Dialer{Timeout: time.Second}).DialContext
	rule, err := New(Config{Mode: ModeAuto, Address: address, Timeout: time.Second,
		Dial: direct, DialProxy: proxyRoute})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	conn, err := rule.Dial("tcp", "nebula.xyz.ci:443")
	if err != nil {
		t.Fatalf("auto did not fall back: %v", err)
	}
	_ = conn.Close()

	// The same unreachable proxy with tor is an error: tor means tor.
	strict, err := New(Config{Mode: ModeTor, Address: address, Timeout: time.Second,
		Dial: direct, DialProxy: proxyRoute})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := strict.Dial("tcp", "nebula.xyz.ci:443"); err == nil {
		t.Fatal("tor fell back to a direct connection")
	}
}

func TestTheHandshakeRefusesANonProxyAndABadPort(t *testing.T) {
	writer := &bytes.Buffer{}
	if err := handshake(writer, bufio.NewReader(bytes.NewReader([]byte{0x04, 0x00})),
		"nebula.xyz.ci", 443); err == nil {
		t.Fatal("a version that is not SOCKS5 was accepted")
	}
	for _, port := range []string{"", "0", "65536", "44a", "-1"} {
		if _, err := parsePort(port); err == nil {
			t.Fatalf("the port %q was accepted", port)
		}
	}
	if port, err := parsePort("9050"); err != nil || port != 9050 {
		t.Fatalf("parsePort(9050) = %d, %v", port, err)
	}
}
