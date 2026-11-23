// Package download streams a release package to disk with real progress,
// bounded retries and HTTPS enforcement.
package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/nebula-client/installer/internal/config"
)

// Sentinel errors, so callers can classify a failure without string matching.
var (
	ErrInsecureURL = errors.New("download blocked: only HTTPS URLs are allowed")
	ErrBadURL      = errors.New("download blocked: invalid URL")
	ErrIncomplete  = errors.New("download incomplete")
	ErrDisk        = errors.New("cannot write the downloaded file")
	// ErrSizeMismatch means the host announced a length that disagrees with the
	// signed manifest. Retrying cannot fix a misconfigured host.
	ErrSizeMismatch = errors.New("server announced an unexpected size")
	// ErrEncoding means the response was transfer-encoded, so the bytes we would
	// hash are not the bytes that were signed.
	ErrEncoding = errors.New("unsupported content encoding")
)

// StatusError is returned for a non-200 response.
type StatusError struct {
	Code int
	URL  string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("server returned HTTP %d for %s", e.Code, e.URL)
}

// Progress is a snapshot handed to the UI.
type Progress struct {
	BytesDone  int64   `json:"bytesDone"`
	BytesTotal int64   `json:"bytesTotal"`
	Percent    float64 `json:"percent"`
	SpeedBps   float64 `json:"speedBps"`
	ETASeconds int     `json:"eta"`
}

// Options configures a fetch.
type Options struct {
	// Client is the HTTP client to use. A default with no overall timeout is
	// created when nil, because the caller's context carries the deadline.
	Client *http.Client
	// AllowInsecure permits plain http to any host. It exists for tests and
	// local mirrors only; release builds never set it.
	AllowInsecure bool
	// AllowHTTPHosts lists the "host" or "host:port" values for which plain http
	// is accepted while AllowInsecure is false. It is filled from the build's own
	// distribution address, so a downloaded URL — which a manifest supplies —
	// cannot decide for itself that it may be read without TLS.
	AllowHTTPHosts []string
	// Retries is the number of extra attempts after a transient failure.
	Retries int
	// Resume continues an interrupted download instead of starting over. The
	// bytes received so far and the record of what they belong to live next to
	// dst as <dst>.part and <dst>.part.json; a partial file from another URL, a
	// longer file than the release, or a version the server no longer has is
	// discarded and fetched again. See resume.go.
	Resume bool
	// RetryDelay is the base backoff, doubled on every attempt.
	RetryDelay time.Duration
	// ExpectedSize is the size announced by the manifest; it is used when the
	// server does not send Content-Length and to detect a truncated response.
	ExpectedSize int64
	// UserAgent is sent with the request.
	UserAgent string
	// Progress is called at most every ProgressInterval.
	Progress func(Progress)
	// ProgressInterval throttles Progress callbacks.
	ProgressInterval time.Duration
	// BufferSize is the copy buffer size.
	BufferSize int
}

// Result describes a completed download.
type Result struct {
	Path   string
	SHA256 string
	Size   int64
}

// Fetch downloads rawURL to dst. On success the file is complete and dst has
// been flushed to the operating system.
func Fetch(ctx context.Context, rawURL, dst string, opts Options) (*Result, error) {
	opts.applyDefaults()

	u, err := validateURL(rawURL, opts.AllowInsecure, opts.AllowHTTPHosts)
	if err != nil {
		return nil, err
	}
	if opts.Resume {
		return fetchResumable(ctx, u.String(), dst, opts)
	}

	var lastErr error
	for attempt := 0; attempt <= opts.Retries; attempt++ {
		if attempt > 0 {
			delay := opts.RetryDelay * time.Duration(1<<(attempt-1))
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		res, err := attemptFetch(ctx, u.String(), dst, opts)
		if err == nil {
			return res, nil
		}
		lastErr = err
		if !retryable(err) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("download failed after %d attempts: %w", opts.Retries+1, lastErr)
}

func attemptFetch(ctx context.Context, rawURL, dst string, opts Options) (*Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadURL, err)
	}
	// Ask for the bytes as they are: transparent gzip would make
	// Content-Length disagree with what we hash.
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Accept", "application/octet-stream, application/zip, */*")
	if opts.UserAgent != "" {
		req.Header.Set("User-Agent", opts.UserAgent)
	}

	resp, err := opts.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{Code: resp.StatusCode, URL: rawURL}
	}

	// A transcoding proxy or a CDN that gzips a zip would hand us bytes that do
	// not match the signed digest; say so instead of reporting a broken package.
	if encoding := strings.TrimSpace(resp.Header.Get("Content-Encoding")); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, fmt.Errorf("%w: host sent %q, which changes the bytes we hash", ErrEncoding, encoding)
	}
	// Fail before the transfer rather than after it: a host that announces a
	// different length than the manifest is misconfigured, and the user should
	// not wait minutes to be told so.
	if opts.ExpectedSize > 0 && resp.ContentLength > 0 && resp.ContentLength != opts.ExpectedSize {
		return nil, fmt.Errorf("%w: host announced %d bytes, manifest expects %d",
			ErrSizeMismatch, resp.ContentLength, opts.ExpectedSize)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = opts.ExpectedSize
	}

	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDisk, err)
	}

	hasher := sha256.New()
	pw := &progressWriter{
		total:    total,
		start:    time.Now(),
		interval: opts.ProgressInterval,
		callback: opts.Progress,
	}
	pw.emit()

	buf := make([]byte, opts.BufferSize)
	written, copyErr := io.CopyBuffer(io.MultiWriter(f, hasher, pw), resp.Body, buf)
	if copyErr != nil {
		_ = f.Close()
		return nil, copyErr
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%w: flush: %v", ErrDisk, err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("%w: close: %v", ErrDisk, err)
	}
	if total > 0 && written != total {
		return nil, fmt.Errorf("%w: received %d of %d bytes", ErrIncomplete, written, total)
	}
	// The copy can finish inside the throttle window, so report the final state
	// explicitly: the caller must never be left with progress that stops short.
	pw.finish()
	return &Result{Path: dst, SHA256: hex.EncodeToString(hasher.Sum(nil)), Size: written}, nil
}

// validateURL enforces the transport rules before a single byte is fetched.
func validateURL(raw string, allowInsecure bool, allowHTTPHosts []string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadURL, err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("%w: missing scheme or host", ErrBadURL)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: credentials in the URL are not allowed", ErrBadURL)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u, nil
	case "http":
		if !allowInsecure && !allowedHost(u.Host, allowHTTPHosts) {
			return nil, ErrInsecureURL
		}
		return u, nil
	default:
		return nil, fmt.Errorf("%w: unsupported scheme %q", ErrBadURL, u.Scheme)
	}
}

// allowedHost reports whether plain http to host is one of the few this build
// accepts without TLS.
func allowedHost(host string, allowed []string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	for _, candidate := range allowed {
		if strings.EqualFold(strings.TrimSpace(candidate), host) {
			return true
		}
	}
	return false
}

// retryable decides whether another attempt can plausibly succeed.
func retryable(err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return false
	case errors.Is(err, ErrInsecureURL), errors.Is(err, ErrBadURL):
		return false
	case errors.Is(err, ErrDisk), errors.Is(err, ErrSizeMismatch), errors.Is(err, ErrEncoding):
		return false
	}
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code >= 500 || se.Code == http.StatusRequestTimeout || se.Code == http.StatusTooManyRequests
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, ErrIncomplete)
}

func (o *Options) applyDefaults() {
	if o.Client == nil {
		o.Client = &http.Client{
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				ForceAttemptHTTP2:     true,
				MaxIdleConns:          4,
				IdleConnTimeout:       60 * time.Second,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
				ExpectContinueTimeout: 2 * time.Second,
			},
			// No client level timeout: the caller's context owns the deadline
			// (a package can legitimately take many minutes on a slow link).
		}
	}
	if o.Retries < 0 {
		o.Retries = 0
	}
	if o.RetryDelay <= 0 {
		o.RetryDelay = config.RetryBaseDelay
	}
	if o.ProgressInterval <= 0 {
		o.ProgressInterval = config.ProgressInterval
	}
	if o.BufferSize <= 0 {
		o.BufferSize = config.DownloadBuffer
	}
	if o.UserAgent == "" {
		o.UserAgent = config.UserAgent()
	}
}

// progressWriter turns a byte stream into throttled progress snapshots.
type progressWriter struct {
	done     int64
	total    int64
	start    time.Time
	last     time.Time
	interval time.Duration
	speed    float64
	callback func(Progress)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n := len(p)
	w.done += int64(n)
	if w.callback == nil {
		return n, nil
	}
	now := time.Now()
	if w.last.IsZero() || now.Sub(w.last) >= w.interval {
		w.last = now
		elapsed := now.Sub(w.start).Seconds()
		if elapsed > 0 {
			instant := float64(w.done) / elapsed
			if w.speed == 0 {
				w.speed = instant
			} else {
				// Exponential moving average keeps the number readable.
				w.speed = 0.75*w.speed + 0.25*instant
			}
		}
		w.callback(w.snapshot())
	}
	return n, nil
}

func (w *progressWriter) emit() {
	if w.callback == nil {
		return
	}
	w.last = time.Now()
	w.callback(w.snapshot())
}

// finish delivers one final snapshot with the real byte count. Without it a
// download that completes inside the throttle window would leave the last
// report at the first sample, and the UI would appear to stall just short of
// the end.
func (w *progressWriter) finish() {
	if w.callback == nil {
		return
	}
	w.callback(w.snapshot())
}

func (w *progressWriter) snapshot() Progress {
	p := Progress{BytesDone: w.done, BytesTotal: w.total, SpeedBps: w.speed}
	if w.total > 0 {
		p.Percent = float64(w.done) / float64(w.total) * 100
		if p.Percent > 100 {
			p.Percent = 100
		}
		if w.speed > 0 && w.total > w.done {
			p.ETASeconds = int(float64(w.total-w.done) / w.speed)
		}
	}
	return p
}
