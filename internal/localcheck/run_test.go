package localcheck

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestTheParserReportsOnlyWhatTheMarkersSay(t *testing.T) {
	parser := newParser()
	lines := []string{
		"Nebula local verification",
		"root: C:\\Projects\\Nebula",
		"",
		"=== installer-test",
		"    Installer: go test",
		"    $ go test -count=1 ./internal/... ./cmd/...",
		"ok  github.com/nebula-client/installer/internal/installer  1.284s",
		"--- PASS: installer-test",
		"=== installer-skins-test",
		"--- SKIP: installer-skins-test ($env:SKINS_TEST_DSN is not set)",
		"=== installer-gitleaks",
		"--- FAIL: installer-gitleaks (exit 3)",
	}

	reported := 0
	for _, line := range lines {
		if _, ok := parser.record(line); ok {
			reported++
		}
	}
	if reported != 6 {
		t.Fatalf("reported %d status changes, want 6", reported)
	}

	want := []StepResult{
		{ID: "installer-test", Status: StatusPassed},
		{ID: "installer-skins-test", Status: StatusSkipped},
		{ID: "installer-gitleaks", Status: StatusFailed, Exit: 3},
	}
	if got := parser.results(false); !reflect.DeepEqual(got, want) {
		t.Fatalf("results = %+v, want %+v", got, want)
	}
}

func TestAStepThatNeverReportedIsNotAPass(t *testing.T) {
	unfinished := newParser()
	unfinished.record("=== installer-test")
	steps := unfinished.results(false)
	if len(steps) != 1 || steps[0].Status != StatusUnfinished {
		t.Fatalf("steps = %+v, want one unfinished step", steps)
	}

	stopped := newParser()
	stopped.record("=== installer-test")
	steps = stopped.results(true)
	if len(steps) != 1 || steps[0].Status != StatusStopped {
		t.Fatalf("steps = %+v, want one stopped step", steps)
	}
}

func TestAStepIsReportedInTheOrderItStarted(t *testing.T) {
	parser := newParser()
	parser.record("=== installer-gitleaks")
	parser.record("--- SKIP: installer-gitleaks (gitleaks is not in PATH)")
	parser.record("=== go-version")
	parser.record("--- PASS: go-version")

	steps := parser.results(false)
	if len(steps) != 2 {
		t.Fatalf("steps = %+v, want two", steps)
	}
	if steps[0].ID != "installer-gitleaks" || steps[1].ID != "go-version" {
		t.Fatalf("order = %s, %s", steps[0].ID, steps[1].ID)
	}
}

func TestSummaryCountsSkippedApartFromPassed(t *testing.T) {
	summary := summarise([]StepResult{
		{ID: "a", Status: StatusPassed},
		{ID: "b", Status: StatusSkipped},
		{ID: "c", Status: StatusFailed, Exit: 2},
		{ID: "d", Status: StatusUnfinished},
	})
	want := Summary{Steps: 4, Passed: 1, Failed: 1, Skipped: 1}
	if summary != want {
		t.Fatalf("summary = %+v, want %+v", summary, want)
	}
}

func TestExitMarkersAreRead(t *testing.T) {
	if code, ok := exitValue("--- EXIT: 7"); !ok || code != 7 {
		t.Fatalf("exitValue = %d/%t, want 7/true", code, ok)
	}
	if _, ok := exitValue("--- PASS: installer-test"); ok {
		t.Fatal("a PASS marker was read as an exit")
	}
	if code := exitCodeOf("installer-gitleaks (exit 3)"); code != 3 {
		t.Fatalf("exitCodeOf = %d, want 3", code)
	}
	if code := exitCodeOf("installer-gitleaks"); code != 0 {
		t.Fatalf("exitCodeOf without a code = %d, want 0", code)
	}
}

func TestRunWithoutPowerShellSaysWhichHostItNeeds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows carries PowerShell, so there is a host to find")
	}
	setup := Setup{
		Found:  true,
		Root:   t.TempDir(),
		Script: filepath.Join(t.TempDir(), ScriptName),
	}
	runner := NewRunner(setup, nil)

	res, err := runner.Run(context.Background(), "", func(string) {}, nil)
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
	if res.Error == "" {
		t.Fatal("a run that could not start carries no reason")
	}
	if runner.Running() {
		t.Fatal("the runner stayed busy after a run that never started")
	}
	if setup := runner.Setup(); setup.Script == "" {
		t.Fatal("the runner forgot its setup")
	}
}
