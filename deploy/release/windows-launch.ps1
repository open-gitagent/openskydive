# What the one-file Windows program runs once it has unpacked itself: it
# opens the Console's page once it answers, where the model's key is
# entered the first time, and starts everything through the quick start's
# script.
$ErrorActionPreference = 'Stop'

# Ports of its own: 8000 and 8080, the quick start's, are often held by
# another program on a person's computer, and then nothing here would
# start.
if (-not $env:CONSOLE_ADDR) { $env:CONSOLE_ADDR = '127.0.0.1:47800' }
if (-not $env:COMMHEAD_ADDR) { $env:COMMHEAD_ADDR = '127.0.0.1:47880' }

# The page opens once the Console holds this computer: the Console alone
# answers a moment before, also when Comm Head did not start.
Start-Job -ArgumentList "http://$($env:CONSOLE_ADDR)" -ScriptBlock {
    param($page)
    foreach ($i in 1..60) {
        Start-Sleep -Milliseconds 500
        try { if ((Invoke-WebRequest -UseBasicParsing "$page/api/computers").Content -match '"id"') { Start-Process $page; return } } catch {}
    }
} | Out-Null

& (Join-Path $PSScriptRoot 'deploy\quickstart\quickstart.ps1')
