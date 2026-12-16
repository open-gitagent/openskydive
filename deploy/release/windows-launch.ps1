# What the one-file Windows program runs once it has unpacked itself: it
# starts everything through the quick start's script, and shows the
# Console's page in a window of its own, where the model's key is entered
# the first time. Closing that window stops everything.
#
# The window is the system's own browser, Edge, showing one page with no
# tabs or address bar and keeping its own settings, so no window toolkit
# is carried. This program's console window is hidden, so what goes wrong
# is said in a message box.
$ErrorActionPreference = 'Stop'

# Ports of its own: 8000 and 8080, the quick start's, are often held by
# another program on a person's computer, and then nothing here would
# start.
if (-not $env:CONSOLE_ADDR) { $env:CONSOLE_ADDR = '127.0.0.1:47800' }
if (-not $env:COMMHEAD_ADDR) { $env:COMMHEAD_ADDR = '127.0.0.1:47880' }
$home_ = if ($env:OPENSKYDIVE_HOME) { $env:OPENSKYDIVE_HOME } else { Join-Path $env:LOCALAPPDATA 'OpenSkydive' }

# The window opens once the Console holds this computer: the Console
# alone answers a moment before, also when Comm Head did not start. When
# the window is closed, or never opened, the Console and Comm Head started
# from this folder are stopped, which ends the quick start's script.
Start-Job -ArgumentList "http://$($env:CONSOLE_ADDR)", $PSScriptRoot, $home_ -ScriptBlock {
    param($page, $root, $home_)
    $said = New-Object -ComObject WScript.Shell
    $started = $false
    foreach ($i in 1..60) {
        Start-Sleep -Milliseconds 500
        try { if ((Invoke-WebRequest -UseBasicParsing "$page/api/computers").Content -match '"id"') { $started = $true; break } } catch {}
    }
    $edge = "${env:ProgramFiles(x86)}\Microsoft\Edge\Application\msedge.exe", "$env:ProgramFiles\Microsoft\Edge\Application\msedge.exe" |
        Where-Object { Test-Path $_ } | Select-Object -First 1
    if (-not $started) {
        $said.Popup("OpenSkydive did not start. The reason is in the logs in $home_", 0, 'OpenSkydive', 16) | Out-Null
    } elseif ($edge) {
        Start-Process $edge -Wait -ArgumentList "--app=$page", "--user-data-dir=`"$(Join-Path $home_ 'window')`"", '--window-size=1100,760', '--no-first-run', '--disable-background-mode'
    } else {
        Start-Process $page
        $said.Popup('OpenSkydive is running in your browser. Press OK to stop it.', 0, 'OpenSkydive', 64) | Out-Null
    }
    Get-Process console, commhead -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$root\*" } | Stop-Process -Force
} | Out-Null

try {
    & (Join-Path $PSScriptRoot 'deploy\quickstart\quickstart.ps1')
} catch {
    (New-Object -ComObject WScript.Shell).Popup("OpenSkydive did not start: $_", 0, 'OpenSkydive', 16) | Out-Null
}
