# Nebula - verifies what the workflows verify, without spending Actions minutes.
#
# Run on Windows in PowerShell (5.1 or 7), from this repository:
#   powershell -ExecutionPolicy Bypass -File .\scripts\verify-locally.ps1 -Root ..
#
# -Root is the folder that holds Nebula-Installer, Nebula-Launcher and
# Nebula-Client; the default is one level above this repository.
#
# -Only <id> runs one step instead of every step, and -Plan prints the step list
# as JSON and runs nothing. The installer's Verification screen uses both, so the
# window shows exactly this list and runs exactly these steps: there is no second
# copy of the checks, in Go or in JavaScript.
#
# What it needs beforehand:
#   * Go 1.26+ in PATH                          (go version; the Wails v2
#                                                release this module requires
#                                                declares go 1.26)
#   * JDK 8 and Gradle 2.14.1                     (for the client)
#   * MySQL, if the skins tests are wanted        (set SKINS_TEST_DSN)
#   * optionally govulncheck and gitleaks in PATH
#
# It deploys nothing, pushes nothing, merges nothing and does not touch main: it
# only runs the checks and prints PASS, FAIL or SKIP for each one. A step whose
# tool is missing is printed as SKIP, never as PASS, and the summary exits
# non-zero when a step that ran failed or when a required step could not run.
#
# Every step is data, so -Plan and -Only can never drift from what runs: the id
# is what -Only takes and what every marker carries, the name is what the
# summary table shows.
param(
    [string]$Root = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path,
    [string]$Only = "",
    [switch]$Plan
)

$ErrorActionPreference = "Continue"

# Have reports whether a tool is in PATH. An empty name means no requirement,
# so a step can exist without a tool of its own.
function Have {
    param([string]$Command)
    if (-not $Command) { return $true }
    return [bool](Get-Command $Command -ErrorAction SilentlyContinue)
}

# Quote writes one argument the way the step is shown: a path with a space stays
# readable in the output of the run and in the window.
function Quote {
    param([string]$Text)
    if ($Text -match '\s') { return '"' + $Text + '"' }
    return $Text
}

$steps = New-Object System.Collections.ArrayList

function Add-Step {
    param(
        [string]$Id,
        [string]$Name,
        [string]$Repo,
        [string]$Dir,
        [string]$Exe,
        [string[]]$Arguments = @(),
        [string]$NeedsEnv = "",
        [switch]$Required
    )

    # A step is available only when it could really run now: the tool is in
    # PATH, the folder it runs in exists and the environment it asks for is set.
    # Everything else is skipped with the reason, never passed.
    $reason = ""
    if (-not (Have $Exe)) {
        $reason = "$Exe is not in PATH"
    } elseif ($Dir -and -not (Test-Path -LiteralPath $Dir)) {
        $reason = "no folder at $Dir"
    } elseif ($NeedsEnv -and -not [Environment]::GetEnvironmentVariable($NeedsEnv)) {
        $reason = "`$env:$NeedsEnv is not set"
    }

    $command = $Exe
    foreach ($argument in $Arguments) { $command = $command + " " + (Quote $argument) }

    [void]$steps.Add([pscustomobject]@{
        id         = $Id
        name       = $Name
        repo       = $Repo
        dir        = $Dir
        exe        = $Exe
        args       = $Arguments
        command    = $command
        needsEnv   = $NeedsEnv
        required   = [bool]$Required
        available  = ($reason -eq "")
        skipReason = $reason
    })
}

$installer = Join-Path $Root "Nebula-Installer"
$launcher = Join-Path $Root "Nebula-Launcher"
$client = Join-Path $Root "Nebula-Client"
$serverExe = Join-Path $env:TEMP "nebula-server.exe"
$wailsCli = "github.com/wailsapp/wails/v2/cmd/wails@v2.17.1"

# ------------------------------------------------------------------ Go itself
Add-Step -Id "go-version" -Name "Go version (1.25.13 or newer)" -Exe "go" `
    -Arguments @("version") -Required

# ------------------------------------------------------------------ Installer
Add-Step -Id "installer-tidy" -Name "Installer: go mod tidy" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "go" -Arguments @("mod", "tidy")
Add-Step -Id "installer-vet" -Name "Installer: go vet" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "go" `
    -Arguments @("vet", "./internal/...", "./cmd/...", "./skins/...")
Add-Step -Id "installer-test" -Name "Installer: go test" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "go" `
    -Arguments @("test", "-count=1", "./internal/...", "./cmd/...")
Add-Step -Id "installer-server-build" -Name "Installer: server build" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "go" `
    -Arguments @("build", "-o", $serverExe, "./cmd/nebula-server")
Add-Step -Id "installer-wails-cli" -Name "Installer: Wails CLI" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "go" `
    -Arguments @("install", $wailsCli)
Add-Step -Id "installer-wails-build" -Name "Installer: wails build (windows/amd64)" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "wails" `
    -Arguments @("build", "-clean", "-platform", "windows/amd64")
Add-Step -Id "installer-skins-test" -Name "Installer: skins tests (real MySQL)" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "go" `
    -Arguments @("test", "-count=1", "./skins/...") -NeedsEnv "SKINS_TEST_DSN"
Add-Step -Id "installer-client-package" -Name "Installer: client package" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "wails" `
    -Arguments @("build", "-clean", "-platform", "windows/amd64", "-tags", "clientpackage") `
    -NeedsEnv "SKINS_TEST_DSN"
Add-Step -Id "installer-govulncheck-internal" -Name "Installer: govulncheck internal" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "govulncheck" -Arguments @("./internal/...")
Add-Step -Id "installer-govulncheck-skins" -Name "Installer: govulncheck skins" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "govulncheck" -Arguments @("./skins/...")
Add-Step -Id "installer-gitleaks" -Name "Installer: gitleaks (whole history)" `
    -Repo "Nebula-Installer" -Dir $installer -Exe "gitleaks" `
    -Arguments @("detect", "--no-banner", "--redact")

# ------------------------------------------------------------------- Launcher
Add-Step -Id "launcher-tidy" -Name "Launcher: go mod tidy" `
    -Repo "Nebula-Launcher" -Dir $launcher -Exe "go" -Arguments @("mod", "tidy")
Add-Step -Id "launcher-vet" -Name "Launcher: go vet" `
    -Repo "Nebula-Launcher" -Dir $launcher -Exe "go" `
    -Arguments @("vet", "./internal/...", "./cmd/...")
Add-Step -Id "launcher-test" -Name "Launcher: go test" `
    -Repo "Nebula-Launcher" -Dir $launcher -Exe "go" `
    -Arguments @("test", "-count=1", "./internal/...")
Add-Step -Id "launcher-wails-cli" -Name "Launcher: Wails CLI" `
    -Repo "Nebula-Launcher" -Dir $launcher -Exe "go" `
    -Arguments @("install", $wailsCli)
Add-Step -Id "launcher-wails-build" -Name "Launcher: wails build (windows/amd64)" `
    -Repo "Nebula-Launcher" -Dir $launcher -Exe "wails" `
    -Arguments @("build", "-clean", "-platform", "windows/amd64")
Add-Step -Id "launcher-govulncheck" -Name "Launcher: govulncheck" `
    -Repo "Nebula-Launcher" -Dir $launcher -Exe "govulncheck" -Arguments @("./internal/...")
Add-Step -Id "launcher-gitleaks" -Name "Launcher: gitleaks (whole history)" `
    -Repo "Nebula-Launcher" -Dir $launcher -Exe "gitleaks" `
    -Arguments @("detect", "--no-banner", "--redact")

# --------------------------------------------------------------------- Client
Add-Step -Id "client-gradle-build" -Name "Client: gradle build (JDK 8)" `
    -Repo "Nebula-Client" -Dir $client -Exe "gradle" `
    -Arguments @("build", "--no-daemon", "--console=plain")
Add-Step -Id "client-verify" -Name "Client: nebulaVerify" `
    -Repo "Nebula-Client" -Dir $client -Exe "gradle" `
    -Arguments @("nebulaVerify", "--no-daemon", "--console=plain")
Add-Step -Id "client-cosmetics" -Name "Client: nebulaCosmeticsCheck" `
    -Repo "Nebula-Client" -Dir $client -Exe "gradle" `
    -Arguments @("nebulaCosmeticsCheck", "--no-daemon", "--console=plain")
Add-Step -Id "client-brand-version" -Name "Client: checkBrandVersion" `
    -Repo "Nebula-Client" -Dir $client -Exe "gradle" `
    -Arguments @("checkBrandVersion", "--no-daemon", "--console=plain")
Add-Step -Id "client-gitleaks" -Name "Client: gitleaks (whole history)" `
    -Repo "Nebula-Client" -Dir $client -Exe "gitleaks" `
    -Arguments @("detect", "--no-banner", "--redact")

# The plan is what the window shows before anything runs: the same objects, with
# the same availability answers, so a button never promises a step that would be
# skipped. Only strings and booleans are written, never an array, because a
# single-element array does not survive ConvertTo-Json.
if ($Plan) {
    $planSteps = @($steps | ForEach-Object {
        [pscustomobject]@{
            id         = $_.id
            name       = $_.name
            repo       = $_.repo
            dir        = $_.dir
            command    = $_.command
            needsEnv   = $_.needsEnv
            required   = $_.required
            available  = $_.available
            skipReason = $_.skipReason
        }
    })
    [pscustomobject]@{
        version = 1
        root    = $Root
        steps   = $planSteps
    } | ConvertTo-Json -Depth 5
    exit 0
}

Write-Host "Nebula local verification"
Write-Host "root: $Root"

if (-not (Test-Path -LiteralPath $installer) -and
    -not (Test-Path -LiteralPath $launcher) -and
    -not (Test-Path -LiteralPath $client)) {
    Write-Host "No repository was found under $Root: expected Nebula-Installer, Nebula-Launcher or Nebula-Client." -ForegroundColor Red
    exit 1
}

if ($Only) {
    $selected = @($steps | Where-Object { $_.id -eq $Only })
    if ($selected.Count -eq 0) {
        Write-Host "No step has the id '$Only'." -ForegroundColor Red
        Write-Host ("Known ids: " + (($steps | ForEach-Object { $_.id }) -join ", "))
        exit 1
    }
} else {
    $selected = @($steps)
}

$results = New-Object System.Collections.ArrayList
$code = 0

foreach ($step in $selected) {
    Write-Host ""
    Write-Host ("=== " + $step.id) -ForegroundColor Cyan
    Write-Host ("    " + $step.name)
    Write-Host ("    $ " + $step.command)

    $result = "SKIP"
    $exit = 0
    $note = $step.skipReason

    $canRun = [bool]$step.available
    if ($canRun -and $step.dir -and -not (Test-Path -LiteralPath $step.dir)) {
        # The folder vanished between the plan and the run: the step is
        # skipped with the real reason instead of being run somewhere else.
        $canRun = $false
        $note = "no folder at " + $step.dir
    }

    if ($canRun) {
        if ($step.dir) { Push-Location -LiteralPath $step.dir }
        try {
            # The arguments are splatted, so a quoted path stays one argument.
            $arguments = @($step.args)
            & $step.exe @arguments
            $exit = $LASTEXITCODE
            if ($null -eq $exit) { $exit = 0 }
            if ($exit -eq 0) {
                $result = "PASS"
            } else {
                $result = "FAIL"
            }
            $note = ""
        } catch {
            # A tool that vanished between the plan and the run is a failure of
            # the step, never a pass.
            $result = "FAIL"
            $exit = 1
            $note = $_.Exception.Message
            Write-Host $note -ForegroundColor Red
        } finally {
            if ($step.dir) { Pop-Location }
        }
    }

    if ($result -eq "PASS") {
        Write-Host ("--- PASS: " + $step.id) -ForegroundColor Green
    } elseif ($result -eq "FAIL") {
        Write-Host ("--- FAIL: " + $step.id + " (exit " + $exit + ")") -ForegroundColor Red
    } else {
        Write-Host ("--- SKIP: " + $step.id + " (" + $note + ")") -ForegroundColor Yellow
    }

    [void]$results.Add([pscustomobject]@{
        name   = $step.name
        id     = $step.id
        result = $result
        exit   = $exit
        note   = $note
    })

    if ($result -eq "FAIL") { $code = 1 }
    # A required step that could not run verifies nothing, so it fails the run:
    # a missing toolchain is not a reason to call the repository verified.
    if ($result -eq "SKIP" -and $step.required) { $code = 1 }
}

Write-Host ""
Write-Host "================ SUMMARY" -ForegroundColor Cyan
$results | Format-Table -AutoSize -Property name, id, result, exit | Out-String -Width 200 | Write-Host

$passed = @($results | Where-Object { $_.result -eq "PASS" })
$failed = @($results | Where-Object { $_.result -eq "FAIL" })
$skipped = @($results | Where-Object { $_.result -eq "SKIP" })

Write-Host ("passed: " + $passed.Count + "  failed: " + $failed.Count + "  skipped: " + $skipped.Count)
if ($failed.Count -gt 0) {
    Write-Host ("FAILED steps: " + $failed.Count) -ForegroundColor Red
}
if ($skipped.Count -gt 0) {
    Write-Host "Skipped steps stay unverified: they did not run, and they are not passes." -ForegroundColor Yellow
}
if ($code -ne 0) { exit $code }

Write-Host "Every step that ran passed." -ForegroundColor Green
exit 0
