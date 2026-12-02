// Package netproxy is Nebula's one outbound network rule: direct, Tor, or
// direct with Tor when it is there.
//
// Every component that talks to Nebula's own infrastructure uses this package
// instead of a client of its own, so the mode a player chose is the mode of
// every request: the website, the account API, the Skins API, the licence API
// and the cosmetics API. Three modes:
//
//	direct  the connection is made as it always was.
//	tor     every request goes through a SOCKS5 proxy, and the name is
//	        resolved by the proxy (SOCKS5 ATYP=3), so no DNS query for a
//	        Nebula host ever leaves the machine.
//	auto    tor when the proxy accepts a connection, and direct when it does
//	        not: a player without a running Tor still plays, and the log says
//	        which mode answered.
//
// Four hosts are never sent through the proxy, whatever the mode: Microsoft's
// login, Xbox Live, Minecraft services and Mojang's metadata are somebody
// else's connections, and routing them through Tor would be a change of
// account behaviour that this product does not make. Their traffic keeps the
// direct route, and that list is a constant rather than a setting, because a
// silent change to it is an authentication failure nobody can explain.
//
// A handshake that fails after the proxy accepted the connection is an error
// and never a fallback: a proxy that answers a name with a redirect or a
// wrong version is not "Tor is down", and a quiet fallback is exactly the leak
// this package exists to prevent.
package netproxy

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// Modes a build or a player can choose.
const (
	ModeDirect = "direct"
	ModeTor    = "tor"
	ModeAuto   = "auto"
)

// DefaultAddress is the local Tor SOCKS5 port: the daemon's own default, on the
// loopback, so no configuration is needed for a machine that runs Tor.
const DefaultAddress = "127.0.0.1:9050"

// The two variables an operator sets to choose the route: the mode, and the
// SOCKS5 address when the daemon listens somewhere else than its default.
const (
	EnvMode    = "NEBULA_NET_MODE"
	EnvAddress = "NEBULA_SOCKS5"
)

// DirectHosts are the services that never go through the proxy: Microsoft's
// login, Xbox Live, Minecraft's own services and Mojang's metadata.
var DirectHosts = []string{
	"login.microsoftonline.com",
	"login.live.com",
	"xboxlive.com",
	"xsts.auth.xboxlive.com",
	"minecraft.net",
	"mojang.com",
	"piston-meta.mojang.com",
	"libraries.minecraft.net",
	"resources.download.minecraft.net",
}

// ErrRefused is a proxy that answered, and refused.
var ErrRefused = errors.New("netproxy: the SOCKS5 proxy refused the connection")

// Config is one resolved network rule.
type Config struct {
	// Mode is ModeDirect, ModeTor or ModeAuto.
	Mode string
	// Address is the SOCKS5 proxy, host:port.
	Address string
	// Timeout bounds one connection, the handshake included.
	Timeout time.Duration
	// Dial is the direct route, which a test replaces.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
	// DialProxy is the route to the proxy itself. It is separate from Dial
	// on purpose: a test that replaces the direct route must not replace the
	// proxy it is testing, and a proxy reached through its own rule is a loop
	// nobody can test.
	DialProxy func(ctx context.Context, network, address string) (net.Conn, error)
	// Logf records the mode that answered, and never a host, a token or an
	// address of a player's machine.
	Logf func(format string, args ...any)
}

// Normalise reads a mode, and refuses one it does not know: a typo must not
// silently become direct, which is the mode that leaks.
func Normalise(mode string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", ModeDirect:
		return ModeDirect, nil
	case ModeTor:
		return ModeTor, nil
	case ModeAuto:
		return ModeAuto, nil
	default:
		return "", fmt.Errorf("netproxy: %q is not a network mode: use direct, tor or auto", mode)
	}
}

// FromEnv reads the rule from the environment. getenv is os.Getenv in a build
// and a map lookup in a test. A mode this package does not know is an error
// rather than a silent direct route: a typo in a service file must be visible
// at startup, not after a leak.
func FromEnv(getenv func(string) string) (Config, error) {
	if getenv == nil {
		return Config{}, fmt.Errorf("netproxy: no environment to read")
	}
	mode, err := Normalise(getenv(EnvMode))
	if err != nil {
		return Config{}, err
	}
	return Config{Mode: mode, Address: strings.TrimSpace(getenv(EnvAddress))}, nil
}

// Dialer is a net.Dialer that follows one Config.
type Dialer struct {
	config Config
}

// New reads a configuration. An empty mode is direct, which is what every
// existing build does today.
func New(cfg Config) (*Dialer, error) {
	mode, err := Normalise(cfg.Mode)
	if err != nil {
		return nil, err
	}
	cfg.Mode = mode
	if strings.TrimSpace(cfg.Address) == "" {
		cfg.Address = DefaultAddress
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.Dial == nil {
		dialer := &net.Dialer{Timeout: cfg.Timeout}
		cfg.Dial = dialer.DialContext
	}
	if cfg.DialProxy == nil {
		cfg.DialProxy = cfg.Dial
	}
	if cfg.Logf == nil {
		cfg.Logf = func(string, ...any) {}
	}
	return &Dialer{config: cfg}, nil
}

// Mode is the mode this dialer follows.
func (d *Dialer) Mode() string {
	return d.config.Mode
}

// Dial connects one address as the configuration says.
func (d *Dialer) Dial(network, address string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, address)
}

// DialContext connects one address, and never through the proxy for one of
// DirectHosts.
func (d *Dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if bypassed(address) || d.config.Mode == ModeDirect {
		return d.config.Dial(ctx, network, address)
	}
	conn, err := d.throughProxy(ctx, network, address)
	if err == nil {
		return conn, nil
	}
	if d.config.Mode == ModeAuto && isUnreachable(err) {
		// A proxy that is not running is what auto is for: the request goes
		// directly, and the log says so. A proxy that answered and then
		// failed is not this case, and it stays an error.
		d.config.Logf("netproxy: the proxy is not reachable, this request goes directly")
		return d.config.Dial(ctx, network, address)
	}
	return nil, err
}

// throughProxy performs the SOCKS5 handshake, and hands back the tunnel.
func (d *Dialer) throughProxy(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("netproxy: %q is not host:port: %w", address, err)
	}
	number, err := parsePort(port)
	if err != nil {
		return nil, err
	}
	if network != "tcp" && network != "tcp4" && network != "tcp6" {
		return nil, fmt.Errorf("netproxy: %q is not a stream this proxy carries", network)
	}

	ctx, cancel := context.WithTimeout(ctx, d.config.Timeout)
	defer cancel()
	conn, err := d.config.DialProxy(ctx, "tcp", d.config.Address)
	if err != nil {
		return nil, fmt.Errorf("netproxy: the proxy did not accept a connection: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	reader := bufio.NewReader(conn)
	if err := handshake(conn, reader, host, number); err != nil {
		_ = conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return &tunnel{Conn: conn, reader: reader}, nil
}

// handshake is the SOCKS5 greeting, the CONNECT request and the answer.
func handshake(writer io.Writer, reader *bufio.Reader, host string, port uint16) error {
	// No authentication is offered: the local daemon is the only proxy this
	// product talks to, and a proxy that asks for a password is not it.
	if _, err := writer.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		return fmt.Errorf("netproxy: the greeting was not sent: %w", err)
	}
	greeting := make([]byte, 2)
	if _, err := io.ReadFull(reader, greeting); err != nil {
		return fmt.Errorf("netproxy: the greeting was not answered: %w", err)
	}
	if greeting[0] != 0x05 {
		return fmt.Errorf("netproxy: the proxy answered version %d", greeting[0])
	}
	if greeting[1] != 0x00 {
		return fmt.Errorf("netproxy: the proxy asks for authentication method %d", greeting[1])
	}

	request := make([]byte, 0, 7+len(host))
	request = append(request, 0x05, 0x01, 0x00)
	if ip := net.ParseIP(host); ip != nil {
		// An address that is already one needs no name: it is sent as it is.
		if ip4 := ip.To4(); ip4 != nil {
			request = append(request, 0x01)
			request = append(request, ip4...)
		} else {
			request = append(request, 0x04)
			request = append(request, ip.To16()...)
		}
	} else {
		if len(host) == 0 || len(host) > 255 {
			return fmt.Errorf("netproxy: the host is not one this proxy can carry")
		}
		// ATYP=3 is the name itself: the proxy resolves it, so the DNS
		// query never leaves the machine.
		request = append(request, 0x03, byte(len(host)))
		request = append(request, host...)
	}
	request = binary.BigEndian.AppendUint16(request, port)
	if _, err := writer.Write(request); err != nil {
		return fmt.Errorf("netproxy: the request was not sent: %w", err)
	}

	head := make([]byte, 4)
	if _, err := io.ReadFull(reader, head); err != nil {
		return fmt.Errorf("netproxy: the request was not answered: %w", err)
	}
	if head[0] != 0x05 {
		return fmt.Errorf("netproxy: the answer is version %d", head[0])
	}
	if head[1] != 0x00 {
		return fmt.Errorf("%w: code %d", ErrRefused, head[1])
	}
	// RSV is reserved and must be zero: a proxy that puts something else there
	// is not speaking the protocol this package implements, and reading the
	// answer as if it were is how a reply is misread.
	if head[2] != 0x00 {
		return fmt.Errorf("netproxy: the answer reserves byte %d", head[2])
	}
	// The bound address is read, and thrown away: it is the proxy's own.
	var skip int
	switch head[3] {
	case 0x01:
		skip = 4
	case 0x04:
		skip = 16
	case 0x03:
		length := make([]byte, 1)
		if _, err := io.ReadFull(reader, length); err != nil {
			return fmt.Errorf("netproxy: the bound name was not read: %w", err)
		}
		skip = int(length[0])
	default:
		return fmt.Errorf("netproxy: the answer names address type %d", head[3])
	}
	if _, err := io.ReadFull(reader, make([]byte, skip+2)); err != nil {
		return fmt.Errorf("netproxy: the bound address was not read: %w", err)
	}
	return nil
}

// bypassed reports whether one address is one of the direct hosts.
func bypassed(address string) bool {
	host := address
	if name, _, err := net.SplitHostPort(address); err == nil {
		host = name
	}
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	for _, direct := range DirectHosts {
		if host == direct || strings.HasSuffix(host, "."+direct) {
			return true
		}
	}
	return false
}

// isUnreachable reports whether the proxy was not even reachable, which is the
// only case that auto falls back for.
func isUnreachable(err error) bool {
	var operation *net.OpError
	if !errors.As(err, &operation) {
		return false
	}
	var syscallError *net.DNSError
	return !errors.As(err, &syscallError) && operation.Op == "dial"
}

// parsePort reads the port of an address.
func parsePort(text string) (uint16, error) {
	if text == "" || len(text) > 5 {
		return 0, fmt.Errorf("netproxy: %q is not a port", text)
	}
	number := 0
	for index := 0; index < len(text); index++ {
		if text[index] < '0' || text[index] > '9' {
			return 0, fmt.Errorf("netproxy: %q is not a port", text)
		}
		number = number*10 + int(text[index]-'0')
	}
	if number < 1 || number > 65535 {
		return 0, fmt.Errorf("netproxy: %q is not a port", text)
	}
	return uint16(number), nil
}

// tunnel is the proxy's connection, with the bytes the handshake had already
// buffered in front of the rest.
type tunnel struct {
	net.Conn
	reader *bufio.Reader
}

func (t *tunnel) Read(p []byte) (int, error) {
	return t.reader.Read(p)
}
