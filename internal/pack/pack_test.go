package pack_test

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nebula-client/installer/internal/pack"
)

func fixedTime() time.Time {
	return time.Date(2025, time.March, 1, 12, 0, 0, 0, time.UTC)
}

func makeTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"Nebula.exe":          "launcher-binary",
		"mods/nebula-hud.jar": "jar-bytes",
		"config/nebula.toml":  "enabled = true\n",
		"logs/debug.log":      "noise",
	}
	for name, content := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestZipIsReproducible(t *testing.T) {
	src := makeTree(t)
	out := t.TempDir()
	opts := pack.Options{
		SourceDir: src,
		ModTime:   fixedTime(),
		Excludes:  []string{"*.log"},
	}

	opts.Output = filepath.Join(out, "a.zip")
	first, err := pack.Zip(context.Background(), opts)
	if err != nil {
		t.Fatalf("Zip: %v", err)
	}
	opts.Output = filepath.Join(out, "b.zip")
	second, err := pack.Zip(context.Background(), opts)
	if err != nil {
		t.Fatalf("Zip: %v", err)
	}

	if first.SHA256 != second.SHA256 {
		t.Fatalf("archives are not reproducible: %s != %s", first.SHA256, second.SHA256)
	}
	if first.Files != 3 {
		t.Fatalf("packed %d files, want 3 (the *.log exclusion should apply)", first.Files)
	}
	if first.Size <= 0 {
		t.Fatalf("size = %d", first.Size)
	}

	zr, err := zip.OpenReader(first.Path)
	if err != nil {
		t.Fatalf("open archive: %v", err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if !f.Modified.Equal(fixedTime()) {
			t.Errorf("%s has timestamp %s, want %s", f.Name, f.Modified, fixedTime())
		}
	}
}

func TestZipPrefix(t *testing.T) {
	src := makeTree(t)
	out := filepath.Join(t.TempDir(), "a.zip")
	if _, err := pack.Zip(context.Background(), pack.Options{
		SourceDir: src,
		Output:    out,
		Prefix:    "Nebula",
		ModTime:   fixedTime(),
	}); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	for _, f := range zr.File {
		if len(f.Name) < len("Nebula/") || f.Name[:len("Nebula/")] != "Nebula/" {
			t.Fatalf("entry %q is not under the prefix", f.Name)
		}
	}
}

func TestZipRefusesToOverwrite(t *testing.T) {
	src := makeTree(t)
	out := filepath.Join(t.TempDir(), "a.zip")
	opts := pack.Options{SourceDir: src, Output: out, ModTime: fixedTime()}
	if _, err := pack.Zip(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	if _, err := pack.Zip(context.Background(), opts); err == nil {
		t.Fatal("packing over an existing archive must fail")
	}
}

func TestZipRejectsSymlink(t *testing.T) {
	src := t.TempDir()
	target := filepath.Join(src, "real.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.txt", filepath.Join(src, "link.txt")); err != nil {
		t.Skipf("symlinks are not available here: %v", err)
	}
	if _, err := pack.Zip(context.Background(), pack.Options{
		SourceDir: src,
		Output:    filepath.Join(t.TempDir(), "a.zip"),
		ModTime:   fixedTime(),
	}); err == nil {
		t.Fatal("a release archive must not contain symbolic links")
	}
}

func TestZipRequiresSource(t *testing.T) {
	if _, err := pack.Zip(context.Background(), pack.Options{Output: filepath.Join(t.TempDir(), "a.zip")}); err == nil {
		t.Fatal("packing without a source directory must fail")
	}
	if _, err := pack.Zip(context.Background(), pack.Options{SourceDir: filepath.Join(t.TempDir(), "missing"), Output: filepath.Join(t.TempDir(), "a.zip")}); err == nil {
		t.Fatal("packing a missing source directory must fail")
	}
}
