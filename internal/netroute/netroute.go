// Package netroute makes the installer use the same network route as the
// browser, and explains the route when a request fails.
//
// The installer is a GUI application: started from Explorer, it inherits no
// HTTP_PROXY or HTTPS_PROXY, so http.ProxyFromEnvironment decides "direct"
// while the browser, which reads the Windows system proxy, goes through it.
// The result is a connection the browser makes and the installer cannot.
package netroute

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// probeTimeout bounds one TCP probe of the diagnostics.
const probeTimeout = 3 * time.Second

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

// Transport is the transport the installer and the downloader share. The proxy
// is the one above and TLS is exactly as strict as it was: nothing here
// disables a certificate check.
func Transport() *http.Transport {
	return &http.Transport{
		Proxy:                 ProxyFunc(),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 2 * time.Second,
	}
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
	fmt.Fprintf(&b, "network route:\n  target  %s\n  proxy   %s\n", rawURL, proxyLabel(rawURL))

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
