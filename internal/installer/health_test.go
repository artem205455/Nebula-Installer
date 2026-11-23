package installer_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nebula-client/installer/internal/config"
	"github.com/nebula-client/installer/internal/installer"
	"github.com/nebula-client/installer/internal/paths"
)

// fakeInstall builds the smallest folder that is a valid installation: the
// launcher and the record it belongs to.
func fakeInstall(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, config.DefaultEntrypoint), []byte("launcher"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installer.WriteMarker(dir, installer.Marker{
		Product:    config.ProductName,
		Version:    version,
		Channel:    config.Channel,
		Entrypoint: config.DefaultEntrypoint,
		Files:      1,
	}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestInspectReportsAHealthyInstallation(t *testing.T) {
	dir := fakeInstall(t, "1.2.3")

	health, err := installer.Inspect(dir)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if !health.Exists || !health.EntrypointPresent || !health.Writable {
		t.Fatalf("unexpected report: %+v", health)
	}
	if !health.ChannelMatches {
		t.Errorf("the channel was reported as a mismatch: %+v", health)
	}
	if health.FilesRecorded != 1 || health.FilesOnDisk != 1 {
		t.Errorf("files recorded=%d on disk=%d, want 1 and 1", health.FilesRecorded, health.FilesOnDisk)
	}
	if !health.Healthy() {
		t.Errorf("problems on a valid installation: %v", health.Problems)
	}
}

func TestInspectFindsAMissingLauncher(t *testing.T) {
	dir := fakeInstall(t, "1.2.3")
	if err := os.Remove(filepath.Join(dir, config.DefaultEntrypoint)); err != nil {
		t.Fatal(err)
	}

	health, err := installer.Inspect(dir)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if health.EntrypointPresent {
		t.Fatal("a missing launcher was reported as present")
	}
	if health.Healthy() {
		t.Fatal("an installation without its launcher was called healthy")
	}
}

func TestInspectFindsMissingFilesAgainstTheRecord(t *testing.T) {
	dir := fakeInstall(t, "1.2.3")
	if err := os.WriteFile(filepath.Join(dir, "extra.jar"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installer.WriteMarker(dir, installer.Marker{
		Product:    config.ProductName,
		Version:    "1.2.3",
		Channel:    config.Channel,
		Entrypoint: config.DefaultEntrypoint,
		Files:      5,
	}); err != nil {
		t.Fatal(err)
	}

	health, err := installer.Inspect(dir)
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if health.FilesOnDisk != 2 {
		t.Fatalf("files on disk = %d, want 2", health.FilesOnDisk)
	}
	if health.Healthy() {
		t.Fatalf("a shortfall of three files was not reported: %+v", health)
	}
}

func TestInspectOfAMissingFolderIsAReport(t *testing.T) {
	health, err := installer.Inspect(filepath.Join(t.TempDir(), "not-there"))
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if health.Exists {
		t.Fatal("a missing folder was reported as existing")
	}
	if health.Healthy() {
		t.Fatal("a missing folder was called healthy")
	}
}

func TestInspectRejectsAFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "not-a-folder")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := installer.Inspect(file); !errors.Is(err, installer.ErrTarget) {
		t.Fatalf("Inspect() = %v, want ErrTarget", err)
	}
}

func TestRepairRefusesAFolderThatIsNotAnInstallation(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "empty")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := installer.Repair(context.Background(), installer.Options{TargetDir: dir}); !errors.Is(err, installer.ErrTarget) {
		t.Fatalf("Repair() = %v, want ErrTarget", err)
	}
}

func TestRepairRefusesAMissingFolder(t *testing.T) {
	if _, err := installer.Repair(context.Background(), installer.Options{
		TargetDir: filepath.Join(t.TempDir(), "gone"),
	}); !errors.Is(err, installer.ErrTarget) {
		t.Fatalf("Repair() = %v, want ErrTarget", err)
	}
}

func TestDetectExistingFindsTheRecordedFolderFirst(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("ProgramFiles", filepath.Join(root, "ProgramFiles"))

	dir := filepath.Join(root, "Games", "Nebula")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, config.DefaultEntrypoint), []byte("launcher"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installer.WriteMarker(dir, installer.Marker{
		Version:    "2.0.0",
		Channel:    config.Channel,
		Entrypoint: config.DefaultEntrypoint,
		Files:      1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := paths.RememberInstallDir(dir); err != nil {
		t.Fatal(err)
	}

	candidates := installer.DetectExisting()
	if len(candidates) == 0 {
		t.Fatal("detection found no candidates at all")
	}
	first := candidates[0]
	if first.Path != dir {
		t.Fatalf("first candidate = %q, want %q", first.Path, dir)
	}
	if !first.Usable() {
		t.Errorf("the recorded installation is not usable: %+v", first)
	}
	if first.Installed == nil || first.Installed.Version != "2.0.0" {
		t.Errorf("the record was not read: %+v", first.Installed)
	}
	if first.Source != "recorded" {
		t.Errorf("source = %q, want %q", first.Source, "recorded")
	}
}

func TestDetectExistingAlwaysOffersTheDefaultFolder(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("ProgramFiles", "")

	want := filepath.Join(root, "Nebula", "Client")
	for _, candidate := range installer.DetectExisting() {
		if candidate.Path == want {
			if candidate.Usable() {
				t.Errorf("an empty folder was reported as usable: %+v", candidate)
			}
			return
		}
	}
	t.Fatalf("the default folder %q is not among the candidates", want)
}
