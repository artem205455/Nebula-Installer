package installer

import (
	"os"
	"path/filepath"
	"testing"
)

// installForTest creates a folder that looks like a Nebula installation and
// returns it. LOCALAPPDATA is redirected so the remembered install folder the
// uninstall maintains never touches the machine running the test.
func installForTest(t *testing.T) string {
	t.Helper()
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := filepath.Join(t.TempDir(), "Nebula")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	exe := filepath.Join(dir, "Nebula.exe")
	if err := os.WriteFile(exe, []byte("launcher"), 0o755); err != nil {
		t.Fatalf("write launcher: %v", err)
	}
	if err := WriteMarker(dir, Marker{
		Product:    "Nebula",
		Version:    "1.0.0",
		Channel:    "stable",
		Entrypoint: "Nebula.exe",
		Files:      1,
	}); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	return dir
}

// KeepFiles is what the maintenance screen offers: shortcuts and the Apps &
// features entry go, the installation folder stays. The self-delete helper
// removes that folder after the process exits, so it must not be scheduled —
// the earlier code scheduled it whenever the files were still there, which is
// always true for a keep-the-files uninstall.
func TestUninstallKeepFilesDoesNotScheduleRemoval(t *testing.T) {
	dir := installForTest(t)

	called := false
	res, err := Uninstall(UninstallOptions{
		TargetDir:          dir,
		KeepFiles:          true,
		RemoveShortcuts:    false,
		RemoveEntry:        false,
		ScheduleSelfDelete: true,
		SelfDeleteFn: func(string, int) error {
			called = true
			return nil
		},
	})
	if err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if called {
		t.Fatal("a keep-the-files uninstall scheduled the folder removal")
	}
	if res.SelfDeleteQueued {
		t.Fatal("SelfDeleteQueued is true for a keep-the-files uninstall")
	}
	if res.FilesRemoved {
		t.Fatal("FilesRemoved is true for a keep-the-files uninstall")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "Nebula.exe")); statErr != nil {
		t.Fatalf("the launcher was removed even though files were kept: %v", statErr)
	}
	if _, statErr := os.Stat(MarkerPath(dir)); statErr != nil {
		t.Fatalf("the installation record was removed even though files were kept: %v", statErr)
	}
}

// A full uninstall deletes the folder itself, so there is nothing left to hand
// to a helper and nothing to schedule.
func TestUninstallFullRemovalDoesNotScheduleSelfDelete(t *testing.T) {
	dir := installForTest(t)

	called := false
	res, err := Uninstall(UninstallOptions{
		TargetDir:          dir,
		RemoveShortcuts:    false,
		RemoveEntry:        false,
		ScheduleSelfDelete: true,
		SelfDeleteFn: func(string, int) error {
			called = true
			return nil
		},
	})
	if err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	if !res.FilesRemoved {
		t.Fatal("the installation folder was not removed")
	}
	if called || res.SelfDeleteQueued {
		t.Fatal("a completed uninstall still scheduled a folder removal")
	}
	if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
		t.Fatalf("the installation folder still exists: %v", statErr)
	}
}

// A folder that holds no trace of Nebula is refused rather than deleted: the
// same rule the installer applies before writing, before deleting.
func TestUninstallRefusesAForeignFolder(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	dir := filepath.Join(t.TempDir(), "Documents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := Uninstall(UninstallOptions{TargetDir: dir}); err == nil {
		t.Fatal("uninstall accepted a folder that is not a Nebula installation")
	}
	if _, statErr := os.Stat(dir); statErr != nil {
		t.Fatalf("the refused folder was removed: %v", statErr)
	}
}
