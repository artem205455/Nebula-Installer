// Package storage owns the skin files on disk: one directory, prepared at
// startup and reported by /healthz.
//
// The files themselves arrive in the next stage, content-addressed by SHA-256
// (docs/CONTRACT-SKINS.md §4). What lives here is the directory and the proof
// that it can be written to: a service that cannot store a skin must say so
// before a player uploads one.
package storage

import (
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
