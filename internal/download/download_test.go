package download_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nebula-client/installer/internal/download"
	"github.com/nebula-client/installer/internal/verify"
)

func TestFetchWritesFileAndHash(t *testing.T) {
	payload := bytes.Repeat([]byte("nebula"), 4096)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept-Encoding"); got != "identity" {
			t.Errorf("Accept-Encoding = %q, want identity", got)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "package.bin")
	var last download.Progress
	res, err := download.Fetch(context.Background(), srv.URL+"/package.zip", dst, download.Options{
		AllowInsecure: true,
		Progress:      func(p download.Progress) { last = p },
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.Size != int64(len(payload)) {
		t.Fatalf("size = %d, want %d", res.Size, len(payload))
	}
	if !verify.EqualHex(res.SHA256, verify.SHA256Bytes(payload)) {
		t.Fatalf("digest = %s", res.SHA256)
	}
	onDisk, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(onDisk, payload) {
		t.Fatal("file content differs from the served bytes")
	}
	if last.BytesDone == 0 {
		t.Fatal("progress callback was never called")
	}
	if last.BytesTotal != int64(len(payload)) {
		t.Fatalf("BytesTotal = %d, want %d", last.BytesTotal, len(payload))
	}
}

func TestFetchRetriesTransientFailures(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&hits, 1) < 3 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	res, err := download.Fetch(context.Background(), srv.URL, filepath.Join(t.TempDir(), "f"), download.Options{
		AllowInsecure: true,
		Retries:       3,
		RetryDelay:    time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := atomic.LoadInt32(&hits); got != 3 {
		t.Fatalf("server was called %d times, want 3", got)
	}
	if res.Size != 2 {
		t.Fatalf("size = %d", res.Size)
	}
}

func TestFetchDoesNotRetryClientErrors(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	_, err := download.Fetch(context.Background(), srv.URL, filepath.Join(t.TempDir(), "f"), download.Options{
		AllowInsecure: true,
		Retries:       3,
		RetryDelay:    time.Millisecond,
	})
	var status *download.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusNotFound {
		t.Fatalf("got %v, want a 404 StatusError", err)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("a 404 was retried %d times", got)
	}
}

func TestFetchRejectsPlainHTTP(t *testing.T) {
	_, err := download.Fetch(context.Background(), "http://example.com/pkg.zip", filepath.Join(t.TempDir(), "f"), download.Options{})
	if !errors.Is(err, download.ErrInsecureURL) {
		t.Fatalf("got %v, want ErrInsecureURL", err)
	}
}

func TestFetchRejectsBadURLs(t *testing.T) {
	for _, raw := range []string{"", "ftp://example.com/x", "https://user:pass@example.com/x", "https:///nohost"} {
		if _, err := download.Fetch(context.Background(), raw, filepath.Join(t.TempDir(), "f"), download.Options{}); err == nil {
			t.Errorf("Fetch(%q) should have been refused", raw)
		}
	}
}

func TestFetchTruncatedResponseFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1024")
		_, _ = w.Write([]byte("short"))
	}))
	defer srv.Close()

	if _, err := download.Fetch(context.Background(), srv.URL, filepath.Join(t.TempDir(), "f"), download.Options{
		AllowInsecure: true,
		Retries:       0,
	}); err == nil {
		t.Fatal("a truncated download must fail")
	}
}

func TestFetchHonoursCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	_, err := download.Fetch(ctx, srv.URL, filepath.Join(t.TempDir(), "f"), download.Options{AllowInsecure: true})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}

func TestFetchRejectsAnnouncedSizeMismatch(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Content-Length", "10")
		_, _ = w.Write([]byte("0123456789"))
	}))
	defer srv.Close()

	_, err := download.Fetch(context.Background(), srv.URL, filepath.Join(t.TempDir(), "f"), download.Options{
		AllowInsecure: true,
		ExpectedSize:  99,
		Retries:       3,
		RetryDelay:    time.Millisecond,
	})
	if !errors.Is(err, download.ErrSizeMismatch) {
		t.Fatalf("got %v, want ErrSizeMismatch", err)
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("a size mismatch was retried %d times, want 1 request", got)
	}
}

func TestFetchRejectsTransferEncoding(t *testing.T) {
	// A CDN that gzips the package would change the bytes we hash; say so
	// instead of reporting a corrupted package.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write([]byte("not really gzip"))
	}))
	defer srv.Close()

	_, err := download.Fetch(context.Background(), srv.URL, filepath.Join(t.TempDir(), "f"), download.Options{
		AllowInsecure: true,
	})
	if !errors.Is(err, download.ErrEncoding) {
		t.Fatalf("got %v, want ErrEncoding", err)
	}
}

func TestPlainHTTPIsAllowedOnlyForTheConfiguredHost(t *testing.T) {
	payload := []byte("launcher-bytes")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	host := strings.TrimPrefix(srv.URL, "http://")
	if host == "" || host == srv.URL {
		t.Fatalf("unexpected test server URL %q", srv.URL)
	}

	// The build's own distribution host is accepted without AllowInsecure.
	if _, err := download.Fetch(context.Background(), srv.URL+"/package.zip",
		filepath.Join(t.TempDir(), "package.zip"), download.Options{
			AllowHTTPHosts: []string{host},
			Retries:        0,
		}); err != nil {
		t.Fatalf("the configured host must be accepted: %v", err)
	}

	// Any other host is refused before a byte is fetched.
	if _, err := download.Fetch(context.Background(), srv.URL+"/package.zip",
		filepath.Join(t.TempDir(), "package.zip"), download.Options{
			AllowHTTPHosts: []string{"151.115.98.31:39081"},
			Retries:        0,
		}); !errors.Is(err, download.ErrInsecureURL) {
		t.Fatalf("got %v, want ErrInsecureURL", err)
	}

	// No list at all is the https-only default.
	if _, err := download.Fetch(context.Background(), srv.URL+"/package.zip",
		filepath.Join(t.TempDir(), "package.zip"), download.Options{Retries: 0}); !errors.Is(err, download.ErrInsecureURL) {
		t.Fatalf("got %v, want ErrInsecureURL", err)
	}
}
