package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRelPathIsContentAddressed pins the path §4 gives: two levels of the
// digest and the digest as the file name.
func TestRelPathIsContentAddressed(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skins")
	store, err := Prepare(dir)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	sum := sha256.Sum256([]byte("one skin"))
	hexed := hex.EncodeToString(sum[:])
	got := store.RelPath(sum)
	want := filepath.Join("skins", hexed[0:2], hexed[2:4], hexed+".png")
	if got != want {
		t.Fatalf("RelPath = %q, want %q", got, want)
	}
	// The path is relative and stays inside the directory: the only
	// separator is the one this package put there.
	if filepath.IsAbs(got) {
		t.Fatalf("RelPath = %q, which is absolute", got)
	}
	if strings.HasPrefix(got, ".."+string(filepath.Separator)) {
		t.Fatalf("RelPath = %q, which leaves the directory", got)
	}
	if !strings.HasPrefix(got, "skins"+string(filepath.Separator)) {
		t.Fatalf("RelPath = %q, which is not under skins", got)
	}
	if strings.Contains(hexed, string(filepath.Separator)) || strings.Contains(hexed, "/") {
		t.Fatalf("the digest %q is not a name", hexed)
	}
}

func TestSaveAndOpen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skins")
	store, err := Prepare(dir)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	data := []byte("the canonical PNG of one skin")
	sum := sha256.Sum256(data)

	if err := store.Save(data, sum); err != nil {
		t.Fatalf("Save: %v", err)
	}
	file, info, err := store.Open(sum)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer file.Close()
	if info.Size() != int64(len(data)) {
		t.Fatalf("the file is %d bytes, want %d", info.Size(), len(data))
	}
	read := make([]byte, len(data))
	if _, err := file.Read(read); err != nil {
		t.Fatalf("read: %v", err)
	}
	if !bytes.Equal(read, data) {
		t.Fatalf("the file holds %q, want %q", read, data)
	}

	// No temporary file is left behind in the leaf directory.
	hexed := hex.EncodeToString(sum[:])
	leaf := filepath.Join(store.Dir(), "skins", hexed[0:2], hexed[2:4])
	entries, err := os.ReadDir(leaf)
	if err != nil {
		t.Fatalf("read the directory: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != hexed+".png" {
		t.Fatalf("the leaf directory holds %v, want only %s.png", entries, hexed)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".tmp-") || strings.HasPrefix(entry.Name(), ".probe-") {
			t.Fatalf("Save left %q behind", entry.Name())
		}
	}
}

// TestSaveIsIdempotent proves the same bytes written twice are one file with
// the same content: a second upload of one skin is not a second file.
func TestSaveIsIdempotent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skins")
	store, err := Prepare(dir)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	data := []byte("the same canonical PNG")
	sum := sha256.Sum256(data)
	for i := 0; i < 3; i++ {
		if err := store.Save(data, sum); err != nil {
			t.Fatalf("Save %d: %v", i, err)
		}
	}
	file, info, err := store.Open(sum)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer file.Close()
	if info.Size() != int64(len(data)) {
		t.Fatalf("the file is %d bytes after three saves, want %d", info.Size(), len(data))
	}
}

func TestOpenReportsAMissingFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skins")
	store, err := Prepare(dir)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	sum := sha256.Sum256([]byte("never written"))
	file, info, err := store.Open(sum)
	if err == nil {
		file.Close()
		t.Fatal("a file that was never written must be reported")
	}
	if file != nil || info != nil {
		t.Fatal("Open returned a file with its error")
	}
}

// TestResolveRefusesAPathOutsideTheDirectory is the second lock on the door: a
// relative path that leaves the directory is refused, even though this package
// builds every path from a digest.
func TestResolveRefusesAPathOutsideTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skins")
	store, err := Prepare(dir)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	sum := sha256.Sum256([]byte("one skin"))
	if _, err := store.resolve(store.RelPath(sum)); err != nil {
		t.Fatalf("a path this package built was refused: %v", err)
	}
	for _, bad := range []string{"../outside.png", "skins/../../outside.png", "/etc/passwd"} {
		if _, err := store.resolve(bad); err == nil {
			t.Fatalf("resolve(%q) must be refused", bad)
		}
	}
}
