package paths_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/paths"
)

func TestNormalizeUserPathExpandsEnvironment(t *testing.T) {
	target := filepath.Join(t.TempDir(), "Nebula Client")
	t.Setenv("NEBULA_TEST_DIR", target)

	for _, in := range []string{"%NEBULA_TEST_DIR%", "${NEBULA_TEST_DIR}", "$NEBULA_TEST_DIR"} {
		got, err := paths.NormalizeUserPath(in)
		if err != nil {
			t.Fatalf("NormalizeUserPath(%q): %v", in, err)
		}
		if got != filepath.Clean(target) {
			t.Errorf("NormalizeUserPath(%q) = %q, want %q", in, got, target)
		}
	}
}

func TestNormalizeUserPathTrimsQuotesAndSpaces(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "with space")
	got, err := paths.NormalizeUserPath("  \"" + dir + "\"  ")
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Clean(dir) {
		t.Fatalf("got %q, want %q", got, filepath.Clean(dir))
	}
}

func TestNormalizeUserPathRejectsEmpty(t *testing.T) {
	if _, err := paths.NormalizeUserPath("   "); !errors.Is(err, paths.ErrEmpty) {
		t.Fatalf("got %v, want ErrEmpty", err)
	}
	if _, err := paths.NormalizeUserPath(`""`); !errors.Is(err, paths.ErrEmpty) {
		t.Fatalf("got %v, want ErrEmpty", err)
	}
}

func TestNormalizeUserPathMakesAbsolute(t *testing.T) {
	got, err := paths.NormalizeUserPath("relative-folder")
	if err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("%q is not absolute", got)
	}
}

func TestIsSubPath(t *testing.T) {
	root := t.TempDir()
	child := filepath.Join(root, "mods", "x.jar")
	if !paths.IsSubPath(root, child) {
		t.Error("a child path must be inside its root")
	}
	if !paths.IsSubPath(root, root) {
		t.Error("the root is inside itself")
	}
	if paths.IsSubPath(root, filepath.Dir(root)) {
		t.Error("the parent must not count as inside the root")
	}
	if paths.IsSubPath(root, filepath.Join(root, "..", "sibling")) {
		t.Error("a sibling must not count as inside the root")
	}
}

func TestDefaultInstallDirIsAbsolute(t *testing.T) {
	dir := paths.DefaultInstallDir()
	if !filepath.IsAbs(dir) {
		t.Fatalf("%q is not absolute", dir)
	}
	if filepath.Base(dir) != "Client" {
		t.Fatalf("%q does not end in the expected folder", dir)
	}
}

func TestEnsureDirProvesWritability(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b", "c")
	if err := paths.EnsureDir(dir); err != nil {
		t.Fatalf("EnsureDir: %v", err)
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		t.Fatalf("directory was not created: %v", err)
	}
	// Probing must not leave anything behind.
	if _, err := os.Stat(filepath.Join(dir, ".nebula-write-probe")); !os.IsNotExist(err) {
		t.Fatal("the write probe was left behind")
	}

	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureDir(file); err == nil {
		t.Fatal("EnsureDir must reject a path that is a file")
	}
}

func TestCleanStaleTemp(t *testing.T) {
	root := os.TempDir()
	stale := filepath.Join(root, config.TempPrefix+"unit-stale")
	fresh := filepath.Join(root, config.TempPrefix+"unit-fresh")
	for _, dir := range []string{stale, fresh} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	if err := paths.CleanStaleTemp(time.Hour); err != nil {
		t.Fatalf("CleanStaleTemp: %v", err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("the stale directory survived the sweep")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("the fresh directory was removed: %v", err)
	}
}


func TestNormalizeUserPathKeepsUnknownDollarNames(t *testing.T) {
	// A Windows folder may legitimately contain a dollar sign. Expanding unknown
	// variables to "" would silently point the installer at a different folder.
	dir := filepath.Join(t.TempDir(), "$New", "Client")
	got, err := paths.NormalizeUserPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Clean(dir) {
		t.Fatalf("got %q, want %q", got, filepath.Clean(dir))
	}
}

func TestIsReservedName(t *testing.T) {
	reserved := []string{"CON", "con.txt", "NUL", "COM1", "lpt9.dat", "aux.log", "CONOUT$", "nul.tar.gz"}
	for _, name := range reserved {
		if !paths.IsReservedName(name) {
			t.Errorf("IsReservedName(%q) = false, want true", name)
		}
	}
	ordinary := []string{"console.exe", "Nebula.exe", "mods", "com10.txt", "nulify.txt", "auxiliary.cfg"}
	for _, name := range ordinary {
		if paths.IsReservedName(name) {
			t.Errorf("IsReservedName(%q) = true, want false", name)
		}
	}
}
