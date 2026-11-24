// Package storage owns the skin files on disk: one directory, prepared at
// startup and reported by /healthz, and the files themselves, content-addressed
// by their SHA-256 (docs/CONTRACT-SKINS.md §4).
//
// A file name is made of a digest and nothing else, so no name of a request
// ever becomes a path. A write is a temporary file in the same directory and a
// rename, so a reader sees the whole file or no file, and a half-written
// upload never becomes a skin.
package storage

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Store is the skin directory.
type Store struct {
	dir string
}

// Prepare resolves the directory, creates it if needed and proves it is
// writable.
func Prepare(dir string) (*Store, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("storage: no directory is configured")
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("storage: resolve %q: %w", dir, err)
	}
	if err := os.MkdirAll(absolute, 0o750); err != nil {
		return nil, fmt.Errorf("storage: create %s: %w", absolute, err)
	}
	store := &Store{dir: absolute}
	if err := store.Check(); err != nil {
		return nil, err
	}
	return store, nil
}

// Dir is the absolute directory the skins live in.
func (s *Store) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

// Check proves the directory exists and accepts a write. It creates and removes
// one probe file, so a directory that turned read-only is reported instead of
// failing a player's upload.
func (s *Store) Check() error {
	if s == nil {
		return errors.New("storage: no directory is configured")
	}
	info, err := os.Stat(s.dir)
	if err != nil {
		return fmt.Errorf("storage: %s: %w", s.dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("storage: %s is not a directory", s.dir)
	}
	probe, err := os.CreateTemp(s.dir, ".probe-*")
	if err != nil {
		return fmt.Errorf("storage: %s is not writable: %w", s.dir, err)
	}
	name := probe.Name()
	_, writeErr := probe.Write([]byte("nebula-skins"))
	closeErr := probe.Close()
	_ = os.Remove(name)
	if writeErr != nil {
		return fmt.Errorf("storage: %s is not writable: %w", s.dir, writeErr)
	}
	if closeErr != nil {
		return fmt.Errorf("storage: %s is not writable: %w", s.dir, closeErr)
	}
	return nil
}

// RelPath is where one digest lives: skins/<aa>/<bb>/<digest>.png, which is the
// path §4 gives.
func (s *Store) RelPath(sum [32]byte) string {
	hexed := hex.EncodeToString(sum[:])
	return filepath.Join("skins", hexed[0:2], hexed[2:4], hexed+".png")
}

// Save writes the canonical PNG at its content-addressed path, atomically.
//
// The same bytes for two owners are one file, so a second save of one digest
// replaces a file that already holds exactly those bytes.
func (s *Store) Save(data []byte, sum [32]byte) error {
	full, err := s.resolve(s.RelPath(sum))
	if err != nil {
		return err
	}
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("storage: create %s: %w", dir, err)
	}

	temp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("storage: create a temporary file in %s: %w", dir, err)
	}
	name := temp.Name()
	discard := func() {
		_ = os.Remove(name)
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		discard()
		return fmt.Errorf("storage: write %s: %w", name, err)
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		discard()
		return fmt.Errorf("storage: flush %s: %w", name, err)
	}
	if err := temp.Close(); err != nil {
		discard()
		return fmt.Errorf("storage: close %s: %w", name, err)
	}
	if err := os.Rename(name, full); err != nil {
		discard()
		return fmt.Errorf("storage: publish %s: %w", full, err)
	}
	return nil
}

// Open opens one skin file for delivery, with the information a Content-Length
// and a Last-Modified are built from. The handler streams it with
// http.ServeContent, so it does not read the file into memory.
func (s *Store) Open(sum [32]byte) (*os.File, os.FileInfo, error) {
	full, err := s.resolve(s.RelPath(sum))
	if err != nil {
		return nil, nil, err
	}
	file, err := os.Open(full)
	if err != nil {
		return nil, nil, fmt.Errorf("storage: open %s: %w", full, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("storage: read %s: %w", full, err)
	}
	return file, info, nil
}

// resolve joins one relative path and refuses one that leaves the directory.
//
// Every path this package builds is made of a digest, so a name from a request
// cannot reach here at all; this is the second lock on that door.
func (s *Store) resolve(rel string) (string, error) {
	if s == nil || s.dir == "" {
		return "", errors.New("storage: no directory is configured")
	}
	root, err := filepath.Abs(s.dir)
	if err != nil {
		return "", fmt.Errorf("storage: resolve %s: %w", s.dir, err)
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("storage: %q is an absolute path", rel)
	}
	full := filepath.Join(root, rel)
	if full != root && !strings.HasPrefix(full, root+string(os.PathSeparator)) {
		return "", fmt.Errorf("storage: %q is outside %s", rel, root)
	}
	return full, nil
}
