package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// A resumable download keeps two files next to the target while it is
// incomplete: the bytes received so far and a small record of what they belong
// to. An interrupted run therefore leaves something the next run can continue,
// and a partial file is never trusted unless that record says it is the same
// release from the same server.
const (
	partialSuffix = ".part"
	metaSuffix    = ".part.json"
)

// resumeMeta is that record. Total is the size of the whole file, not of the
// partial one; ETag and Last-Modified are what the server gave for the version
// the bytes came from.
type resumeMeta struct {
	URL          string `json:"url"`
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"lastModified,omitempty"`
	Total        int64  `json:"total"`
}

// validator is the value for If-Range. A strong ETag is preferred; a date works
// too; an empty string means the server cannot be asked, and then a resume is
// still attempted with a plain Range.
func (m resumeMeta) validator() string {
	if etag := strings.TrimSpace(m.ETag); etag != "" && !strings.HasPrefix(etag, "W/") {
		return etag
	}
	return strings.TrimSpace(m.LastModified)
}

func loadMeta(path string) (resumeMeta, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return resumeMeta{}, false
	}
	var meta resumeMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return resumeMeta{}, false
	}
	return meta, true
}

// saveMeta is best effort: without it the next attempt simply starts over, so a
// read-only directory must not fail the download that is about to succeed.
func saveMeta(path string, meta resumeMeta) {
	data, err := json.Marshal(meta)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o644)
}

// preparePartial returns a record and the number of bytes that can be trusted
// from the existing partial file. Anything it cannot prove is discarded.
func preparePartial(part, metaPath, rawURL string, expected int64) (resumeMeta, int64) {
	meta, ok := loadMeta(metaPath)
	info, err := os.Stat(part)
	var have int64
	if err == nil && info.Mode().IsRegular() {
		have = info.Size()
	}
	trusted := ok && hasURL(meta, rawURL) && have > 0
	if expected > 0 && have > expected {
		// Longer than the release itself: not ours, or from another version.
		trusted = false
	}
	if !trusted {
		discardPartial(part, metaPath)
		return resumeMeta{URL: rawURL}, 0
	}
	return meta, have
}

func hasURL(meta resumeMeta, rawURL string) bool {
	return strings.EqualFold(strings.TrimSpace(meta.URL), strings.TrimSpace(rawURL))
}

func discardPartial(part, metaPath string) {
	_ = os.Remove(part)
	_ = os.Remove(metaPath)
}

// parseContentRange reads "bytes <start>-<end>/<total>". total is -1 when the
// server sent "*".
func parseContentRange(value string) (start, total int64, ok bool) {
	v := strings.TrimSpace(value)
	if !strings.HasPrefix(strings.ToLower(v), "bytes ") {
		return 0, 0, false
	}
	v = v[len("bytes "):]
	slash := strings.LastIndex(v, "/")
	if slash < 0 {
		return 0, 0, false
	}
	rangePart, totalPart := v[:slash], v[slash+1:]
	dash := strings.Index(rangePart, "-")
	if dash <= 0 {
		return 0, 0, false
	}
	parsed, err := strconv.ParseInt(strings.TrimSpace(rangePart[:dash]), 10, 64)
	if err != nil || parsed < 0 {
		return 0, 0, false
	}
	total = -1
	if t := strings.TrimSpace(totalPart); t != "*" {
		if n, err := strconv.ParseInt(t, 10, 64); err == nil && n > 0 {
			total = n
		}
	}
	return parsed, total, true
}

// fetchResumable downloads rawURL to dst, continuing a previous attempt when the
// server agrees that the partial bytes belong to the same version of the file.
func fetchResumable(ctx context.Context, rawURL, dst string, opts Options) (*Result, error) {
	part := dst + partialSuffix
	metaPath := dst + metaSuffix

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
		res, err := resumeAttempt(ctx, rawURL, dst, part, metaPath, opts)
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

func resumeAttempt(ctx context.Context, rawURL, dst, part, metaPath string, opts Options) (*Result, error) {
	meta, have := preparePartial(part, metaPath, rawURL, opts.ExpectedSize)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadURL, err)
	}
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("Accept", "application/octet-stream, application/zip, */*")
	if opts.UserAgent != "" {
		req.Header.Set("User-Agent", opts.UserAgent)
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
		if validator := meta.validator(); validator != "" {
			// If the file changed on the server, this makes it answer 200 with the
			// whole file instead of a piece of a different version.
			req.Header.Set("If-Range", validator)
		}
	}

	resp, err := opts.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	total := meta.Total
	switch resp.StatusCode {
	case http.StatusOK:
		// The whole file, either because there was nothing to resume or because
		// the validator did not match. Splicing two versions is never allowed, so
		// this starts from zero.
		have = 0
		total = resp.ContentLength
	case http.StatusPartialContent:
		start, fromServer, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || start != have || have == 0 {
			discardPartial(part, metaPath)
			return nil, fmt.Errorf("%w: the server resumed at an unexpected offset", ErrIncomplete)
		}
		if fromServer > 0 {
			if opts.ExpectedSize > 0 && fromServer != opts.ExpectedSize {
				return nil, fmt.Errorf("%w: host announced %d bytes, manifest expects %d",
					ErrSizeMismatch, fromServer, opts.ExpectedSize)
			}
			total = fromServer
		}
	case http.StatusRequestedRangeNotSatisfiable:
		// The server does not have the version the partial came from, or the
		// partial is already the whole file. Either way the bytes cannot be
		// trusted; drop them and let the retry fetch the file fresh.
		discardPartial(part, metaPath)
		return nil, fmt.Errorf("%w: the server rejected the resume offset, starting over", ErrIncomplete)
	default:
		return nil, &StatusError{Code: resp.StatusCode, URL: rawURL}
	}

	// A transcoding proxy would hand us bytes that do not match the signed
	// digest; refuse before storing any of them.
	if encoding := strings.TrimSpace(resp.Header.Get("Content-Encoding")); encoding != "" && !strings.EqualFold(encoding, "identity") {
		return nil, fmt.Errorf("%w: host sent %q, which changes the bytes we hash", ErrEncoding, encoding)
	}
	if resp.StatusCode == http.StatusOK && opts.ExpectedSize > 0 && resp.ContentLength > 0 && resp.ContentLength != opts.ExpectedSize {
		return nil, fmt.Errorf("%w: host announced %d bytes, manifest expects %d",
			ErrSizeMismatch, resp.ContentLength, opts.ExpectedSize)
	}
	if total <= 0 {
		total = opts.ExpectedSize
	}

	meta.URL = rawURL
	if etag := resp.Header.Get("ETag"); etag != "" {
		meta.ETag = etag
	}
	if modified := resp.Header.Get("Last-Modified"); modified != "" {
		meta.LastModified = modified
	}
	meta.Total = total
	saveMeta(metaPath, meta)

	hasher := sha256.New()
	if have > 0 {
		if err := hashFilePrefix(part, have, hasher); err != nil {
			discardPartial(part, metaPath)
			return nil, fmt.Errorf("%w: %v", ErrDisk, err)
		}
	}

	flags := os.O_CREATE | os.O_WRONLY
	if have > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	file, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDisk, err)
	}

	writer := &progressWriter{
		done:     have,
		total:    total,
		start:    time.Now(),
		interval: opts.ProgressInterval,
		callback: opts.Progress,
	}
	writer.emit()

	buf := make([]byte, opts.BufferSize)
	written, copyErr := io.CopyBuffer(io.MultiWriter(file, hasher, writer), resp.Body, buf)
	if copyErr != nil {
		// The bytes so far stay on disk: the next attempt continues from here.
		_ = file.Close()
		return nil, copyErr
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("%w: flush: %v", ErrDisk, err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("%w: close: %v", ErrDisk, err)
	}

	complete := have + written
	if total > 0 && complete != total {
		return nil, fmt.Errorf("%w: received %d of %d bytes", ErrIncomplete, complete, total)
	}
	writer.finish()

	// The file is complete and its digest covers every byte: only now does it
	// take the target name, so a half-written package never sits where the
	// installer would pick it up.
	if err := os.Rename(part, dst); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDisk, err)
	}
	_ = os.Remove(metaPath)
	return &Result{Path: dst, SHA256: hex.EncodeToString(hasher.Sum(nil)), Size: complete}, nil
}

// hashFilePrefix feeds the bytes already on disk into the hasher, so the digest
// covers the resumed prefix as well as the rest.
func hashFilePrefix(path string, limit int64, h hash.Hash) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.CopyN(h, file, limit)
	return err
}
