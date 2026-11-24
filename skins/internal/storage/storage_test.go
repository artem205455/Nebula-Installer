package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareRefusesAnEmptyDirectory(t *testing.T) {
	if _, err := Prepare("  "); err == nil {
		t.Fatal("an empty directory must be refused")
	}
}

func TestPrepareCreatesAndProvesTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skins")
	store, err := Prepare(dir)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if !filepath.IsAbs(store.Dir()) {
		t.Fatalf("Dir = %q, want an absolute path", store.Dir())
	}
	if _, err := os.Stat(store.Dir()); err != nil {
		t.Fatalf("the directory was not created: %v", err)
	}
	if err := store.Check(); err != nil {
		t.Fatalf("Check: %v", err)
	}

	// No probe file is left behind.
	entries, err := os.ReadDir(store.Dir())
	if err != nil {
		t.Fatalf("read the directory: %v", err)
	}
	for _, entry := range entries {
		t.Fatalf("Prepare left %q behind", entry.Name())
	}
}

func TestCheckReportsAMissingDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skins")
	store, err := Prepare(dir)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := store.Check(); err == nil {
		t.Fatal("a directory that vanished must be reported")
	}
}
