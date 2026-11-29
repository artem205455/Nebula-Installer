package localcheck

import (
	"strings"
	"testing"
)

// planOutput is what the script prints for -Plan, cut down to two steps: one
// that can run and one that cannot, which is the pair the screen must tell
// apart.
const planOutput = `{
  "version": 1,
  "root": "C:\\Projects\\Nebula",
  "steps": [
    {
      "id": "installer-test",
      "name": "Installer: go test",
      "repo": "Nebula-Installer",
      "dir": "C:\\Projects\\Nebula\\Nebula-Installer",
      "command": "go test -count=1 ./internal/... ./cmd/...",
      "needsEnv": "",
      "required": false,
      "available": true,
      "skipReason": ""
    },
    {
      "id": "installer-skins-test",
      "name": "Installer: skins tests (real MySQL)",
      "repo": "Nebula-Installer",
      "dir": "C:\\Projects\\Nebula\\Nebula-Installer",
      "command": "go test -count=1 ./skins/...",
      "needsEnv": "SKINS_TEST_DSN",
      "required": false,
      "available": false,
      "skipReason": "$env:SKINS_TEST_DSN is not set"
    }
  ]
}`

func TestParsePlanReadsWhatTheScriptPrints(t *testing.T) {
	plan, err := ParsePlan([]byte(planOutput))
	if err != nil {
		t.Fatalf("ParsePlan: %v", err)
	}
	if plan.Version != planVersion {
		t.Fatalf("version = %d, want %d", plan.Version, planVersion)
	}
	if len(plan.Steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(plan.Steps))
	}
	if got := plan.Steps[0].Command; got != "go test -count=1 ./internal/... ./cmd/..." {
		t.Fatalf("command = %q", got)
	}
	if !plan.Steps[0].Available || plan.Steps[0].SkipReason != "" {
		t.Fatalf("a step that can run was read as skipped: %+v", plan.Steps[0])
	}
	if plan.Steps[1].Available {
		t.Fatalf("a step without its environment was read as available: %+v", plan.Steps[1])
	}
	if plan.Steps[1].NeedsEnv != "SKINS_TEST_DSN" {
		t.Fatalf("needsEnv = %q", plan.Steps[1].NeedsEnv)
	}
	if plan.Steps[1].SkipReason == "" {
		t.Fatal("a step that cannot run carries no reason")
	}
}

func TestParsePlanFindsTheObjectAfterAWarning(t *testing.T) {
	out := "WARNING: The module could not be loaded\r\n" + planOutput + "\r\n--- EXIT: 0\r\n"

	plan, err := ParsePlan([]byte(out))
	if err != nil {
		t.Fatalf("ParsePlan: %v", err)
	}
	if len(plan.Steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(plan.Steps))
	}
}

func TestParsePlanRefusesAnotherLayout(t *testing.T) {
	out := strings.Replace(planOutput, `"version": 1`, `"version": 2`, 1)
	if _, err := ParsePlan([]byte(out)); err == nil {
		t.Fatal("a plan of another layout was accepted")
	}
}

func TestParsePlanRefusesAnEmptyList(t *testing.T) {
	if _, err := ParsePlan([]byte(`{"version": 1, "root": "C:\\x", "steps": []}`)); err == nil {
		t.Fatal("a plan without steps was accepted")
	}
}

func TestParsePlanRefusesAStepWithoutAnID(t *testing.T) {
	out := `{"version": 1, "root": "C:\\x", "steps": [
		{"id": "", "name": "Installer: go test", "command": "go test"}
	]}`
	if _, err := ParsePlan([]byte(out)); err == nil {
		t.Fatal("a step without an id was accepted")
	}
}

func TestParsePlanRefusesChatterOnly(t *testing.T) {
	if _, err := ParsePlan([]byte("the script printed nothing useful")); err == nil {
		t.Fatal("output without a plan was accepted")
	}
}

func TestScriptTextMergesEveryStream(t *testing.T) {
	setup := Setup{
		Found:  true,
		Root:   `C:\Projects\Nebula`,
		Script: `C:\Projects\Nebula\Nebula-Installer\scripts\verify-locally.ps1`,
	}

	text := scriptText(setup, "", false)
	for _, want := range []string{
		// Every stream has to reach stdout: Write-Host writes to the
		// information stream, which a plain redirect does not carry.
		"*>&1",
		"[Console]::Out.WriteLine($_)",
		"[Console]::OutputEncoding = [System.Text.Encoding]::UTF8",
		"& 'C:\\Projects\\Nebula\\Nebula-Installer\\scripts\\verify-locally.ps1'",
		"-Root 'C:\\Projects\\Nebula'",
		markExit,
		"exit $code",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("the command does not carry %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "-Only") {
		t.Fatal("a whole run carries an -Only filter")
	}
	if strings.Contains(text, "-Plan") {
		t.Fatal("a run carries -Plan")
	}

	if only := scriptText(setup, "installer-test", false); !strings.Contains(only, "-Only 'installer-test'") {
		t.Fatalf("the step filter is missing:\n%s", only)
	}
	if plan := scriptText(setup, "", true); !strings.Contains(plan, " -Plan") {
		t.Fatalf("the plan flag is missing:\n%s", plan)
	}
}

func TestQuoteDoublesASingleQuote(t *testing.T) {
	if got, want := psQuote(`C:\a b'); Get-Process`), `'C:\a b''); Get-Process'`; got != want {
		t.Fatalf("psQuote = %q, want %q", got, want)
	}
}

func TestScriptTextQuotesAPathWithAQuote(t *testing.T) {
	setup := Setup{Found: true, Root: `C:\it's`, Script: `C:\it's\scripts\verify-locally.ps1`}

	text := scriptText(setup, "", false)
	if strings.Contains(text, `-Root 'C:\it's'`) {
		t.Fatalf("a quote in a path ends the string:\n%s", text)
	}
	if !strings.Contains(text, `-Root 'C:\it''s'`) {
		t.Fatalf("a quote in a path is not doubled:\n%s", text)
	}
}
