# Removes the desktop agent from this Windows computer: stops Comm Head,
# removes the scheduled task that starts it, and deletes its folder,
# commhead.env included.
#
# The sessions' event files and the vault settings the Console sent, in
# %LOCALAPPDATA%\commhead, are left: an install again finds the vault
# settings there.
#
# Run it from the install folder, or from anywhere with -Dir:
#
#   powershell -ExecutionPolicy Bypass -File C:\OpenSkydive\uninstall.ps1
#   powershell -ExecutionPolicy Bypass -File uninstall.ps1 -Dir C:\Tools\OpenSkydive
param([string]$Dir = "")
$ErrorActionPreference = "Stop"
$task = "OpenSkydive"
$here = Split-Path -Parent $MyInvocation.MyCommand.Path

# Find the folder: the one given with -Dir, else the one the scheduled task
# names, else this script's own when commhead.env is beside it.
$installed = Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
if (-not $Dir -and $installed -and $installed.Actions[0].Arguments -match '-File "(.+)\\start\.ps1"') { $Dir = $Matches[1] }
if (-not $Dir -and (Test-Path (Join-Path $here "commhead.env"))) { $Dir = $here }
if (-not $Dir) { throw "no install found: give its folder with -Dir" }

# Stop and remove the task, then stop the programs running from the
# folder (stopping the task ends only its PowerShell).
Stop-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName $task -Confirm:$false -ErrorAction SilentlyContinue
$running = Get-Process commhead, desktop-driver, gitagent -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$Dir\*" }
$running | Stop-Process -Force
$running | Wait-Process -Timeout 15 -ErrorAction SilentlyContinue

# Remove the browser extension's host from each browser's registry key;
# the extension itself is the browser's to remove.
foreach ($browser in "Google\Chrome", "Microsoft\Edge", "Mozilla") {
    Remove-Item -Path "HKCU:\Software\$browser\NativeMessagingHosts\run.openskydive.agent" -Force -ErrorAction SilentlyContinue
}

# Delete the folder. It cannot go while this process stands in it, as it
# does when the script is run from there, so step out to TEMP first.
Set-Location $env:TEMP
[IO.Directory]::SetCurrentDirectory($env:TEMP)
if (Test-Path $Dir) { Remove-Item -Recurse -Force $Dir }
Write-Host "Removed $Dir"
