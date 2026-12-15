# Installs the desktop agent on this Windows computer for the person
# running it: Comm Head, the desktop driver and gitagent, from the unpacked
# package this script sits in.
#
# Run it from the unpacked package, in PowerShell, as the person (or robot)
# the agent will work as. No administrator is needed:
#
#   cd $HOME\Downloads\openskydive-v0.4.0-windows-amd64
#   powershell -ExecutionPolicy Bypass -File install.ps1
#   powershell -ExecutionPolicy Bypass -File install.ps1 -Dir C:\Tools\OpenSkydive
#
# Run it again from a newer package to update; commhead.env is kept.
#
# The steps, in order:
#  1. check every file against SHA256SUMS;
#  2. stop a Comm Head already running;
#  3. make the folder, locked to this person as it is made;
#  4. copy the programs in;
#  5. write commhead.env the first time, and an access token into it when
#     it holds none long enough;
#  6. read the fingerprint of Comm Head's certificate, made the first time;
#  7. register the driver as the browser extension's native messaging
#     host, for Chrome, Edge and Firefox;
#  8. register the scheduled task OpenSkydive and start it;
#  9. wait for Comm Head to answer, and print what the Console needs to
#     add this computer: its access token and its fingerprint.
param([string]$Dir = "C:\OpenSkydive")
$ErrorActionPreference = "Stop"
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$task = "OpenSkydive"
$me = [Security.Principal.WindowsIdentity]::GetCurrent()
$programs = "commhead.exe", "desktop-driver.exe", "gitagent.exe"

# 1. Check the files. SHA256SUMS lines read "<hash>  <name>". Comm Head and
# the driver must be listed; gitagent may be missing from a package built
# without it. A file that does not match stops the install before anything
# on the computer changes.
$sums = @{}
foreach ($line in Get-Content (Join-Path $here "SHA256SUMS")) {
    if ($line -match '^([0-9a-fA-F]{64})\s+\*?(.+)$') { $sums[$Matches[2].Trim()] = $Matches[1].ToLower() }
}
foreach ($name in "commhead.exe", "desktop-driver.exe") {
    if (-not $sums.ContainsKey($name)) { throw "SHA256SUMS names no $name" }
}
foreach ($name in $sums.Keys) {
    $got = (Get-FileHash -Algorithm SHA256 (Join-Path $here ($name -replace '/', '\'))).Hash.ToLower()
    if ($got -ne $sums[$name]) { throw "$name does not match SHA256SUMS" }
}

# 2. Stop a running Comm Head, in this folder or in the folder the task
# already names (an earlier install with another -Dir), so its programs
# can be replaced and the new one can take its address. Stopping the task
# ends only its PowerShell, so the programs are also stopped by their path;
# programs of the same name elsewhere are left alone.
$folders = @($Dir)
$old = Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
if ($old -and $old.Actions[0].Arguments -match '-File "(.+)\\start\.ps1"') { $folders += $Matches[1] }
Stop-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
$running = Get-Process ($programs -replace '\.exe$', '') -ErrorAction SilentlyContinue |
    Where-Object { $p = $_.Path; $folders | Where-Object { $p -like "$_\*" } }
$running | Stop-Process -Force
$running | Wait-Process -Timeout 15 -ErrorAction SilentlyContinue

# 3. Make the folder, locked: only this person, the system and
# administrators may change it, since a program someone else could replace
# would run as this person at each sign-in. A new folder is made with that
# access, nothing inherited, in the one call that makes it: made first and
# locked after, it would for a moment take C:'s own, which lets every
# signed-in user add files to a new folder. An existing folder someone
# else made first is refused, not taken over; one of this person's is
# locked by icacls, which drops the inherited access and grants full
# control to the three (S-1-5-18 is the system, S-1-5-32-544
# administrators).
if (-not (Test-Path $Dir)) {
    $locked = New-Object Security.AccessControl.DirectorySecurity
    $locked.SetAccessRuleProtection($true, $false)
    $inherit = [Security.AccessControl.InheritanceFlags]"ContainerInherit, ObjectInherit"
    foreach ($sid in $me.User, (New-Object Security.Principal.SecurityIdentifier "S-1-5-18"), (New-Object Security.Principal.SecurityIdentifier "S-1-5-32-544")) {
        $locked.AddAccessRule((New-Object Security.AccessControl.FileSystemAccessRule $sid, "FullControl", $inherit, "None", "Allow"))
    }
    [IO.Directory]::CreateDirectory($Dir, $locked) | Out-Null
} else {
    $owner = (Get-Acl $Dir).Owner
    $owners = $me.Name, "NT AUTHORITY\SYSTEM", "BUILTIN\Administrators"
    if ($owners -notcontains $owner) { throw "$Dir belongs to ${owner}: remove it, or give another folder with -Dir" }
    icacls $Dir /inheritance:r /grant:r "$($me.Name):(OI)(CI)F" "*S-1-5-18:(OI)(CI)F" "*S-1-5-32-544:(OI)(CI)F" | Out-Null
    if ($LASTEXITCODE -ne 0) { throw "could not keep $Dir to this person: icacls answered $LASTEXITCODE" }
}

# 4. Copy the programs and scripts in. One the package lacks, such as an
# older gitagent, is removed. Unblock-File drops the "downloaded from the
# internet" mark, so Windows does not ask before each start.
foreach ($name in $programs + "start.ps1", "uninstall.ps1") {
    $from = Join-Path $here $name
    $to = Join-Path $Dir $name
    if (Test-Path $from) {
        Copy-Item $from $to -Force
        Unblock-File $to # a download's mark of the web
    } elseif (Test-Path $to) {
        Remove-Item $to -Force
    }
}

$extension = Join-Path $Dir "extension"
if (Test-Path $extension) { Remove-Item -Recurse -Force $extension }
Copy-Item -Recurse (Join-Path $here "extension") $extension
Get-ChildItem $extension | Unblock-File

# 5. Write commhead.env the first time only; an update keeps the person's
# settings. start.ps1 reads it before each start of Comm Head; the folder's
# access keeps it to this person and administrators.
#
# Comm Head does not start without an access token of at least 32
# characters. When the file holds none that long (a first install, or one
# from before tokens were needed), a new one is written into it: 48 hex
# digits from the system's random source. A long enough one set by hand is
# kept. $made is the new token, printed at the end, as the Console needs it.
$settings = Join-Path $Dir "commhead.env"
if (-not (Test-Path $settings)) {
    Set-Content -Path $settings -Encoding ascii -Value @(
        "# Comm Head's settings: one NAME=value a line, read as it starts.",
        "# The address it listens on: 127.0.0.1 is this computer alone; for the",
        "# Console to reach it, an address on the network, such as 0.0.0.0:8080.",
        "COMMHEAD_ADDR=127.0.0.1:8080",
        "# The computer's vault: azure or aws, with its settings (docs/install.md).",
        "# COMMHEAD_VAULT="
    )
}
# Read-Settings reads commhead.env as start.ps1 does: each NAME=value line.
function Read-Settings {
    $read = @{}
    foreach ($line in Get-Content $settings) {
        if ($line -match '^\s*([A-Za-z_][A-Za-z0-9_]*)=(.*)$') { $read[$Matches[1]] = $Matches[2] }
    }
    return $read
}
$made = ""
$token = (Read-Settings)["COMMHEAD_TOKEN"]
if (-not $token -or $token.Length -lt 32) {
    $bytes = New-Object byte[] 24
    [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
    $made = -join ($bytes | ForEach-Object { $_.ToString("x2") })
    $token = $made
    $kept = @(Get-Content $settings | Where-Object { $_ -notmatch '^\s*COMMHEAD_TOKEN=' })
    Set-Content -Path $settings -Encoding ascii -Value ($kept + "# The access token the Console gives with each call: at least 32 characters." + "COMMHEAD_TOKEN=$made")
}

# 6. The fingerprint of Comm Head's certificate, which the Console pins.
# commhead fingerprint makes the certificate the first time, in Comm Head's
# own folder in the local app data (an uninstall keeps it, so the
# fingerprint stays). It runs with commhead.env's settings in its own
# environment, as start.ps1 gives them, so none is left in this
# PowerShell.
$run = New-Object Diagnostics.ProcessStartInfo (Join-Path $Dir "commhead.exe"), "fingerprint"
$run.UseShellExecute = $false
$run.RedirectStandardOutput = $true
$run.RedirectStandardError = $true
$read = Read-Settings
foreach ($name in $read.Keys) { $run.EnvironmentVariables[$name] = $read[$name] }
$printing = [Diagnostics.Process]::Start($run)
$fingerprint = $printing.StandardOutput.ReadToEnd().Trim()
$why = $printing.StandardError.ReadToEnd().Trim()
$printing.WaitForExit()
if ($printing.ExitCode -ne 0) { throw "commhead fingerprint: $why" }

# 7. Register the driver as the browser extension's native messaging host:
# a manifest for Chrome and Edge and one for Firefox in the install
# folder, each named under this person's own registry key for that
# browser. A browser starts the host only for the extension its manifest
# names.
$hostName = "run.openskydive.agent"
$driver = (Join-Path $Dir "desktop-driver.exe")
$about = @{ name = $hostName; description = "The driver of OpenSkydive"; path = $driver; type = "stdio" }
$chromium = Join-Path $Dir "browser-host.json"
$firefox = Join-Path $Dir "browser-host-firefox.json"
($about + @{ allowed_origins = @("chrome-extension://aolgjgifehloahplohbhbhklfgbdaifd/") }) | ConvertTo-Json | Set-Content -Path $chromium -Encoding ascii
($about + @{ allowed_extensions = @("agent@openskydive.run") }) | ConvertTo-Json | Set-Content -Path $firefox -Encoding ascii
$keys = @{
    "HKCU:\Software\Google\Chrome\NativeMessagingHosts\$hostName" = $chromium
    "HKCU:\Software\Microsoft\Edge\NativeMessagingHosts\$hostName" = $chromium
    "HKCU:\Software\Mozilla\NativeMessagingHosts\$hostName" = $firefox
}
foreach ($key in $keys.Keys) {
    New-Item -Path $key -Force | Out-Null
    Set-ItemProperty -Path $key -Name "(Default)" -Value $keys[$key]
}

# 8. Register the scheduled task and start it now. It runs start.ps1 at
# this person's sign-in, in their desktop session (Interactive), so the
# driver sees their windows. It runs on battery, never times out, and a
# second copy is never started. -Force replaces the task an older install
# made.
#
# The task's commands are told to stop on an error themselves: they come
# from a module of their own, which this script's $ErrorActionPreference
# does not reach, so a refusal ("Access is denied", for a task an
# administrator made) would otherwise pass and the install go on.
$action = New-ScheduledTaskAction -Execute "powershell.exe" -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$Dir\start.ps1`""
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $me.Name
$principal = New-ScheduledTaskPrincipal -UserId $me.Name -LogonType Interactive -RunLevel Limited
$options = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew
try {
    Register-ScheduledTask -TaskName $task -Action $action -Trigger $trigger -Principal $principal -Settings $options -Force -ErrorAction Stop | Out-Null
    Start-ScheduledTask -TaskName $task -ErrorAction Stop
} catch {
    throw "Installed in ${Dir}, but could not set the task $task that starts Comm Head: $($_.Exception.Message) A task of that name an administrator made can only be removed by one: Unregister-ScheduledTask -TaskName $task, then install again."
}

# 9. Ask Comm Head's health for up to 30 seconds, over https with its
# access token, at the address in commhead.env. An address on every
# interface ("0.0.0.0:8080", ":8080") is asked on 127.0.0.1. The
# certificate is taken only when its fingerprint is the one read above,
# as the Console will.
#
# The call is made on a TLS 1.2 connection of its own, not through
# Invoke-RestMethod: Windows PowerShell's web calls check a certificate on
# a thread of .NET's, where a PowerShell check cannot run, so every call
# failed whatever the certificate. A connection made here checks it on
# this script's own thread, and needs nothing compiled, which Smart App
# Control may refuse.
function Get-Health([string]$addr, [string]$token, [string]$pin) {
    $at = $addr.LastIndexOf(':')
    $hostName, $port = $addr.Substring(0, $at), [int]$addr.Substring($at + 1)
    $tcp = New-Object Net.Sockets.TcpClient
    try {
        if (-not $tcp.ConnectAsync($hostName, $port).Wait(2000)) { throw "no answer" }
        $tcp.ReceiveTimeout = 2000
        $tcp.SendTimeout = 2000
        $pinned = [Net.Security.RemoteCertificateValidationCallback]{
            param($sender, $certificate, $chain, $errors)
            $sum = [Security.Cryptography.SHA256]::Create().ComputeHash($certificate.GetRawCertData())
            (-join ($sum | ForEach-Object { $_.ToString("x2") })) -eq $pin
        }
        $tls = New-Object Net.Security.SslStream($tcp.GetStream(), $false, $pinned)
        $tls.AuthenticateAsClient($hostName, $null, [Security.Authentication.SslProtocols]::Tls12, $false)
        $ask = [Text.Encoding]::ASCII.GetBytes("GET /v1/health HTTP/1.1`r`nHost: $addr`r`nAuthorization: Bearer $token`r`nConnection: close`r`n`r`n")
        $tls.Write($ask, 0, $ask.Length)
        $answer = (New-Object IO.StreamReader($tls, [Text.Encoding]::UTF8)).ReadToEnd()
    } finally {
        $tcp.Close()
    }
    $head, $body = $answer -split "`r`n`r`n", 2
    @{ Status = [int](($head -split ' ')[1]); Body = $body }
}

$addr = "127.0.0.1:8080"
$read = Read-Settings
if ($read["COMMHEAD_ADDR"]) { $addr = $read["COMMHEAD_ADDR"].Trim() }
$addr = $addr -replace '^(0\.0\.0\.0|\[::\])?:', '127.0.0.1:'
$answered = $null
for ($i = 0; $i -lt 30; $i++) {
    try {
        $health = Get-Health $addr $token $fingerprint
    } catch {
        Start-Sleep -Seconds 1
        continue
    }
    if ($health.Status -eq 401) {
        throw "Installed in ${Dir}, but Comm Head on $addr refuses the access token in ${settings}: is another Comm Head listening there?"
    }
    if ($health.Status -eq 200) {
        $answered = $health.Body | ConvertFrom-Json
        break
    }
    Start-Sleep -Seconds 1
}
if (-not $answered) { throw "Installed in ${Dir}, but Comm Head did not answer on https://$addr within 30 seconds, with the certificate ${fingerprint}: see $Dir\commhead.log" }
Write-Host "Installed in ${Dir}: Comm Head $($answered.build) answers on https://$addr, its driver $($answered.driver)."
Write-Host "Settings: $settings"
Write-Host ""
Write-Host "To add this computer in the Console, give it:"
Write-Host "  its address      https://<this computer's address>:$(($addr -split ':')[-1])"
if ($made) { Write-Host "  its access token $made" } else { Write-Host "  its access token COMMHEAD_TOKEN in $settings" }
Write-Host "  its fingerprint  $fingerprint"
