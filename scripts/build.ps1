# Builds the headless coordinator and the agent. This is for running Lanhive on
# a server without a desktop; end users should use build-desktop.ps1 instead,
# which produces the Setup exe they double-click.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

# PowerShell does not throw on native command failure; check every exit code.
function Invoke-Native {
    param(
        [Parameter(Mandatory = $true)][string]$FilePath,
        [string[]]$Arguments = @()
    )
    & $FilePath @Arguments
    if ($LASTEXITCODE -ne 0) {
        throw "Command failed with exit code $($LASTEXITCODE): $FilePath $($Arguments -join ' ')"
    }
}

function Install-NodeModules {
    if (-not (Test-Path node_modules)) {
        if (Test-Path package-lock.json) { Invoke-Native npm @('ci') }
        else { Invoke-Native npm @('install') }
    }
}

# Locate Go: $env:GO first, then PATH, then the bundled dev toolchain as a last
# resort.
$go = $env:GO
if (-not $go) {
    $cmd = Get-Command go -ErrorAction SilentlyContinue
    if ($cmd) { $go = $cmd.Source }
}
if (-not $go -and (Test-Path 'E:\tools\go\bin\go.exe')) { $go = 'E:\tools\go\bin\go.exe' }
if (-not $go) { throw 'Go not found. Install Go 1.24+ or set it on PATH.' }

Write-Host '==> Building frontend' -ForegroundColor Cyan
Push-Location "$root\web"
try {
    Install-NodeModules
    Invoke-Native npm @('run', 'build')
} finally { Pop-Location }

Write-Host '==> Building coordinator and agent' -ForegroundColor Cyan
Push-Location "$root\server"
try {
    New-Item -ItemType Directory -Force -Path bin | Out-Null
    Invoke-Native $go @('build', '-trimpath', '-ldflags', '-s -w', '-o', 'bin/lanhive-server.exe', './cmd/lanhive')
    Invoke-Native $go @('build', '-trimpath', '-ldflags', '-s -w', '-o', 'bin/lanhive-agent.exe', './cmd/lanhive-agent')
} finally { Pop-Location }

Write-Host '==> Done: server\bin\lanhive-server.exe' -ForegroundColor Green
