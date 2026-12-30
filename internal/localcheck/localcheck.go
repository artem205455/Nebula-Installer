// Package localcheck runs the repository's own verification script from the
// window, so the Verification screen and a terminal run the same checks.
//
// The step list is not written here: it is asked from the script with -Plan,
// and a run is the script itself, with -Only for one step. A step added to the
// script appears in the window without a second list to keep in step, and a step
// can never pass in one place and fail in the other.
package localcheck

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/nebula-client/installer/scripts"
)

const (
	// ScriptName is the script this package runs. There is exactly one: the
	// checks are not reimplemented in Go.
	ScriptName = "verify-locally.ps1"

	// repoName is the repository the script lives in. It is how the folder
	// that holds the three repositories is told from the repository itself.
	repoName = "Nebula-Installer"

	// maxUp is how many folders above the executable and the working
	// directory are searched. A checkout is a few levels deep at most, and
	// walking to the drive root would only find another copy.
	maxUp = 6
)

// ErrUnsupported is returned on a host without Windows PowerShell. The checks
// are a PowerShell script, so there is nothing honest to run elsewhere, and the
// screen says so instead of half running them.
var ErrUnsupported = errors.New("local verification needs Windows PowerShell (powershell.exe)")

// Setup is where the script was found, and the command a terminal runs.
// Reason explains a Setup that was not found.
type Setup struct {
	Found   bool   `json:"found"`
	Root    string `json:"root"`
	Script  string `json:"script"`
	Command string `json:"command"`
	Reason  string `json:"reason"`
}

// Discover looks for the script beside the executable and above the working
// directory, so a build started from the checkout finds it with no setting at
// all. On Windows it falls back to the copy embedded in the installer, so the
// verification screen also works when the EXE is run on its own. Nothing is
// guessed and nothing is downloaded.
func Discover() Setup {
	var tried []string
	for _, start := range starts() {
		dir := start
		for depth := 0; depth < maxUp; depth++ {
			for _, candidate := range scriptsOf(dir) {
				if exists(candidate) {
					return setupAt(candidate)
				}
				tried = append(tried, candidate)
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if runtime.GOOS == "windows" {
		embedded := embeddedSetup()
		if embedded.Found {
			return embedded
		}
		if embedded.Reason != "" {
			tried = append(tried, embedded.Reason)
		}
	}
	return Setup{Reason: notFound(tried)}
}

// embeddedSetup writes the copy of verify-locally.ps1 compiled into the
// installer to a content-addressed temporary folder and returns it as a setup.
func embeddedSetup() Setup {
	if len(scripts.VerifyLocally) == 0 {
		return Setup{Reason: "the embedded verification script is empty"}
	}
	root, err := os.Getwd()
	if err != nil || strings.TrimSpace(root) == "" {
		root = "."
	}
	if filepath.Base(root) == repoName {
		root = filepath.Dir(root)
	}
	sum := sha256.Sum256(scripts.VerifyLocally)
	dir := filepath.Join(os.TempDir(), "nebula-verify-"+hex.EncodeToString(sum[:8]))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Setup{Reason: "cannot create the embedded script folder: " + err.Error()}
	}
	script := filepath.Join(dir, ScriptName)
	if err := os.WriteFile(script, scripts.VerifyLocally, 0o644); err != nil {
		return Setup{Reason: "cannot write the embedded verification script: " + err.Error()}
	}
	return Setup{
		Found:   true,
		Root:    root,
		Script:  script,
		Command: fmt.Sprintf(`powershell -ExecutionPolicy Bypass -File "%s" -Root "%s"`,
			script, root),
	}
}

// Locate looks for the script in a folder the user picked: either the folder
// that holds the repositories, or the repository itself.
func Locate(root string) Setup {
	root = strings.TrimSpace(root)
	if root == "" {
		return Setup{Reason: "no folder was given"}
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return Setup{Reason: fmt.Sprintf("%s cannot be used: %v", root, err)}
	}
	var tried []string
	for _, candidate := range scriptsOf(abs) {
		if exists(candidate) {
			return setupAt(candidate)
		}
		tried = append(tried, candidate)
	}
	return Setup{Reason: notFound(tried)}
}

// scriptsOf is where a folder keeps the script: the folder that holds the
// repositories, and the repository itself.
func scriptsOf(dir string) []string {
	return []string{
		filepath.Join(dir, "scripts", ScriptName),
		filepath.Join(dir, repoName, "scripts", ScriptName),
	}
}

// setupAt builds the setup for a script that exists. The root is the folder
// that holds the repositories, one level above the repository itself.
func setupAt(script string) Setup {
	repo := filepath.Dir(filepath.Dir(script))
	setup := Setup{Found: true, Root: repo, Script: script}
	if filepath.Base(repo) == repoName {
		setup.Root = filepath.Dir(repo)
		// The command BUILD.md documents, printed as a terminal would take
		// it: the repository's own folder, one level up to the root.
		setup.Command = `powershell -ExecutionPolicy Bypass -File .\scripts\verify-locally.ps1 -Root ..`
		return setup
	}
	setup.Command = fmt.Sprintf(`powershell -ExecutionPolicy Bypass -File "%s" -Root "%s"`,
		script, setup.Root)
	return setup
}

// starts is where the search begins: the executable's folder, then the working
// directory. Both are real answers: a double click starts in the build output,
// a terminal starts wherever the user is.
func starts() []string {
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, wd)
	}
	return dirs
}

func exists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// notFound names what was looked for, capped so the window can show it as one
// line instead of a hundred paths.
func notFound(tried []string) string {
	unique := make([]string, 0, len(tried))
	seen := map[string]bool{}
	for _, path := range tried {
		if seen[path] {
			continue
		}
		seen[path] = true
		unique = append(unique, path)
	}
	if len(unique) == 0 {
		return "the verification script was not found"
	}
	if len(unique) > 3 {
		unique = append(unique[:3], "...")
	}
	return "the verification script was not found; looked in " + strings.Join(unique, ", ")
}
