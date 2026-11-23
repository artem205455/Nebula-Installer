package download_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nebula-client/installer/internal/download"
	"github.com/nebula-client/installer/internal/verify"
)

// resumePeer is a release server that can honour a Range request or refuse it,
// and that remembers what the client asked for.
type resumePeer struct {
	body []byte
	etag string

	// mode is "range" (default), "ignore" (always the whole file) or
	// "reject" (a ranged request is refused with 416, the next one is served).
	mode string

	mu       sync.Mutex
	ranges   []string
	ifRanges []string
	rejected bool
}

func (p *resumePeer) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.ranges = append(p.ranges, r.Header.Get("Range"))
		p.ifRanges = append(p.ifRanges, r.Header.Get("If-Range"))
		mode := p.mode
		rejected := p.rejected
		p.mu.Unlock()

		if p.etag != "" {
			w.Header().Set("ETag", p.etag)
		}

		rangeHeader := strings.TrimSpace(r.Header.Get("Range"))
		if mode == "ignore" || rangeHeader == "" {
			w.Header().Set("Content-Length", strconv.Itoa(len(p.body)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(p.body)
			return
		}

		if mode == "reject" && !rejected {
			p.mu.Lock()
			p.rejected = true
			p.mu.Unlock()
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(p.body)))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}

		start, err := rangeStart(rangeHeader)
		if err != nil || start >= len(p.body) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", len(p.body)))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		chunk := p.body[start:]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(p.body)-1, len(p.body)))
		w.Header().Set("Content-Length", strconv.Itoa(len(chunk)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(chunk)
	})
}

func rangeStart(header string) (int, error) {
	spec := strings.TrimPrefix(header, "bytes=")
	dash := strings.Index(spec, "-")
	if dash <= 0 {
		return 0, fmt.Errorf("unsupported range %q", header)
	}
	return strconv.Atoi(strings.TrimSpace(spec[:dash]))
}

// partial holds what an interrupted run would have left behind.
func writePartial(t *testing.T, dst string, body []byte, have int, metaURL, etag string) {
	t.Helper()
	if err := os.WriteFile(dst+".part", body[:have], 0o644); err != nil {
		t.Fatalf("partial: %v", err)
	}
	meta := fmt.Sprintf(`{"url":%q,"etag":%q,"total":%d}`, metaURL, etag, len(body))
	if err := os.WriteFile(dst+".part.json", []byte(meta), 0o644); err != nil {
		t.Fatalf("meta: %v", err)
	}
}

func TestResumeContinuesFromThePartialFile(t *testing.T) {
	body := bytes.Repeat([]byte("nebula-launcher-"), 512)
	peer := &resumePeer{body: body, etag: `"release-1"`}
	server := httptest.NewServer(peer.handler())
	defer server.Close()

	dst := filepath.Join(t.TempDir(), "launcher.zip")
	writePartial(t, dst, body, 2048, server.URL, `"release-1"`)

	res, err := download.Fetch(context.Background(), server.URL, dst, download.Options{
		AllowInsecure: true,
		Resume:        true,
		ExpectedSize:  int64(len(body)),
		Retries:       0,
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if res.Size != int64(len(body)) || !verify.EqualHex(res.SHA256, verify.SHA256Bytes(body)) {
		t.Fatalf("result = %d bytes / %s, want the whole package", res.Size, res.SHA256)
	}
	onDisk, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	if !bytes.Equal(onDisk, body) {
		t.Fatal("the resumed file is not the release")
	}
	if got := peer.ranges[0]; got != "bytes=2048-" {
		t.Fatalf("the first request asked for %q, want the rest of the file", got)
	}
	if got := peer.ifRanges[0]; got != `"release-1"` {
		t.Fatalf("If-Range = %q, want the recorded validator", got)
	}
	for _, leftover := range []string{dst + ".part", dst + ".part.json"} {
		if _, err := os.Stat(leftover); err == nil {
			t.Fatalf("%s was left behind after a complete download", leftover)
		}
	}
}

func TestResumeRestartsWhenTheServerIgnoresRange(t *testing.T) {
	body := bytes.Repeat([]byte("nebula-launcher-"), 256)
	peer := &resumePeer{body: body, etag: `"release-1"`, mode: "ignore"}
	server := httptest.NewServer(peer.handler())
	defer server.Close()

	dst := filepath.Join(t.TempDir(), "launcher.zip")
	writePartial(t, dst, body, 1024, server.URL, `"release-1"`)

	res, err := download.Fetch(context.Background(), server.URL, dst, download.Options{
		AllowInsecure: true,
		Resume:        true,
		ExpectedSize:  int64(len(body)),
		Retries:       0,
	})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	onDisk, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	if !bytes.Equal(onDisk, body) {
		t.Fatalf("the file is %d bytes, want %d and no duplicated prefix", len(onDisk), len(body))
	}
	if !verify.EqualHex(res.SHA256, verify.SHA256Bytes(body)) {
		t.Fatalf("digest = %s, want the whole package", res.SHA256)
	}
}

func TestResumeRestartsAfterARejectedRange(t *testing.T) {
	body := bytes.Repeat([]byte("nebula-launcher-"), 256)
	peer := &resumePeer{body: body, etag: `"release-1"`, mode: "reject"}
	server := httptest.NewServer(peer.handler())
	defer server.Close()

	dst := filepath.Join(t.TempDir(), "launcher.zip")
	writePartial(t, dst, body, 512, server.URL, `"release-1"`)

	if _, err := download.Fetch(context.Background(), server.URL, dst, download.Options{
		AllowInsecure: true,
		Resume:        true,
		ExpectedSize:  int64(len(body)),
		Retries:       1,
		RetryDelay:    time.Millisecond,
	}); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	onDisk, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	if !bytes.Equal(onDisk, body) {
		t.Fatal("the file after a refused range is not the release")
	}
}

func TestResumeDiscardsAPartialFromAnotherRelease(t *testing.T) {
	body := bytes.Repeat([]byte("nebula-launcher-"), 128)
	peer := &resumePeer{body: body, etag: `"release-2"`}
	server := httptest.NewServer(peer.handler())
	defer server.Close()

	dst := filepath.Join(t.TempDir(), "launcher.zip")
	// The record names another URL, so nothing in the partial file can be trusted.
	writePartial(t, dst, body, 700, server.URL+"/somewhere-else", `"release-1"`)

	if _, err := download.Fetch(context.Background(), server.URL, dst, download.Options{
		AllowInsecure: true,
		Resume:        true,
		ExpectedSize:  int64(len(body)),
		Retries:       0,
	}); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := peer.ranges[0]; got != "" {
		t.Fatalf("the request sent Range %q for a partial from another release", got)
	}
	onDisk, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	if !bytes.Equal(onDisk, body) {
		t.Fatal("the file is not the release")
	}
}

func TestResumeDoesNotTrustAFileLongerThanTheRelease(t *testing.T) {
	body := bytes.Repeat([]byte("nebula-launcher-"), 64)
	peer := &resumePeer{body: body, etag: `"release-1"`}
	server := httptest.NewServer(peer.handler())
	defer server.Close()

	dst := filepath.Join(t.TempDir(), "launcher.zip")
	if err := os.WriteFile(dst+".part", bytes.Repeat([]byte("x"), len(body)+100), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst+".part.json",
		[]byte(fmt.Sprintf(`{"url":%q,"etag":%q,"total":%d}`, server.URL, `"release-1"`, len(body))), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := download.Fetch(context.Background(), server.URL, dst, download.Options{
		AllowInsecure: true,
		Resume:        true,
		ExpectedSize:  int64(len(body)),
		Retries:       0,
	}); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if got := peer.ranges[0]; got != "" {
		t.Fatalf("a partial longer than the release must not be resumed (Range %q)", got)
	}
}
