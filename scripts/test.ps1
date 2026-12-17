# Runs the Go test suite and type-checks the frontend.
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
if (-not $go) { throw 'Go not found.' }

Write-Host '==> Go tests' -ForegroundColor Cyan
Push-Location "$root\server"
try { Invoke-Native $go @('test', './...', '-count=1') } finally { Pop-Location }

Write-Host '==> Frontend type-check' -ForegroundColor Cyan
Push-Location "$root\web"
try {
    Install-NodeModules
    Invoke-Native npx @('tsc', '-b', '--noEmit')
    Invoke-Native npm @('test')
} finally { Pop-Location }

Write-Host '==> All green' -ForegroundColor Green
