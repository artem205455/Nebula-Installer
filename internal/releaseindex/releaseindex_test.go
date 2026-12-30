package releaseindex_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nebula-client/installer/internal/releaseindex"
)

const listDocument = `{
  "name": "Nebula Web",
  "count": 2,
  "files": [
    {"name": "NebulaClient.steinmod", "size": 71, "sha256": "e8da0730c376a90a97574bdcbe60d74c5457fd95fef42879b9d2e761fbf83641", "updatedAt": "2026-12-30 13:18:42"},
    {"name": "NebulaLauncher.zip", "size": 4096, "sha256": "684b0f9d203ded1b6844e7cc35ff1804a96524eab3311aff0070b6eacfb167f1", "updatedAt": "2026-12-30 13:18:42", "url": "https://releases.example.test/releases/NebulaLauncher.zip"}
  ]
}`

func TestFetchReadsThePublishedList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/releases" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(listDocument))
	}))
	defer server.Close()

	index, err := releaseindex.Fetch(context.Background(), server.Client(), server.URL+"/releases", "test-agent", 1<<20)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	file, err := index.Find("NebulaLauncher.zip")
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if file.Size != 4096 || file.SHA256 == "" {
		t.Fatalf("file = %+v", file)
	}
	if _, err := index.Find("NebulaInstaller.exe"); !errors.Is(err, releaseindex.ErrNotFound) {
		t.Fatalf("Find of an unpublished name = %v, want ErrNotFound", err)
	}
}

func TestAddressUsesTheServerUrlOrTheListBase(t *testing.T) {
	named := releaseindex.File{Name: "NebulaLauncher.zip", URL: "https://releases.example.test/releases/NebulaLauncher.zip"}
	if got, err := releaseindex.Address("https://releases.example.test/releases", named); err != nil ||
		got != named.URL {
		t.Fatalf("Address = %q, %v", got, err)
	}
	plain := releaseindex.File{Name: "NebulaClient.steinmod"}
	if got, err := releaseindex.Address("https://releases.example.test/releases/", plain); err != nil ||
		got != "https://releases.example.test/releases/NebulaClient.steinmod" {
		t.Fatalf("Address = %q, %v", got, err)
	}
	for _, bad := range []string{"../escape", "a/b", `a\b`, "a..b", "", "a?b"} {
		if _, err := releaseindex.Address("https://releases.example.test/releases", releaseindex.File{Name: bad}); err == nil {
			t.Fatalf("Address of %q was accepted", bad)
		}
	}
}

func TestFetchReportsAnUnreachableHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := server.URL + "/releases"
	server.Close()

	if _, err := releaseindex.Fetch(context.Background(), http.DefaultClient, url, "test-agent", 1<<20); !errors.Is(err, releaseindex.ErrUnreachable) {
		t.Fatalf("Fetch = %v, want ErrUnreachable", err)
	}
}

func TestFetchRefusesANonJsonDocument(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>not the list</html>"))
	}))
	defer server.Close()

	if _, err := releaseindex.Fetch(context.Background(), server.Client(), server.URL+"/releases", "test-agent", 1<<20); err == nil {
		t.Fatal("a document that is not JSON was accepted")
	}
}
