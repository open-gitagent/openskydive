# Starts OpenSkydive on this Windows computer alone, for trying it out:
# Comm Head and the Console on loopback, this computer added to the
# Console, and an agent in the live harness ready to chat with.
#
# Build first, from the repo's folder: go build -o bin\ .\cmd\...  and, in
# web\, npm ci and npm run build. The model's key is entered on the
# page's Setup screen the first time, and kept in a file in this user's
# own folder: the Console writes it, and Comm Head reads it as its local
# vault. A key in OPENAI_API_KEY or ANTHROPIC_API_KEY is entered for the
# person. The Console keeps its records in memory, so they are gone when
# this stops. Ctrl+C stops both programs.
$ErrorActionPreference = 'Stop'

$root = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$home_ = if ($env:OPENSKYDIVE_HOME) { $env:OPENSKYDIVE_HOME } else { Join-Path $env:LOCALAPPDATA 'OpenSkydive' }
$console = if ($env:CONSOLE_ADDR) { $env:CONSOLE_ADDR } else { '127.0.0.1:8000' }
$commhead = if ($env:COMMHEAD_ADDR) { $env:COMMHEAD_ADDR } else { '127.0.0.1:8080' }

New-Item -ItemType Directory -Force $home_ | Out-Null
$tokenFile = Join-Path $home_ 'token'
if (-not (Test-Path $tokenFile)) {
    $bytes = New-Object byte[] 24
    [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
    -join ($bytes | ForEach-Object { $_.ToString('x2') }) | Set-Content -NoNewline $tokenFile
}
$token = (Get-Content $tokenFile -Raw).Trim()

$env:COMMHEAD_ADDR = $commhead; $env:COMMHEAD_TOKEN = $token; $env:COMMHEAD_SESSIONS = Join-Path $home_ 'sessions'
$keys = Join-Path $home_ 'keys.json'
$env:COMMHEAD_VAULT = 'local'; $env:COMMHEAD_VAULT_KEYS = $keys
$env:CONSOLE_ADDR = $console; $env:CONSOLE_KEYS_FILE = $keys; $env:CONSOLE_WEB = Join-Path $root 'web\dist'
$log = Join-Path $home_ 'commhead.log'
$started = @(
    Start-Process (Join-Path $root 'bin\commhead.exe') -ArgumentList 'serve' -PassThru -WindowStyle Hidden -RedirectStandardError $log -RedirectStandardOutput (Join-Path $home_ 'commhead.out')
    Start-Process (Join-Path $root 'bin\console.exe') -ArgumentList 'serve' -PassThru -WindowStyle Hidden -RedirectStandardError (Join-Path $home_ 'console.log') -RedirectStandardOutput (Join-Path $home_ 'console.out')
)
try {
    # Comm Head says its certificate's fingerprint as it starts; the
    # Console pins it.
    $fingerprint = ''
    foreach ($i in 1..40) {
        Start-Sleep -Milliseconds 500
        $line = Select-String -Path $log -Pattern 'fingerprint ([0-9a-f]+)' -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($line) { $fingerprint = $line.Matches[0].Groups[1].Value; break }
    }
    if (-not $fingerprint) { throw "Comm Head did not start: see $log" }

    $at = "http://$console"
    $computer = @{ name = 'this computer'; address = "https://$commhead"; access_token = $token; cert_sha256 = $fingerprint } | ConvertTo-Json
    Invoke-RestMethod -Method Post -Uri "$at/api/computers" -ContentType 'application/json' -Body $computer | Out-Null

    # A key given in the environment is entered as the Setup screen
    # enters one.
    foreach ($given in @(@('openai', $env:OPENAI_API_KEY), @('anthropic', $env:ANTHROPIC_API_KEY))) {
        if ($given[1]) {
            try { Invoke-RestMethod -Method Put -Uri "$at/api/setup/keys/$($given[0])" -ContentType 'application/json' -Body (@{ key = $given[1] } | ConvertTo-Json) | Out-Null }
            catch { Write-Warning "the $($given[0]) key was not taken: enter it on the Setup screen" }
        }
    }

    $files = @{}
    foreach ($name in 'agent.yaml', 'SOUL.md', 'RULES.md') {
        $files[$name] = [IO.File]::ReadAllText((Join-Path $root "agents\operator\$name"))
    }
    $agent = @{ model = 'openai:gpt-realtime-2.1'; harness = 'live'; files = $files } | ConvertTo-Json
    Invoke-RestMethod -Method Post -Uri "$at/api/agents" -ContentType 'application/json; charset=utf-8' -Body ([Text.Encoding]::UTF8.GetBytes($agent)) | Out-Null

    Write-Host "OpenSkydive is running: open $at. It asks for your model key the first time."
    Write-Host "Logs are in $home_. Ctrl+C stops it."
    Wait-Process -Id $started.Id
}
finally {
    $started | Stop-Process -Force -ErrorAction SilentlyContinue
}
