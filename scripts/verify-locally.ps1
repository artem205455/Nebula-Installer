<#
.SYNOPSIS
    Runs the checks this machine can run, without a runner and without GitHub.

.DESCRIPTION
    The same commands `.github/workflows/self-hosted.yml` runs, in the working
    tree you already have. Every result is printed as PASS, FAIL or SKIP.

    SKIP means the check did not run and is NOT a pass: a missing gcc, a missing
    Java 8 or a missing repository produces SKIP, never PASS. The script exits 1
    if any check FAILED.

    Nothing here reads a secret, a `.env` file or a key, and nothing contacts
    GitHub. Fixtures are written under the system's temporary folder.

.PARAMETER Root
    The folder that holds Nebula-Installer, Nebula-Launcher and Nebula-Client.
    The default is two levels above this script.

.PARAMETER IncludeBuild
    Also run the Wails and Gradle builds. They are the slow, memory-hungry part,
    so they are opt-in: the default runs only the fast checks.

.PARAMETER IncludeSecurity
    Also run govulncheck and gitleaks. Both download their tool through
    `go run`, which needs network access the first time.

.EXAMPLE
    powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify-locally.ps1

.EXAMPLE
    powershell -NoProfile -ExecutionPolicy Bypass -File .\scripts\verify-locally.ps1 -IncludeBuild -IncludeSecurity
#>
param(
    [string]$Root = '',
    [switch]$IncludeBuild,
    [switch]$IncludeSecurity
)

$ErrorActionPreference = 'Continue'
$script:results = @()

function Note([string]$name, [string]$status, [string]$detail) {
    $script:results += [pscustomobject]@{ Check = $name; Status = $status; Detail = $detail }
    $line = '{0,-5} {1,-46} {2}' -f $status, $name, $detail
    switch ($status) {
        'FAIL' { Write-Host $line -ForegroundColor Red }
        'PASS' { Write-Host $line -ForegroundColor Green }
        default { Write-Host $line -ForegroundColor Yellow }
    }
}

# Runs one command line in one repository and records its real exit code.
function Invoke-Check([string]$name, [string]$directory, [scriptblock]$block) {
    if (-not (Test-Path -LiteralPath $directory)) {
        Note $name 'SKIP' "not checked out: $directory"
        return
    }
    Push-Location -LiteralPath $directory
    try {
        & $block
        if ($LASTEXITCODE -eq 0) {
            Note $name 'PASS' ''
        } else {
            Note $name 'FAIL' "exit code $LASTEXITCODE"
        }
    } catch {
        Note $name 'FAIL' $_.Exception.Message
    } finally {
        Pop-Location
    }
}

if ([string]::IsNullOrWhiteSpace($Root)) {
    $Root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..\..')).Path
}
$Root = (Resolve-Path -LiteralPath $Root).Path
Write-Host "repositories under $Root"
Write-Host ''

$installer = Join-Path $Root 'Nebula-Installer'
$launcher = Join-Path $Root 'Nebula-Launcher'
$client = Join-Path $Root 'Nebula-Client'

$hasGo = $null -ne (Get-Command go -ErrorAction SilentlyContinue)
$hasGcc = $null -ne (Get-Command gcc -ErrorAction SilentlyContinue)
$hasWails = $null -ne (Get-Command wails -ErrorAction SilentlyContinue)
$hasGradle = $null -ne (Get-Command gradle -ErrorAction SilentlyContinue)

$javaIs8 = $false
if ($null -ne (Get-Command java -ErrorAction SilentlyContinue)) {
    $printed = (& java -version 2>&1) -join "`n"
    $javaIs8 = $printed -match 'version "1\.8'
}

if (-not $hasGo) {
    Note 'go toolchain' 'SKIP' 'go is not on PATH'
} else {
    & go version

    foreach ($repository in @(
        @{ Name = 'installer'; Path = $installer; Packages = './internal/... ./cmd/...' },
        @{ Name = 'launcher'; Path = $launcher; Packages = './internal/...' })) {

        $label = $repository.Name
        $path = $repository.Path
        $packages = $repository.Packages

        Invoke-Check "$label`: go vet" $path { Invoke-Expression "go vet $packages" }
        Invoke-Check "$label`: go test" $path { Invoke-Expression "go test -count=1 $packages" }

        if (-not $hasGcc) {
            # The race detector needs cgo, and cgo on Windows needs gcc.
            Note "$label`: go test -race" 'SKIP' 'no gcc on PATH (the race detector needs cgo)'
        } else {
            Invoke-Check "$label`: go test -race" $path {
                $env:CGO_ENABLED = '1'
                Invoke-Expression "go test -race -count=1 $packages"
            }
        }
    }

    Invoke-Check 'installer: Windows-only packages' $installer {
        go test -count=1 ./internal/uninstall ./internal/shortcut ./internal/paths ./internal/brandicon
    }

    if (-not $IncludeSecurity) {
        Note 'installer: govulncheck' 'SKIP' 'pass -IncludeSecurity'
        Note 'launcher: govulncheck' 'SKIP' 'pass -IncludeSecurity'
        Note 'installer: gitleaks (tree)' 'SKIP' 'pass -IncludeSecurity'
        Note 'launcher: gitleaks (tree)' 'SKIP' 'pass -IncludeSecurity'
        Note 'client: gitleaks (tree)' 'SKIP' 'pass -IncludeSecurity'
    } else {
        Invoke-Check 'installer: govulncheck' $installer {
            go run golang.org/x/vuln/cmd/govulncheck@latest ./...
        }
        Invoke-Check 'launcher: govulncheck' $launcher {
            go run golang.org/x/vuln/cmd/govulncheck@latest ./...
        }
        # `dir` scans the working tree. The history scan is the workflow's job:
        # it needs a full clone, which is not what a working tree may be.
        foreach ($repository in @(
            @{ Name = 'installer'; Path = $installer },
            @{ Name = 'launcher'; Path = $launcher },
            @{ Name = 'client'; Path = $client })) {
            Invoke-Check "$($repository.Name): gitleaks (tree)" $repository.Path {
                go run github.com/zricethezav/gitleaks/v8@v8.30.1 dir . --no-banner --redact
            }
        }
    }
}

if (-not $javaIs8) {
    Note 'client: gradle checks' 'SKIP' 'no Java 8 on PATH (1.8.x is required)'
} elseif (-not $hasGradle) {
    Note 'client: gradle checks' 'SKIP' 'gradle is not on PATH'
} else {
    Invoke-Check 'client: brand version' $client { gradle checkBrandVersion --no-daemon --console=plain }
    Invoke-Check 'client: cosmetics' $client { gradle nebulaCosmeticsCheck --no-daemon --console=plain }
    Invoke-Check 'client: structural checks' $client { gradle nebulaVerify --no-daemon --console=plain }
    if ($IncludeBuild) {
        Invoke-Check 'client: build' $client { gradle build --no-daemon --console=plain }
    } else {
        Note 'client: build' 'SKIP' 'pass -IncludeBuild'
    }
}

if (-not $hasWails) {
    Note 'installer: wails build' 'SKIP' 'wails is not on PATH'
    Note 'launcher: wails build' 'SKIP' 'wails is not on PATH'
} elseif (-not $IncludeBuild) {
    Note 'installer: wails build' 'SKIP' 'pass -IncludeBuild'
    Note 'launcher: wails build' 'SKIP' 'pass -IncludeBuild'
} else {
    Invoke-Check 'installer: wails build' $installer { wails build -clean -platform windows/amd64 }
    Invoke-Check 'launcher: wails build' $launcher { wails build -clean -platform windows/amd64 }
}

Write-Host ''
$passed = @($script:results | Where-Object { $_.Status -eq 'PASS' }).Count
$failed = @($script:results | Where-Object { $_.Status -eq 'FAIL' }).Count
$skipped = @($script:results | Where-Object { $_.Status -eq 'SKIP' }).Count
Write-Host ("PASS {0}   FAIL {1}   SKIP {2}   (a SKIP is not a pass)" -f $passed, $failed, $skipped)

if ($failed -gt 0) { exit 1 }
exit 0
