package localcheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// planTimeout bounds the plan call: it reads the script and prints a list, so a
// call that takes longer has failed rather than produced a plan.
const planTimeout = 90 * time.Second

// planVersion is the layout of the plan this package understands. The script
// prints it, so a script that speaks a newer layout is refused instead of being
// half understood.
const planVersion = 1

// Plan is the step list the script prints with -Plan.
type Plan struct {
	Version int    `json:"version"`
	Root    string `json:"root"`
	Steps   []Step `json:"steps"`
}

// Step is one check. Available is the script's own answer for right now: it is
// false when a tool is missing, and SkipReason then says which one.
type Step struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Repo       string `json:"repo"`
	Dir        string `json:"dir"`
	Command    string `json:"command"`
	NeedsEnv   string `json:"needsEnv"`
	Required   bool   `json:"required"`
	Available  bool   `json:"available"`
	SkipReason string `json:"skipReason"`
}

// ReadPlan asks the script for its own step list.
func ReadPlan(ctx context.Context, setup Setup) (*Plan, error) {
	if !setup.Found {
		return nil, errors.New(setup.Reason)
	}
	runCtx, cancel := context.WithTimeout(ctx, planTimeout)
	defer cancel()

	cmd, err := command(runCtx, setup, "", true)
	if err != nil {
		return nil, err
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if text := strings.TrimSpace(string(out)); text != "" {
			return nil, fmt.Errorf("the script did not answer: %v: %s", err, tail(text, 2))
		}
		return nil, fmt.Errorf("the script did not answer: %w", err)
	}
	return ParsePlan(out)
}

// ParsePlan reads the JSON object the script prints. The object is found inside
// the output rather than taken as the whole of it, because Windows PowerShell
// may print a warning line of its own before it.
func ParsePlan(out []byte) (*Plan, error) {
	text := string(out)
	open := strings.Index(text, "{")
	end := strings.LastIndex(text, "}")
	if open < 0 || end <= open {
		return nil, fmt.Errorf("the script printed no plan: %s", snippet(text))
	}
	var plan Plan
	if err := json.Unmarshal([]byte(text[open:end+1]), &plan); err != nil {
		return nil, fmt.Errorf("the plan the script printed cannot be read: %v", err)
	}
	if plan.Version != planVersion {
		return nil, fmt.Errorf("the plan speaks layout %d, this build reads %d",
			plan.Version, planVersion)
	}
	if len(plan.Steps) == 0 {
		return nil, errors.New("the plan the script printed has no steps")
	}
	for _, step := range plan.Steps {
		if strings.TrimSpace(step.ID) == "" || strings.TrimSpace(step.Name) == "" {
			return nil, errors.New("the plan the script printed has a step without an id or a name")
		}
	}
	return &plan, nil
}

// command builds the PowerShell process that runs the script.
func command(ctx context.Context, setup Setup, only string, plan bool) (*exec.Cmd, error) {
	if setup.Script == "" {
		return nil, errors.New(setup.Reason)
	}
	host, err := powershell()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, host, "-NoProfile", "-NonInteractive",
		"-ExecutionPolicy", "Bypass", "-Command", scriptText(setup, only, plan))
	cmd.Dir = filepath.Dir(setup.Script)
	// If the script is killed while a tool it started holds the pipe, Wait
	// still returns instead of waiting for that tool for ever.
	cmd.WaitDelay = 5 * time.Second
	harden(cmd)
	return cmd, nil
}

// scriptText is what PowerShell is asked to run: the script, with every stream
// it writes merged into stdout.
//
// Write-Host writes to the information stream, which a plain redirect does not
// carry, so the call is followed by *>&1 and every record is written out
// explicitly. Without that, the window would show nothing at all while the
// checks ran.
func scriptText(setup Setup, only string, plan bool) string {
	call := "& " + psQuote(setup.Script) + " -Root " + psQuote(setup.Root)
	if only != "" {
		call += " -Only " + psQuote(only)
	}
	if plan {
		call += " -Plan"
	}
	return strings.Join([]string{
		"$ProgressPreference = 'SilentlyContinue'",
		"[Console]::OutputEncoding = [System.Text.Encoding]::UTF8",
		"$OutputEncoding = [System.Text.Encoding]::UTF8",
		call + " *>&1 | ForEach-Object { [Console]::Out.WriteLine($_) }",
		"$code = $LASTEXITCODE",
		"if ($null -eq $code) { $code = 0 }",
		"[Console]::Out.WriteLine('" + markExit + "' + $code)",
		"exit $code",
	}, "; ")
}

// psQuote writes a PowerShell single-quoted string: the only character that
// needs escaping is the quote itself, which is doubled.
func psQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", "''") + "'"
}

// powershell finds the host that can run the script. It is Windows PowerShell,
// which ships with Windows.
func powershell() (string, error) {
	if runtime.GOOS != "windows" {
		return "", ErrUnsupported
	}
	for _, name := range []string{"powershell.exe", "pwsh.exe"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("powershell.exe was not found in PATH")
}

// tail keeps the last n non-empty lines of a message, so an error the window
// shows stays one sentence.
func tail(text string, n int) string {
	lines := strings.Split(text, "\n")
	kept := make([]string, 0, n)
	for i := len(lines) - 1; i >= 0 && len(kept) < n; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		kept = append([]string{line}, kept...)
	}
	return strings.Join(kept, " | ")
}

// snippet keeps the start of a message, so a screen never shows a wall of text.
// It cuts between characters, never inside one: a path with a name outside
// ASCII must stay readable.
func snippet(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= 200 {
		return text
	}
	return string(runes[:200]) + "..."
}
