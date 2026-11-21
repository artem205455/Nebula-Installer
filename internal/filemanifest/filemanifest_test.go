package filemanifest

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}
}

// payload builds the shape a real release has.
func payload(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "Nebula.exe"), "launcher bytes")
	writeFile(t, filepath.Join(root, "mods", "NebulaClient-1.0.0.jar"), "jar bytes")
	writeFile(t, filepath.Join(root, "versions", "1.8.9-forge", "1.8.9-forge.json"), `{"id":"1.8.9-forge"}`)
	return root
}

func TestWriteDescribesTheWholePayload(t *testing.T) {
	root := payload(t)
	document, err := Write(context.Background(), Options{
		SourceDir: root,
		Client:    "1.0.0",
		Channel:   "stable",
		Now:       func() time.Time { return time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if document.Schema != Schema {
		t.Fatalf("schema = %d", document.Schema)
	}
	if document.GeneratedAt != "2026-11-21T12:00:00Z" {
		t.Fatalf("generatedAt = %q", document.GeneratedAt)
	}
	if len(document.Files) != 3 {
		t.Fatalf("files = %d, want 3: %+v", len(document.Files), document.Files)
	}

	// Lexical order, forward slashes: the document has to be reproducible.
	want := []string{
		"Nebula.exe",
		"mods/NebulaClient-1.0.0.jar",
		"versions/1.8.9-forge/1.8.9-forge.json",
	}
	for i, entry := range document.Files {
		if entry.Path != want[i] {
			t.Fatalf("entry %d = %q, want %q", i, entry.Path, want[i])
		}
		if len(entry.SHA256) != 64 {
			t.Fatalf("entry %q has a %d character digest", entry.Path, len(entry.SHA256))
		}
		if entry.Size <= 0 {
			t.Fatalf("entry %q has size %d", entry.Path, entry.Size)
		}
	}

	// The document must be readable by the two consumers.
	raw, err := os.ReadFile(filepath.Join(root, Name))
	if err != nil {
		t.Fatalf("the manifest was not written beside the payload: %v", err)
	}
	var decoded Manifest
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("the manifest is not valid JSON: %v", err)
	}
	if len(decoded.Files) != len(document.Files) {
		t.Fatalf("round trip lost entries")
	}
}

func TestWriteSkipsItsOwnOutput(t *testing.T) {
	root := payload(t)
	first, err := Write(context.Background(), Options{SourceDir: root, Client: "1.0.0"})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	second, err := Write(context.Background(), Options{SourceDir: root, Client: "1.0.0"})
	if err != nil {
		t.Fatalf("second Write: %v", err)
	}
	if len(first.Files) != len(second.Files) {
		t.Fatalf("re-writing changed the file list: %d then %d", len(first.Files), len(second.Files))
	}
	for _, entry := range second.Files {
		if strings.HasSuffix(entry.Path, Name) {
			t.Fatalf("the manifest described itself: %s", entry.Path)
		}
	}
}

func TestWriteRequiresTheArtefactsItIsGiven(t *testing.T) {
	root := payload(t)
	_, err := Write(context.Background(), Options{
		SourceDir: root,
		Client:    "1.0.0",
		Require:   []string{"Nebula.exe", "mods/NebulaClient-1.0.0.jar"},
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	_, err = Write(context.Background(), Options{
		SourceDir: root,
		Client:    "1.0.0",
		Require:   []string{"Nebula.exe", "mods/NebulaClient-2.0.0.jar"},
	})
	if err == nil {
		t.Fatal("a missing client jar must fail the manifest")
	}
	if !strings.Contains(err.Error(), "NebulaClient-2.0.0.jar") {
		t.Fatalf("the error must name what is missing: %v", err)
	}
}

func TestWriteRefusesSymlinks(t *testing.T) {
	root := payload(t)
	link := filepath.Join(root, "link.exe")
	if err := os.Symlink(filepath.Join(root, "Nebula.exe"), link); err != nil {
		t.Skipf("this platform does not allow creating a symlink: %v", err)
	}
	if _, err := Write(context.Background(), Options{SourceDir: root, Client: "1.0.0"}); err == nil {
		t.Fatal("a symbolic link in the payload must be refused")
	}
}

func TestWriteExcludesAndRequiresAClientVersion(t *testing.T) {
	root := payload(t)
	writeFile(t, filepath.Join(root, "build.log"), "noise")
	document, err := Write(context.Background(), Options{
		SourceDir: root,
		Client:    "1.0.0",
		Excludes:  []string{"*.log"},
	})
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	for _, entry := range document.Files {
		if entry.Path == "build.log" {
			t.Fatal("the excluded file must not be listed")
		}
	}
	if _, err := Write(context.Background(), Options{SourceDir: root}); err == nil {
		t.Fatal("a manifest without a client version must be refused")
	}
}

func TestWriteRefusesAnEmptyPayload(t *testing.T) {
	if _, err := Write(context.Background(), Options{SourceDir: t.TempDir(), Client: "1.0.0"}); err == nil {
		t.Fatal("an empty payload must be refused")
	}
}

func TestWriteEnforcesTheFileCap(t *testing.T) {
	root := payload(t)
	if _, err := Write(context.Background(), Options{SourceDir: root, Client: "1.0.0", MaxFiles: 1}); err == nil {
		t.Fatal("a payload over the file cap must be refused")
	}
}
