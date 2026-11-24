package config

import (
	"net/url"
	"testing"
)

// gatewayPort is the public HTTPS port the gateway listens on. It is written
// out here rather than taken from the package, so a change to the constant
// cannot quietly make the addresses wrong again.
const gatewayPort = "39079"

// TestPublicAddressesCarryTheGatewayPort is the failure this cost a release:
// the gateway listens on 39079, so an address without it goes to 443, where
// nothing answers. Every public address the installer builds must name it.
func TestPublicAddressesCarryTheGatewayPort(t *testing.T) {
	for _, raw := range []string{ManifestURL, InstallerInfoURL()} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if u.Scheme != "https" {
			t.Errorf("%q is not https", raw)
		}
		if got := u.Port(); got != gatewayPort {
			t.Errorf("%q uses port %q, want %q", raw, got, gatewayPort)
		}
		if u.Hostname() != "installer.nebula.xyz.ci" {
			t.Errorf("%q does not name the installer host", raw)
		}
	}
}

func TestManifestAddressesKeepTheirPaths(t *testing.T) {
	u, err := url.Parse(ManifestURL)
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/launcher/stable/launcher-manifest.json" {
		t.Errorf("manifest path = %q", u.Path)
	}

	info, err := url.Parse(InstallerInfoURL())
	if err != nil {
		t.Fatal(err)
	}
	if info.Path != InstallerInfoPath {
		t.Errorf("installer info path = %q, want %q", info.Path, InstallerInfoPath)
	}
	if info.Host != u.Host {
		t.Errorf("the installer info host %q differs from the manifest host %q", info.Host, u.Host)
	}
}

// TestPlainHTTPHostsStaysEmptyForHTTPS keeps the plain-http allowance to the
// builds that really are plain http: a TLS address must not allow it.
func TestPlainHTTPHostsStaysEmptyForHTTPS(t *testing.T) {
	if hosts := PlainHTTPHosts(); hosts != nil {
		t.Fatalf("PlainHTTPHosts() = %v, want none for an https manifest", hosts)
	}
}
