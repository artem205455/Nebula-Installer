<#
.NOTES
    A machine-wide lock for Nebula CI on one Windows PC.

    GitHub Actions concurrency groups are scoped to one repository, so three
    identical group names in three repositories do NOT serialize anything.
    A named Windows Mutex is kernel-object scoped to the machine and is
    therefore the mechanism that actually prevents two heavy builds from
    running at the same time.

    Usage (from .github/workflows/self-hosted.yml):

        powershell -NoProfile -ExecutionPolicy Bypass \
          -File .github/scripts/nebula-ci-lock.ps1 -Action acquire -Seconds 5400
        powershell -NoProfile -ExecutionPolicy Bypass \
          -File .github/scripts/nebula-ci-lock.ps1 -Action release

    The lock is held by a background process. GitHub terminates a job's
    processes when the job ends, which releases the Mutex even on cancel or
    timeout. The `-Action probe` switch checks the name without taking it and
    returns 0 when it is available, 1 when it is held.

    Nothing here reads secrets, contacts GitHub or changes a repository.
#>
param(
    [Parameter(Mandatory = $true)]
    [ValidateSet('acquire', 'release', 'probe')]
    [string]$Action,
    [int]$Seconds = 5400
)

$ErrorActionPreference = 'Stop'
$mutexName = 'Global\NebulaSelfHostedCI'

# The worker must live in a separate process: a Mutex is released when the
# owning process exits, which is exactly the cleanup a cancelled job needs.
$worker = Join-Path $PSScriptRoot 'nebula-ci-lock-worker.ps1'
if (-not (Test-Path -LiteralPath $worker)) {
    throw "the lock worker is missing: $worker"
}

switch ($Action) {
    'probe' {
        $created = $false
        $mutex = $null
        try {
            $mutex = [System.Threading.Mutex]::new($false, $mutexName, [ref]$created)
            # TryWaitOne(0) succeeds only while nobody else holds it.
            if ($mutex.WaitOne(0)) {
                $mutex.ReleaseMutex()
                Write-Host 'nebula-ci-lock: available'
                exit 0
            }
            Write-Host 'nebula-ci-lock: held by another build'
            exit 1
        } catch [System.Threading.AbandonedMutexException] {
            # A previous job was killed while holding it. The OS gives us
            # ownership here; release it so the next caller can proceed.
            if ($null -ne $mutex) { $mutex.ReleaseMutex() }
            Write-Host 'nebula-ci-lock: released an abandoned lock'
            exit 0
        } finally {
            if ($null -ne $mutex) { $mutex.Dispose() }
        }
    }
    'acquire' {
        if ($Seconds -lt 60 -or $Seconds -gt 21600) {
            throw "-Seconds must be between 60 and 21600"
        }
        $p = Start-Process -FilePath 'powershell.exe' -PassThru -WindowStyle Hidden `
            -ArgumentList @(
                '-NoProfile', '-ExecutionPolicy', 'Bypass',
                '-File', ('"' + $worker + '"'),
                '-MutexName', ('"' + $mutexName + '"'),
                '-Seconds', $Seconds
            )
        # Give the worker a moment to report whether it got the Mutex.
        $deadline = (Get-Date).AddSeconds(30)
        do {
            Start-Sleep -Milliseconds 250
            if ($p.HasExited) {
                throw "nebula-ci-lock: the worker exited with code $($p.ExitCode) before acquiring the lock"
            }
            $stateFile = Join-Path $env:TEMP 'nebula-ci-lock.state'
            if (Test-Path -LiteralPath $stateFile) {
                $state = Get-Content -LiteralPath $stateFile -Raw
                if ($state -match '^ACQUIRED') {
                    $pidFile = Join-Path $env:TEMP 'nebula-ci-lock.pid'
                    Set-Content -LiteralPath $pidFile -Value $p.Id -Encoding ascii
                    Write-Host "nebula-ci-lock: acquired (worker pid $($p.Id))"
                    exit 0
                }
                if ($state -match '^TIMEOUT') {
                    Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
                    throw 'nebula-ci-lock: another build holds the lock'
                }
            }
        } while ((Get-Date) -lt $deadline)
        Stop-Process -Id $p.Id -Force -ErrorAction SilentlyContinue
        throw 'nebula-ci-lock: the worker did not report within 30 seconds'
    }
    'release' {
        $pidFile = Join-Path $env:TEMP 'nebula-ci-lock.pid'
        if (-not (Test-Path -LiteralPath $pidFile)) {
            Write-Host 'nebula-ci-lock: no worker recorded for this job'
            exit 0
        }
        $workerPid = [int](Get-Content -LiteralPath $pidFile -Raw).Trim()
        $process = Get-Process -Id $workerPid -ErrorAction SilentlyContinue
        if ($null -ne $process) {
            Stop-Process -Id $workerPid -Force
            Write-Host "nebula-ci-lock: released (worker pid $workerPid)"
        } else {
            Write-Host "nebula-ci-lock: worker $workerPid is already gone"
        }
        Remove-Item -LiteralPath $pidFile -Force -ErrorAction SilentlyContinue
        $stateFile = Join-Path $env:TEMP 'nebula-ci-lock.state'
        Remove-Item -LiteralPath $stateFile -Force -ErrorAction SilentlyContinue
    }
}
