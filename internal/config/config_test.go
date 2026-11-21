package config

import "testing"

func TestPlainHTTPHostsFollowsTheBuildURL(t *testing.T) {
	original := ManifestURL
	t.Cleanup(func() { ManifestURL = original })

	ManifestURL = "https://releases.example.test/launcher/stable/launcher-manifest.json"
	if got := PlainHTTPHosts(); len(got) != 0 {
		t.Fatalf("an https build must allow no plain http, got %v", got)
	}

	ManifestURL = "http://151.115.98.31:39081/launcher/stable/launcher-manifest.json"
	got := PlainHTTPHosts()
	if len(got) != 1 || got[0] != "151.115.98.31:39081" {
		t.Fatalf("PlainHTTPHosts() = %v, want the manifest URL's host:port", got)
	}

	// Garbage must not widen the policy.
	ManifestURL = "http://"
	if got := PlainHTTPHosts(); len(got) != 0 {
		t.Fatalf("a URL without a host must allow nothing, got %v", got)
	}
}
