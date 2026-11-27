<#
.NOTES
    Holds a named Windows Mutex until killed or until its timeout expires.
    It is started by nebula-ci-lock.ps1 -Action acquire in a hidden process.

    A Mutex is released by Windows when the owning process exits, which is why
    a cancelled or timed-out GitHub job cannot leave the machine locked forever.
#>
param(
    [Parameter(Mandatory = $true)][string]$MutexName,
    [int]$Seconds = 5400
)

$ErrorActionPreference = 'Stop'
$stateFile = Join-Path $env:TEMP 'nebula-ci-lock.state'
Set-Content -LiteralPath $stateFile -Value 'WAITING' -Encoding ascii

$created = $false
$mutex = $null
try {
    $mutex = [System.Threading.Mutex]::new($false, $MutexName, [ref]$created)
    $owned = $false
    try {
        $owned = $mutex.WaitOne($Seconds * 1000)
    } catch [System.Threading.AbandonedMutexException] {
        # A previous process died while holding it: Windows gives us ownership.
        $owned = $true
    }
    if (-not $owned) {
        Set-Content -LiteralPath $stateFile -Value 'TIMEOUT' -Encoding ascii
        exit 2
    }
    Set-Content -LiteralPath $stateFile -Value 'ACQUIRED' -Encoding ascii
    Start-Sleep -Seconds $Seconds
} finally {
    if ($null -ne $mutex) {
        try { $mutex.ReleaseMutex() } catch { }
        $mutex.Dispose()
    }
}
