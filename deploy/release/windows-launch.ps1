# What the one-file Windows program runs once it has unpacked itself: it
# opens the Console's page once it answers, where the model's key is
# entered the first time, and starts everything through the quick start's
# script.
$ErrorActionPreference = 'Stop'

$console = if ($env:CONSOLE_ADDR) { $env:CONSOLE_ADDR } else { '127.0.0.1:8000' }
Start-Job -ArgumentList "http://$console" -ScriptBlock {
    param($page)
    foreach ($i in 1..60) {
        Start-Sleep -Milliseconds 500
        try { Invoke-RestMethod "$page/api/agents" | Out-Null; Start-Process $page; return } catch {}
    }
} | Out-Null

& (Join-Path $PSScriptRoot 'deploy\quickstart\quickstart.ps1')
