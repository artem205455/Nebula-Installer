// Package netroute makes the installer use the route a player chose, and
// explains the route when a request fails.
//
// One rule answers every outbound request of Nebula's own infrastructure: the
// release manifest, the package, the installer's own update, the Skins API and
// the licence API. It is netproxy.Dialer with the mode a player set — direct,
// Tor or direct with Tor when it is there — and this package is what turns that
// rule into the one HTTP transport everything uses:
//
//	direct    the browser's proxy where the browser has one, and the platform's
//	          own connections otherwise.
//	tor,auto  the SOCKS5 tunnel, with the browser's proxy off: a system proxy
//	          applied on top of the tunnel is a chain nobody configured.
//
// The installer is a GUI application: started from Explorer, it inherits no
// HTTP_PROXY or HTTPS_PROXY, so http.ProxyFromEnvironment decides "direct"
// while the browser, which reads the Windows system proxy, goes through it. The
// result is a connection the browser makes and the installer cannot.
package netroute

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/nebula-client/installer/internal/netproxy"
)

// probeTimeout bounds one TCP probe of the diagnostics.
const probeTimeout = 3 * time.Second

// Rule is one resolved outbound route: the mode a player chose, and the proxy
// that follows it. Every outbound request comes from Current, so choosing a mode
// changes the requests themselves and not only a label in a window.
type Rule struct {
	mode   string
	dialer *netproxy.Dialer
}

// current is the route in force. It is a pointer so the mode can be changed
// while a request is being built, without a lock around every dial.
var current atomic.Pointer[Rule]

// DirectRule is the route of a build that was given no mode: the browser's proxy
// where the browser has one, and its own connections otherwise. It is also what
// an application that has not started yet uses, so nothing is ever proxied by
// accident.
func DirectRule() *Rule { return &Rule{mode: netproxy.ModeDirect} }

// NewRule resolves one configuration.
func NewRule(cfg netproxy.Config) (*Rule, error) {
	dialer, err := netproxy.New(cfg)
	if err != nil {
		return nil, err
	}
	if dialer.Mode() == netproxy.ModeDirect {
		// Nothing is tunnelled: the platform's own route is the route,
		// and keeping a dialer here would replace it with a second policy
		// that no diagnostic could explain.
		return DirectRule(), nil
	}
	return &Rule{mode: dialer.Mode(), dialer: dialer}, nil
}

// FromEnv resolves the route from NEBULA_NET_MODE and NEBULA_SOCKS5.
func FromEnv(getenv func(string) string) (*Rule, error) {
	cfg, err := netproxy.FromEnv(getenv)
	if err != nil {
		return nil, err
	}
	return NewRule(cfg)
}

// Current is the route every request uses.
func Current() *Rule {
	if rule := current.Load(); rule != nil {
		return rule
	}
	return DirectRule()
}

// SetRule installs the route for every request built after it. A nil rule is the
// direct route rather than no route.
func SetRule(rule *Rule) {
	if rule == nil {
		rule = DirectRule()
	}
	current.Store(rule)
}

// Mode reports the mode in force.
func (r *Rule) Mode() string {
	if r == nil {
		return netproxy.ModeDirect
	}
	return r.mode
}

// ProxyFunc is the HTTP proxy of this route: the browser's own, in direct mode
// only. A tunnelled request must never be handed to a second proxy.
func (r *Rule) ProxyFunc() func(*http.Request) (*url.URL, error) {
	if r.Mode() == netproxy.ModeDirect {
		return ProxyFunc()
	}
	return nil
}

// Transport is the transport of this route. TLS is exactly as strict as it was
// in either mode: nothing here disables a certificate check, because a tunnel is
// not a reason to stop verifying the server at the other end of it.
func (r *Rule) Transport() *http.Transport {
	transport := &http.Transport{
		Proxy:                 r.ProxyFunc(),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
	}
	if r != nil && r.dialer != nil {
		transport.DialContext = r.dialer.DialContext
	}
	return transport
}

// Client is a whole HTTP client on this route.
func (r *Rule) Client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: r.Transport()}
}

// ProxyFunc is the proxy the installer uses: the environment first, then the
// platform's own settings — on Windows the same system proxy the browser obeys.
// A request for which both say "direct" stays direct.
func ProxyFunc() func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if u, err := http.ProxyFromEnvironment(req); u != nil || err != nil {
			return u, err
		}
		return platformProxy(req)
	}
}

// Transport is the transport the installer and the downloader share, on the route
// in force.
func Transport() *http.Transport {
	return Current().Transport()
}

// Client is a client with a total timeout, on the route in force.
func Client(timeout time.Duration) *http.Client {
	return Current().Client(timeout)
}

// proxyLabel describes the proxy that would be used for rawURL, without making
// the request.
func proxyLabel(rawURL string) string {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	u, err := ProxyFunc()(req)
	switch {
	case err != nil:
		return "unknown (" + err.Error() + ")"
	case u != nil:
		return "yes, " + u.Redacted()
	case platformProxyConfigured():
		// A proxy is configured but this address bypasses it.
		return "bypassed for this host"
	default:
		return "none (HTTP_PROXY and HTTPS_PROXY are unset, and no system proxy is configured)"
	}
}

// routeLabel names the route in force, so a failure is explained in terms of the
// mode a player chose and not only of the browser's proxy.
func routeLabel(rawURL string) string {
	switch Current().Mode() {
	case netproxy.ModeTor:
		return "tor: the request goes through the SOCKS5 proxy"
	case netproxy.ModeAuto:
		return "auto: through the SOCKS5 proxy, and directly only when the proxy is not running"
	default:
		return proxyLabel(rawURL)
	}
}

// Explain is the report attached to a network failure. It names the route the
// installer actually took — the proxy decision, every address the name
// resolves to, and whether that address accepts a connection — so a proxy that
// is not used and a stale address are visible instead of hidden.
func Explain(ctx context.Context, rawURL string, cause error) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "network route: " + rawURL + " is not a URL: " + err.Error()
	}
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "http") {
			port = "80"
		} else {
			port = "443"
		}
	}
	host := u.Hostname()

	var b strings.Builder
	fmt.Fprintf(&b, "network route:\n  target  %s\n  proxy   %s\n", rawURL, routeLabel(rawURL))

	lookupCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	addrs, lookupErr := net.DefaultResolver.LookupIPAddr(lookupCtx, host)
	if lookupErr != nil {
		fmt.Fprintf(&b, "  resolve %s: %v\n", host, lookupErr)
	} else if len(addrs) == 0 {
		fmt.Fprintf(&b, "  resolve %s: no addresses\n", host)
	} else {
		names := make([]string, 0, len(addrs))
		for _, a := range addrs {
			family := "IPv6"
			if a.IP.To4() != nil {
				family = "IPv4"
			}
			names = append(names, a.IP.String()+" ("+family+")")
		}
		fmt.Fprintf(&b, "  resolve %s: %s\n", host, strings.Join(names, ", "))
	}

	// Probe each address directly: a name that resolves to several addresses
	// and only one of them serving the port is exactly the case a browser can
	// hide and a bare dial error cannot describe.
	for _, a := range addrs {
		addr := net.JoinHostPort(a.IP.String(), port)
		probeCtx, probeCancel := context.WithTimeout(ctx, probeTimeout)
		var dialer net.Dialer
		conn, dialErr := dialer.DialContext(probeCtx, "tcp", addr)
		probeCancel()
		if dialErr != nil {
			fmt.Fprintf(&b, "  dial    %s: %v\n", addr, dialErr)
			continue
		}
		_ = conn.Close()
		fmt.Fprintf(&b, "  dial    %s: connected\n", addr)
	}
	if cause != nil {
		fmt.Fprintf(&b, "  cause   %v\n", cause)
	}
	return strings.TrimRight(b.String(), "\n")
}

// parseProxyServer reads the ProxyServer value of the Windows system proxy,
// which is either "host:port" or a per-scheme list such as
// "http=host:port;https=host:port".
func parseProxyServer(value, scheme string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if !strings.Contains(value, "=") {
		return withScheme(value, scheme)
	}
	for _, part := range strings.Split(value, ";") {
		part = strings.TrimSpace(part)
		at := strings.Index(part, "=")
		if at <= 0 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(part[:at]), scheme) {
			return withScheme(strings.TrimSpace(part[at+1:]), scheme)
		}
	}
	return ""
}

// withScheme adds the default scheme to a "host:port" value.
func withScheme(value, scheme string) string {
	if value == "" {
		return ""
	}
	if strings.Contains(value, "://") {
		return value
	}
	if scheme == "" {
		scheme = "http"
	}
	return scheme + "://" + value
}

// bypassProxy reports whether the Windows ProxyOverride list excludes a host.
// "<local>" means a name without a dot; an entry with "*" is a pattern.
func bypassProxy(host, override string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	for _, entry := range strings.Split(override, ";") {
		entry = strings.ToLower(strings.TrimSpace(entry))
		if entry == "" {
			continue
		}
		if entry == "<local>" {
			if !strings.Contains(host, ".") {
				return true
			}
			continue
		}
		if strings.Contains(entry, "*") && wildcardMatch(entry, host) {
			return true
		}
		if entry == host {
			return true
		}
	}
	return false
}

// wildcardMatch matches a host against a pattern where "*" is any run.
func wildcardMatch(pattern, host string) bool {
	at := strings.Index(pattern, "*")
	if at < 0 {
		return pattern == host
	}
	prefix, suffix := pattern[:at], pattern[at+1:]
	return strings.HasPrefix(host, prefix) && strings.HasSuffix(host, suffix)
}
