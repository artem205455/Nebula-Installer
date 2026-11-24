//go:build windows

package netroute

import (
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"syscall"
)

// internetSettings is where the Windows system proxy lives: the same key the
// browser's WinINET settings come from.
const internetSettings = `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// queryRegistry reads one value, and is replaced in tests.
var queryRegistry = func(name string) string {
	cmd := exec.Command("reg.exe", "query", internetSettings, "/v", name)
	// Reading the proxy must not flash a console window either.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return registryValue(string(out), name)
}

// createNoWindow is CREATE_NO_WINDOW.
const createNoWindow = 0x08000000

// platformProxy returns the Windows system proxy for a request. It is the
// proxy the browser uses and the one Go's ProxyFromEnvironment never reads.
func platformProxy(req *http.Request) (*url.URL, error) {
	if strings.TrimSpace(queryRegistry("ProxyEnable")) != "0x1" {
		if pac := strings.TrimSpace(queryRegistry("AutoConfigURL")); pac != "" {
			// A PAC script cannot be evaluated here, and pretending it was
			// not configured would hide the only proxy the browser uses.
			return nil, &PACError{URL: pac}
		}
		return nil, nil
	}
	scheme := strings.ToLower(req.URL.Scheme)
	if scheme == "" {
		scheme = "https"
	}
	server := parseProxyServer(queryRegistry("ProxyServer"), scheme)
	if server == "" {
		return nil, nil
	}
	if bypassProxy(req.URL.Hostname(), queryRegistry("ProxyOverride")) {
		return nil, nil
	}
	return url.Parse(server)
}

// platformProxyConfigured reports whether Windows has a proxy at all, so the
// report can say "bypassed" instead of "none".
func platformProxyConfigured() bool {
	return strings.TrimSpace(queryRegistry("ProxyEnable")) == "0x1" ||
		strings.TrimSpace(queryRegistry("AutoConfigURL")) != ""
}

// PACError reports a proxy configuration that is a script rather than an
// address. It is an error, not a silent direct connection.
type PACError struct {
	URL string
}

func (e *PACError) Error() string {
	return "the Windows proxy is a PAC script (" + e.URL + "), which this installer cannot evaluate; " +
		"set HTTPS_PROXY to the proxy address to route the installer the same way as the browser"
}

// registryValue extracts the data of one "reg query" line:
//     ProxyServer    REG_SZ    proxy.example:8080
func registryValue(output, name string) string {
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, name) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 || !strings.HasPrefix(fields[1], "REG_") {
			continue
		}
		return strings.Join(fields[2:], " ")
	}
	return ""
}
