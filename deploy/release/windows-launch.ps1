# What the one-file Windows program runs once it has unpacked itself: it
# asks for the model's key the first time, keeps it sealed for this
# Windows account alone, opens the Console's page once it answers, and
# starts everything through the quick start's script.
$ErrorActionPreference = 'Stop'

$home_ = Join-Path $env:LOCALAPPDATA 'OpenSkydive'
New-Item -ItemType Directory -Force $home_ | Out-Null
if (-not $env:OPENAI_API_KEY) {
    # ConvertFrom-SecureString seals with the account's own key, so the
    # file is of no use to another account or computer.
    $keyFile = Join-Path $home_ 'openai-key'
    if (Test-Path $keyFile) {
        $sealed = Get-Content $keyFile | ConvertTo-SecureString
    }
    else {
        $sealed = Read-Host -AsSecureString 'Paste your OpenAI API key (kept sealed for your Windows account)'
        $sealed | ConvertFrom-SecureString | Set-Content $keyFile
    }
    $env:OPENAI_API_KEY = [Runtime.InteropServices.Marshal]::PtrToStringBSTR([Runtime.InteropServices.Marshal]::SecureStringToBSTR($sealed))
}

$console = if ($env:CONSOLE_ADDR) { $env:CONSOLE_ADDR } else { '127.0.0.1:8000' }
Start-Job -ArgumentList "http://$console" -ScriptBlock {
    param($page)
    foreach ($i in 1..60) {
        Start-Sleep -Milliseconds 500
        try { Invoke-RestMethod "$page/api/agents" | Out-Null; Start-Process $page; return } catch {}
    }
} | Out-Null

& (Join-Path $PSScriptRoot 'deploy\quickstart\quickstart.ps1')
