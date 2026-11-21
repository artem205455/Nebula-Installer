package installer_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/installer"
)

func TestCheckTargetCreatesMissingFolder(t *testing.T) {
	target := filepath.Join(t.TempDir(), "Nebula", "Client")

	report, err := installer.CheckTarget(target)
	if err != nil {
		t.Fatalf("CheckTarget: %v", err)
	}
	if report.Path != filepath.Clean(target) {
		t.Fatalf("path = %q, want %q", report.Path, filepath.Clean(target))
	}
	if report.Existed {
		t.Error("a folder that did not exist cannot be reported as existing")
	}
	if !report.Writable {
		t.Error("the folder was created but not reported as writable")
	}
	if report.Installed != nil {
		t.Errorf("installed = %+v, want nil", report.Installed)
	}
	if st, statErr := os.Stat(target); statErr != nil || !st.IsDir() {
		t.Fatalf("the folder was not created: %v", statErr)
	}
}

func TestCheckTargetReportsExistingInstall(t *testing.T) {
	dir := t.TempDir()
	if err := installer.WriteMarker(dir, installer.Marker{
		Product:    config.ProductName,
		Version:    "1.4.2",
		Entrypoint: "Nebula.exe",
	}); err != nil {
		t.Fatalf("WriteMarker: %v", err)
	}

	report, err := installer.CheckTarget(dir)
	if err != nil {
		t.Fatalf("CheckTarget: %v", err)
	}
	if !report.Existed {
		t.Error("an existing folder must be reported as existing")
	}
	if report.Installed == nil || report.Installed.Version != "1.4.2" {
		t.Fatalf("installed = %+v, want version 1.4.2", report.Installed)
	}
}

func TestCheckTargetRejectsFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := installer.CheckTarget(file)
	if !errors.Is(err, installer.ErrTarget) {
		t.Fatalf("got %v, want ErrTarget", err)
	}
}

func TestCheckTargetUsesDefaultWhenEmpty(t *testing.T) {
	// LocalAppData prefers the Windows style variable, which also makes the
	// default folder testable on Linux.
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)

	report, err := installer.CheckTarget("   ")
	if err != nil {
		t.Fatalf("CheckTarget: %v", err)
	}
	if want := filepath.Join(root, "Nebula", "Client"); report.Path != want {
		t.Fatalf("path = %q, want %q", report.Path, want)
	}
}

func TestCheckTargetIsIdempotent(t *testing.T) {
	target := filepath.Join(t.TempDir(), "Client")

	first, err := installer.CheckTarget(target)
	if err != nil {
		t.Fatalf("first check: %v", err)
	}
	second, err := installer.CheckTarget(target)
	if err != nil {
		t.Fatalf("second check: %v", err)
	}
	if first.Existed || !second.Existed {
		t.Fatalf("existed: first=%t second=%t; want false/true", first.Existed, second.Existed)
	}
	if first.Path != second.Path {
		t.Fatalf("paths differ: %q vs %q", first.Path, second.Path)
	}
}
