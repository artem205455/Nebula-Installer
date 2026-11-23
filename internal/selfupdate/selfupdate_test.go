package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// updateServer serves an installer, its checksum and the description, exactly
// the way the distribution server does.
func updateServer(t *testing.T, version string) (*httptest.Server, []byte) {
	t.Helper()
	binary := []byte("MZ fake installer " + version)
	sum := sha256.Sum256(binary)
	digest := hex.EncodeToString(sum[:])

	mux := http.NewServeMux()
	var server *httptest.Server
	mux.HandleFunc("/installer/stable/installer-info.json", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"name":        "Nebula Installer",
			"version":     version,
			"url":         server.URL + "/installer/stable/NebulaInstaller.exe",
			"checksumUrl": server.URL + "/installer/stable/NebulaInstaller.exe.sha256",
			"channel":     "stable",
		})
	})
	mux.HandleFunc("/installer/stable/NebulaInstaller.exe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(binary)
	})
	// A file the published checksum does not cover, served by the same trusted
	// server: only the digest can tell it apart from the real installer.
	mux.HandleFunc("/other.exe", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("a different installer"))
	})
	mux.HandleFunc("/installer/stable/NebulaInstaller.exe.sha256", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(digest + "  NebulaInstaller.exe\n"))
	})
	server = httptest.NewTLSServer(mux)
	t.Cleanup(server.Close)
	return server, binary
}

func TestCheckReadsThePublishedVersion(t *testing.T) {
	server, _ := updateServer(t, "2.0.0")
	info, err := Check(context.Background(), server.Client(), server.URL+"/installer/stable/installer-info.json")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if info.Version != "2.0.0" {
		t.Fatalf("version = %q, want 2.0.0", info.Version)
	}
	if err := info.Validate(); err != nil {
		t.Fatalf("a published description was rejected: %v", err)
	}
}

func TestCheckRefusesAPlainHTTPAddress(t *testing.T) {
	info := Info{Version: "1.0.0", URL: "http://example.com/a.exe", ChecksumURL: "https://example.com/a.sha256"}
	if err := info.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Validate() = %v, want ErrInvalid", err)
	}
}

func TestCheckRefusesMarkupInsteadOfTheDocument(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>not an update</html>"))
	}))
	defer server.Close()

	if _, err := Check(context.Background(), server.Client(), server.URL); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Check() = %v, want ErrInvalid", err)
	}
}

func TestCheckRefusesAnErrorStatus(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	if _, err := Check(context.Background(), server.Client(), server.URL); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Check() = %v, want ErrInvalid", err)
	}
}

func TestNewerComparesVersions(t *testing.T) {
	cases := []struct {
		current string
		latest  string
		want    bool
	}{
		{"1.0.0", "1.1.0", true},
		{"1.0.0", "1.0.1", true},
		{"1.0.0", "2.0.0", true},
		{"1.0.0", "1.0.0", false},
		{"2.0.0", "1.0.0", false},
		{"", "1.0.0", true},
	}
	for _, c := range cases {
		if got := Newer(c.current, &Info{Version: c.latest}); got != c.want {
			t.Errorf("Newer(%q, %q) = %t, want %t", c.current, c.latest, got, c.want)
		}
	}
	if Newer("1.0.0", nil) {
		t.Error("a missing description was treated as an update")
	}
}

func TestFetchVerifiesTheInstallerChecksum(t *testing.T) {
	server, binary := updateServer(t, "2.0.0")
	info, err := Check(context.Background(), server.Client(), server.URL+"/installer/stable/installer-info.json")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	dst := filepath.Join(t.TempDir(), "NebulaInstaller.exe")

	path, err := Fetch(context.Background(), server.Client(), info, dst)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the download: %v", err)
	}
	if string(got) != string(binary) {
		t.Fatalf("downloaded %q, want %q", got, binary)
	}
}

func TestFetchRemovesAFileThatDoesNotMatchItsChecksum(t *testing.T) {
	server, _ := updateServer(t, "2.0.0")
	info, err := Check(context.Background(), server.Client(), server.URL+"/installer/stable/installer-info.json")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	// Point the description at a file the checksum does not cover. It is served
	// by the same server, so nothing but the digest can reject it.
	info.URL = server.URL + "/other.exe"

	dst := filepath.Join(t.TempDir(), "NebulaInstaller.exe")
	if _, err := Fetch(context.Background(), server.Client(), info, dst); !errors.Is(err, ErrChecksum) {
		t.Fatalf("Fetch() = %v, want ErrChecksum", err)
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the mismatched download was left on disk: %v", err)
	}
}

func TestParseChecksum(t *testing.T) {
	digest := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	got, err := ParseChecksum("\n" + digest + "  NebulaInstaller.exe\n")
	if err != nil {
		t.Fatalf("ParseChecksum: %v", err)
	}
	if got != digest {
		t.Fatalf("digest = %q, want %q", got, digest)
	}
	for _, bad := range []string{"", "   \n", "not-a-digest  file", digest[:63]} {
		if _, err := ParseChecksum(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseChecksum(%q) = %v, want ErrInvalid", bad, err)
		}
	}
}
