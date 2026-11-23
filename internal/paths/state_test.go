package paths

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRememberInstallDirRoundTrip(t *testing.T) {
	// LocalAppData honours LOCALAPPDATA first, which keeps the test away from
	// the real profile on every platform.
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)

	dir := filepath.Join(root, "Games", "Nebula Client")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RememberInstallDir(dir); err != nil {
		t.Fatalf("remember %q: %v", dir, err)
	}
	if got := LastInstallDir(); got != dir {
		t.Fatalf("LastInstallDir() = %q, want %q", got, dir)
	}
}

func TestRememberInstallDirRejectsAnEmptyPath(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := RememberInstallDir("   "); err == nil {
		t.Fatal("an empty folder was remembered")
	}
	if got := LastInstallDir(); got != "" {
		t.Fatalf("LastInstallDir() = %q after an empty remember, want nothing", got)
	}
}

func TestLastInstallDirWithoutAFile(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if got := LastInstallDir(); got != "" {
		t.Fatalf("LastInstallDir() = %q with no record, want an empty string", got)
	}
}
