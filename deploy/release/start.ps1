# Starts Comm Head with the settings in commhead.env beside it, and starts
# it again 10 seconds after it stops (the scheduled task alone would wait
# for the next sign-in). The scheduled task OpenSkydive runs it at
# sign-in; install.ps1 sets that up. Comm Head's log goes to commhead.log.
#
# To start or restart it by hand:
#
#   Start-ScheduledTask -TaskName OpenSkydive
#   Stop-Process -Name commhead     # this script starts it again with the new settings
#
# Or run it in a window, to watch:
#
#   powershell -ExecutionPolicy Bypass -File C:\OpenSkydive\start.ps1
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$log = Join-Path $here "commhead.log"
$set = @()
while ($true) {
    # Read commhead.env before each start, so a change takes effect once
    # Comm Head is stopped. Each line NAME=value is set in the environment
    # as it is. The names set last time are cleared first, so a setting
    # taken out of the file is gone. A file that cannot be read keeps the
    # settings read before, rather than start Comm Head with none, and
    # says why in the log.
    try {
        $lines = Get-Content (Join-Path $here "commhead.env") -ErrorAction Stop
        foreach ($name in $set) { [Environment]::SetEnvironmentVariable($name, $null, "Process") }
        $set = @()
        foreach ($line in $lines) {
            if ($line -match '^\s*([A-Za-z_][A-Za-z0-9_]*)=(.*)$') {
                [Environment]::SetEnvironmentVariable($Matches[1], $Matches[2], "Process")
                $set += $Matches[1]
            }
        }
    } catch {
        Add-Content -Path $log -Value "start.ps1: read commhead.env: $($_.Exception.Message); the settings read before are kept"
    }
    # Run Comm Head until it stops. cmd keeps its log lines as they are;
    # PowerShell would wrap each line it writes to stderr as an error.
    cmd.exe /c "`"$here\commhead.exe`" serve >> `"$log`" 2>&1"
    Start-Sleep -Seconds 10
}
