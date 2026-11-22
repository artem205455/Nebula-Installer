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

// TestCleanURLRemovesOnlyWhatCannotBeInAURL pins the one cleaning the installer
// performs on its manifest URL: a zero-width character pasted into the repository
// variable with it must not survive into every request, and nothing else may be
// touched.
func TestCleanURLRemovesOnlyWhatCannotBeInAURL(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		removed int
	}{
		{"http://151.115.98.31:39081/launcher/stable/launcher-manifest.json",
			"http://151.115.98.31:39081/launcher/stable/launcher-manifest.json", 0},
		{"http://151.115.98.31:39081/launcher/stable/launcher-manifest.json\u2060",
			"http://151.115.98.31:39081/launcher/stable/launcher-manifest.json", 1},
		// two leading spaces, a zero width space, a trailing space, a newline
		{"  https://example.test/a\u200B.json \n", "https://example.test/a.json", 5},
		{"https://example.test/\uFEFFa.json", "https://example.test/a.json", 1},
	}
	for _, tc := range cases {
		got, removed := CleanURL(tc.in)
		if got != tc.want || len(removed) != tc.removed {
			t.Fatalf("CleanURL(%q) = %q / %v, want %q with %d removed",
				tc.in, got, removed, tc.want, tc.removed)
		}
	}

	// A URL that is merely unusual keeps every printable character.
	const odd = "https://example.test/a%20b?q=1#frag"
	if got, removed := CleanURL(odd); got != odd || removed != nil {
		t.Fatalf("CleanURL(%q) = %q / %v, want it untouched", odd, got, removed)
	}
}
