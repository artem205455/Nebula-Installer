<#
.SYNOPSIS
    The machine-wide lock for Nebula CI on one Windows PC.

.DESCRIPTION
    GitHub Actions `concurrency` groups belong to a single repository, so three
    workflows carrying the same group name do not queue behind each other. A
    named Windows Mutex does: it is a kernel object, it is visible from every
    session of the machine, and Windows releases it when the process that owns it
    exits — including when a runner kills a cancelled job's process tree.

    The Mutex is therefore held by a background worker process, started by
    `-Action acquire` and stopped by `-Action release`: a Mutex owned by a step
    that has already exited would be released with it.

    `-Action probe` answers the question the guide asks after a run: is the lock
    free now? It exits 0 when it is.

.PARAMETER Seconds
    How long the worker holds the lock at most. It must be longer than the job's
    own `timeout-minutes`, or the lock could expire under a running build.

.PARAMETER WaitSeconds
    How long the worker waits for the lock when another build holds it. The
    workflow fails rather than waiting silently for hours: a second build on one
    machine belongs in the runner's queue, not in a lock.

.NOTES
    Nothing here reads a secret, contacts GitHub, or changes a repository.
#>
param(
    [ValidateSet('acquire', 'release', 'probe')]
    [string]$Action = 'acquire',
    [int]$Seconds = 14400,
    [int]$WaitSeconds = 60
)

$ErrorActionPreference = 'Stop'

$mutexName = 'Global\NebulaSelfHostedCI'
$temp = [System.IO.Path]::GetTempPath()
$stateFile = Join-Path $temp 'nebula-ci-lock.state'
$pidFile = Join-Path $temp 'nebula-ci-lock.pid'

function Stop-With([int]$code, [string]$message) {
    Write-Host $message
    exit $code
}

switch ($Action) {
    'probe' {
        $created = $false
        $mutex = $null
        try {
            $mutex = [System.Threading.Mutex]::new($false, $mutexName, [ref]$created)
            $free = $false
            try {
                $free = $mutex.WaitOne(0)
            } catch [System.Threading.AbandonedMutexException] {
                # The previous owner died while holding it. Windows hands that
                # ownership to us, so the lock is free once it is let go.
                $free = $true
            }
            if ($free) {
                $mutex.ReleaseMutex()
                Stop-With 0 'nebula-ci-lock: available'
            }
            Stop-With 1 'nebula-ci-lock: held by another build'
        } finally {
            if ($null -ne $mutex) { $mutex.Dispose() }
        }
    }

    'acquire' {
        if ($Seconds -lt 600 -or $Seconds -gt 21600) {
            throw '-Seconds must be between 600 and 21600'
        }
        $worker = Join-Path $PSScriptRoot 'nebula-ci-lock-worker.ps1'
        if (-not (Test-Path -LiteralPath $worker)) {
            throw "the lock worker is missing: $worker"
        }

        # A state file left behind by an earlier run says nothing about this one.
        Remove-Item -LiteralPath $stateFile -Force -ErrorAction SilentlyContinue

        $arguments = @(
            '-NoProfile', '-ExecutionPolicy', 'Bypass',
            '-File', ('"' + $worker + '"'),
            '-MutexName', ('"' + $mutexName + '"'),
            '-Seconds', $Seconds,
            '-WaitSeconds', $WaitSeconds,
            '-StateFile', ('"' + $stateFile + '"')
        )
        $process = Start-Process -FilePath 'powershell.exe' -WindowStyle Hidden -PassThru -ArgumentList $arguments

        $deadline = (Get-Date).AddSeconds($WaitSeconds + 30)
        do {
            Start-Sleep -Milliseconds 250

            if ($process.HasExited) {
                $state = ''
                if (Test-Path -LiteralPath $stateFile) {
                    $state = (Get-Content -LiteralPath $stateFile -Raw).Trim()
                }
                Stop-With $process.ExitCode ("nebula-ci-lock: the worker exited with code " +
                    $process.ExitCode + " " + $state)
            }

            if (Test-Path -LiteralPath $stateFile) {
                $state = (Get-Content -LiteralPath $stateFile -Raw).Trim()
                if ($state -eq 'ACQUIRED') {
                    Set-Content -LiteralPath $pidFile -Value $process.Id -Encoding ascii
                    Stop-With 0 "nebula-ci-lock: acquired (worker pid $($process.Id))"
                }
                if ($state -eq 'TIMEOUT') {
                    if (-not $process.HasExited) {
                        Stop-Process -Id $process.Id -Force -ErrorAction SilentlyContinue
                    }
                    Stop-With 2 'nebula-ci-lock: another Nebula CI build holds this machine'
                }
            }
        } while ((Get-Date) -lt $deadline)

        if (-not $process.HasExited) {
            Stop-Process -Id $process.Id -Force -ErrorAction SilentlyContinue
        }
        Stop-With 3 'nebula-ci-lock: the worker did not report within its wait'
    }

    'release' {
        if (-not (Test-Path -LiteralPath $pidFile)) {
            Stop-With 0 'nebula-ci-lock: this job recorded no worker'
        }
        $workerPid = 0
        [void][int]::TryParse((Get-Content -LiteralPath $pidFile -Raw).Trim(), [ref]$workerPid)
        if ($workerPid -gt 0) {
            $process = Get-Process -Id $workerPid -ErrorAction SilentlyContinue
            if ($null -ne $process) {
                Stop-Process -Id $workerPid -Force
                Write-Host "nebula-ci-lock: released (worker pid $workerPid)"
            } else {
                Write-Host "nebula-ci-lock: worker $workerPid had already stopped"
            }
        } else {
            Write-Host 'nebula-ci-lock: the recorded worker id was not a number'
        }
        Remove-Item -LiteralPath $pidFile -Force -ErrorAction SilentlyContinue
        Remove-Item -LiteralPath $stateFile -Force -ErrorAction SilentlyContinue
    }
}
