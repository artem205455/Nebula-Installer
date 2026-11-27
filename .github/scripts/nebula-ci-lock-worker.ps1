<#
.NOTES
    Owns the named Mutex for the job that acquired it, and nothing else.

    A Mutex belongs to the process that holds it, which is why this is a separate
    process: the step that acquired the lock has already exited by the time the
    build runs, and its Mutex would have been released with it.

    Two ways out are deliberate. Windows releases the Mutex when this process
    dies, which is what makes a cancelled job recoverable. The `-Seconds` sleep
    is the last resort for a process that stays alive and never releases it; it
    must be longer than the job's own timeout, or a lock could expire under a
    running build.

    The state file is how the parent learns what happened: WAITING, ACQUIRED or
    TIMEOUT. It is written before the parent's own timeout could expire.
#>
param(
    [Parameter(Mandatory = $true)][string]$MutexName,
    [int]$Seconds = 14400,
    [int]$WaitSeconds = 60,
    [Parameter(Mandatory = $true)][string]$StateFile
)

$ErrorActionPreference = 'Stop'

Set-Content -LiteralPath $StateFile -Value 'WAITING' -Encoding ascii

$created = $false
$mutex = $null
try {
    $mutex = [System.Threading.Mutex]::new($false, $MutexName, [ref]$created)
    $owned = $false
    try {
        $owned = $mutex.WaitOne($WaitSeconds * 1000)
    } catch [System.Threading.AbandonedMutexException] {
        # A previous job died while holding it: Windows gives us ownership.
        $owned = $true
    }
    if (-not $owned) {
        Set-Content -LiteralPath $StateFile -Value 'TIMEOUT' -Encoding ascii
        exit 2
    }
    Set-Content -LiteralPath $StateFile -Value 'ACQUIRED' -Encoding ascii
    Start-Sleep -Seconds $Seconds
} finally {
    if ($null -ne $mutex) {
        try { $mutex.ReleaseMutex() } catch { }
        $mutex.Dispose()
    }
}
