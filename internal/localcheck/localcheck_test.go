package localcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// documented is the command BUILD.md tells a terminal to run, and the command
// the window shows for a checkout.
const documented = `powershell -ExecutionPolicy Bypass -File .\scripts\verify-locally.ps1 -Root ..`

// checkout builds a folder that holds the three repositories, with the script
// where the repository keeps it.
func checkout(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, repoName, "scripts", ScriptName), "# test\n")
	writeFile(t, filepath.Join(root, "Nebula-Launcher", "README.md"), "launcher\n")
	writeFile(t, filepath.Join(root, "Nebula-Client", "README.md"), "client\n")
	return root
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// sameFolder compares two paths through their symlinks, so a temporary folder
// that macOS reports as /private/… still compares equal to itself.
func sameFolder(got, want string) bool {
	resolved, err := filepath.EvalSymlinks(got)
	if err != nil {
		resolved = filepath.Clean(got)
	}
	expected, err := filepath.EvalSymlinks(want)
	if err != nil {
		expected = filepath.Clean(want)
	}
	return resolved == expected
}

func TestLocateFindsTheScriptInACheckout(t *testing.T) {
	root := checkout(t)

	setup := Locate(root)
	if !setup.Found {
		t.Fatalf("the script was not found: %s", setup.Reason)
	}
	if !sameFolder(setup.Root, root) {
		t.Fatalf("root = %q, want %q", setup.Root, root)
	}
	if filepath.Dir(setup.Script) != filepath.Join(root, repoName, "scripts") {
		t.Fatalf("script = %q", setup.Script)
	}
	if setup.Command != documented {
		t.Fatalf("command = %q, want the documented one", setup.Command)
	}
	if setup.Reason != "" {
		t.Fatalf("a found setup carries a reason: %q", setup.Reason)
	}
}

func TestLocateAcceptsTheRepositoryItself(t *testing.T) {
	root := checkout(t)

	setup := Locate(filepath.Join(root, repoName))
	if !setup.Found {
		t.Fatalf("the script was not found from the repository: %s", setup.Reason)
	}
	if !sameFolder(setup.Root, root) {
		t.Fatalf("root = %q, want the folder that holds the repositories", setup.Root)
	}
}

func TestLocateReportsTheFoldersItLookedIn(t *testing.T) {
	empty := t.TempDir()

	setup := Locate(empty)
	if setup.Found {
		t.Fatal("a folder without the script was reported as found")
	}
	if !strings.Contains(setup.Reason, ScriptName) {
		t.Fatalf("the reason does not name the script: %q", setup.Reason)
	}
	if !strings.Contains(setup.Reason, filepath.Join(repoName, "scripts")) {
		t.Fatalf("the reason does not name where it looked: %q", setup.Reason)
	}
	if setup.Script != "" || setup.Command != "" {
		t.Fatalf("a setup that was not found names a script: %+v", setup)
	}
}

func TestLocateRefusesAnEmptyFolder(t *testing.T) {
	if setup := Locate("  "); setup.Found || setup.Reason == "" {
		t.Fatalf("setup = %+v, want a reason", setup)
	}
}

func TestDiscoverWalksUpFromTheWorkingDirectory(t *testing.T) {
	root := checkout(t)
	deep := filepath.Join(root, repoName, "build", "bin")
	writeFile(t, filepath.Join(deep, "keep.txt"), "")
	t.Chdir(deep)

	setup := Discover()
	if !setup.Found {
		t.Fatalf("the script was not found above the build output: %s", setup.Reason)
	}
	if !sameFolder(setup.Root, root) {
		t.Fatalf("root = %q, want %q", setup.Root, root)
	}
}
