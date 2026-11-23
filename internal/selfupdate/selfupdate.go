// Package selfupdate checks the distribution server for a newer Nebula
// Installer, downloads it and verifies it before anything is started.
//
// It never replaces the running executable. Windows refuses to overwrite a
// running image, and a half-replaced installer is worse than an old one, so the
// verified file is started as a new process and the old installer stays exactly
// as it was until the user closes it.
package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/download"
	"github.com/nebula-client/installer/internal/verify"
	"github.com/nebula-client/installer/internal/version"
)

// maxInfoBytes caps the description the server may answer with. It is a few
// hundred bytes; anything larger is not this document.
const maxInfoBytes = 64 << 10

// Sentinel errors, so the UI can tell a bad answer from a bad download.
var (
	// ErrInvalid means the server answered with something that is not a usable
	// description of an installer.
	ErrInvalid = errors.New("invalid installer update description")
	// ErrChecksum means the downloaded installer did not match its SHA-256.
	ErrChecksum = errors.New("installer update checksum mismatch")
)

// Info is the published installer, as the distribution server describes it.
type Info struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	URL         string `json:"url"`
	ChecksumURL string `json:"checksumUrl"`
	Channel     string `json:"channel"`
	Notes       string `json:"notes"`
}

// Validate refuses a description that cannot be trusted to build a request
// from: without a version there is nothing to compare, and without https the
// download would be worth less than the signature-free file it carries.
func (i Info) Validate() error {
	if strings.TrimSpace(i.Version) == "" {
		return fmt.Errorf("%w: no version", ErrInvalid)
	}
	if strings.TrimSpace(i.URL) == "" || strings.TrimSpace(i.ChecksumURL) == "" {
		return fmt.Errorf("%w: no download or checksum address", ErrInvalid)
	}
	for _, raw := range []string{i.URL, i.ChecksumURL} {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		if !strings.EqualFold(u.Scheme, "https") || u.Host == "" {
			return fmt.Errorf("%w: %q is not an https address", ErrInvalid, raw)
		}
	}
	return nil
}

// Check reads the published installer description. A response that is not this
// document is refused rather than guessed at.
func Check(ctx context.Context, client *http.Client, endpoint string) (*Info, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", config.UserAgent())
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: the server answered HTTP %d", ErrInvalid, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxInfoBytes))
	if err != nil {
		return nil, err
	}
	var info Info
	if err := json.Unmarshal(body, &info); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if err := info.Validate(); err != nil {
		return nil, err
	}
	return &info, nil
}

// Newer reports whether info describes a version this build should move to.
// A build that is ahead of the published one — a development build — is left
// alone, and an equal version is not an update.
func Newer(current string, info *Info) bool {
	if info == nil {
		return false
	}
	latest := strings.TrimSpace(info.Version)
	if latest == "" || latest == current {
		return false
	}
	if strings.TrimSpace(current) == "" {
		// A build that does not know its own version cannot compare itself to
		// anything, so the published installer is offered instead of hidden.
		return true
	}
	return version.AtLeast(latest, current)
}

// Fetch downloads the published installer to dst and checks it against the
// checksum the server publishes next to it. The file is removed again when the
// checksum does not match, so an interrupted or corrupted download can never be
// started by mistake.
func Fetch(ctx context.Context, client *http.Client, info *Info, dst string) (string, error) {
	if err := info.Validate(); err != nil {
		return "", err
	}
	want, err := checksum(ctx, client, info.ChecksumURL)
	if err != nil {
		return "", err
	}
	if _, err := download.Fetch(ctx, info.URL, dst, download.Options{
		Client:           client,
		Resume:           true,
		UserAgent:        config.UserAgent(),
		ProgressInterval: config.ProgressInterval,
	}); err != nil {
		return "", err
	}
	got, err := verify.SHA256File(dst)
	if err != nil {
		return "", err
	}
	if !verify.EqualHex(got, want) {
		_ = os.Remove(dst)
		return "", fmt.Errorf("%w: expected %s, got %s", ErrChecksum, want, got)
	}
	return dst, nil
}

// checksum reads a sha256sum style file and returns the first digest in it.
func checksum(ctx context.Context, client *http.Client, endpoint string) (string, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", config.UserAgent())
	req.Header.Set("Cache-Control", "no-cache")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%w: the checksum answered HTTP %d", ErrInvalid, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxInfoBytes))
	if err != nil {
		return "", err
	}
	return ParseChecksum(string(body))
}

// ParseChecksum extracts the digest from the text of a .sha256 file, which is
// "<digest>  <file name>" as sha256sum writes it.
func ParseChecksum(text string) (string, error) {
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 0 {
			continue
		}
		digest := strings.ToLower(fields[0])
		if len(digest) != 64 {
			return "", fmt.Errorf("%w: %q is not a SHA-256 digest", ErrInvalid, fields[0])
		}
		for _, r := range digest {
			if !strings.ContainsRune("0123456789abcdef", r) {
				return "", fmt.Errorf("%w: %q is not a SHA-256 digest", ErrInvalid, fields[0])
			}
		}
		return digest, nil
	}
	return "", fmt.Errorf("%w: the checksum file is empty", ErrInvalid)
}
