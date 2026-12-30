// Package releaseindex reads the list of release files the Nebula Web
// distribution server publishes from its database.
//
// Every file an operator puts into releases/ is stored in the database with its
// size and its SHA-256, and the server answers that list at /releases. The
// checksums in that document are the ones a download is verified against: the
// database is the source of truth for what a release is.
package releaseindex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// ErrNotFound means the database lists no file with the wanted name.
var ErrNotFound = errors.New("the release database lists no such file")

// ErrUnreachable means the list request itself failed: the host did not
// answer, the connection dropped or the request timed out. A caller that wants
// to explain the route uses errors.Is to tell it from a bad document.
var ErrUnreachable = errors.New("the release list cannot be reached")

// File is one published file, as the database holds it.
type File struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	UpdatedAt string `json:"updatedAt"`
	URL       string `json:"url"`
}

// Index is the document the release list route answers with.
type Index struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	Files []File `json:"files"`
}

// Find returns the published file with this name.
func (i *Index) Find(name string) (File, error) {
	if i != nil {
		for _, file := range i.Files {
			if file.Name == name {
				return file, nil
			}
		}
	}
	return File{}, fmt.Errorf("%w: %s", ErrNotFound, name)
}

// Address is where a published file is downloaded from: the address the server
// names, else the list's own address with the file name appended. Only a plain
// file name is ever appended, so a list cannot point outside its own folder.
func Address(indexURL string, file File) (string, error) {
	if named := strings.TrimSpace(file.URL); named != "" {
		return named, nil
	}
	if !plainName(file.Name) {
		return "", fmt.Errorf("release file name %q is not a plain file name", file.Name)
	}
	return strings.TrimRight(strings.TrimSpace(indexURL), "/") + "/" + file.Name, nil
}

// plainName keeps an appended name one path segment.
func plainName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, "/\\?#%") || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7F {
			return false
		}
	}
	return true
}

// Fetch downloads and decodes the release list.
func Fetch(ctx context.Context, client *http.Client, indexURL, userAgent string, maxBytes int64) (*Index, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, indexURL, nil)
	if err != nil {
		return nil, fmt.Errorf("the release list address is unusable: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Cache-Control", "no-cache")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the release list answered HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, fmt.Errorf("the release list cannot be read: %w", err)
	}
	var index Index
	if err := json.Unmarshal(body, &index); err != nil {
		return nil, fmt.Errorf("the release list is not valid JSON: %w", err)
	}
	return &index, nil
}
