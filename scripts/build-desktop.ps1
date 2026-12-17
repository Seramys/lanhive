# Builds the desktop app: a single .exe with the UI embedded.
#
# -Version stamps the binary so the updater can compare it with the release
# feed. Pass it per release: .\build-desktop.ps1 -Version 1.2.0
#
# Signing has two independent parts:
#   Authenticode (-PfxPath / -CertThumbprint) — removes the SmartScreen and
#     "unknown publisher" prompts. Optional: it costs a certificate.
#   minisign (-MinisignKey) — proves an update came from you. This one is not
#     optional in practice: the SHA-256 in the release feed can be altered by
#     anyone who can alter the release, so without a signature the updater
#     trusts whatever it downloads.
param(
    [string]$Version = '1.0.0',
    [string]$Repo = '',
    # Path to a .pfx (with -PfxPassword) or to a certificate in the user's
    # store selected by -CertThumbprint. Either one enables signing.
    [string]$PfxPath = '',
    [string]$PfxPassword = '',
    [string]$CertThumbprint = '',
    [string]$TimestampUrl = 'http://timestamp.digicert.com',
    # Secret key file from `go run tools/minisign-key.go gen`. Defaults to the
    # project's key when it is present, so a normal release build is signed
    # without anyone remembering a flag. Pass -MinisignKey '' to skip signing.
    [string]$MinisignKey = ''
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot

# Fall back to the repository's own key. This is what makes "build a release"
# produce a signed, verifiable update by default rather than by discipline.
if (-not $PSBoundParameters.ContainsKey('MinisignKey')) {
    $defaultKey = Join-Path $root 'keys\lanhive.key'
    if (Test-Path $defaultKey) { $MinisignKey = $defaultKey }
}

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

Write-Host '==> Building desktop app' -ForegroundColor Cyan
Push-Location "$root\server"
try {
    New-Item -ItemType Directory -Force -Path bin | Out-Null
    # -H windowsgui: no console window flashes when the app starts.
    # -Repo points the updater at the repository releases are published to, so
    # a fork's builds look at its own releases instead of the upstream project.
    $repoFlag = ''
    if ($Repo) { $repoFlag = " -X github.com/seramys/lanhive/server/internal/api.Repo=$Repo" }
    # The minisign public key is compiled in, so the updater checks signatures
    # against a key that ships inside the program rather than one it downloads.
    $signFlag = ''
    if ($MinisignKey) {
        $pubPath = [System.IO.Path]::ChangeExtension($MinisignKey, '.pub')
        if (-not (Test-Path $pubPath)) { throw "Public key not found next to the secret key: $pubPath" }
        $pub = (Get-Content $pubPath -Raw)
        $pubLine = ($pub -split "`n" | Where-Object { $_ -and -not $_.StartsWith('untrusted comment:') } | Select-Object -First 1).Trim()
        if (-not $pubLine) { throw "Public key file has no key line: $pubPath" }
        $signFlag = " -X github.com/seramys/lanhive/server/internal/api.MinisignPublicKey=$pubLine"
    }
    $ld = "-s -w -H windowsgui -X github.com/seramys/lanhive/server/internal/api.Version=$Version -X github.com/seramys/lanhive/server/internal/agent.Version=$Version -X github.com/seramys/lanhive/server/internal/setup.Version=$Version$repoFlag$signFlag"
    Invoke-Native $go @('build', '-trimpath', '-ldflags', $ld, '-o', 'bin/Lanhive.exe', './cmd/lanhive-desktop')
} finally { Pop-Location }

Write-Host '==> Building installer' -ForegroundColor Cyan
Push-Location "$root\server"
try {
    # The setup exe embeds the desktop app, so it is built after it. The payload
    # path is part of the source tree, hence the copy rather than an extra flag.
    New-Item -ItemType Directory -Force -Path cmd\lanhive-setup\payload | Out-Null
    Copy-Item bin\Lanhive.exe cmd\lanhive-setup\payload\Lanhive.exe -Force
    $ld = "-s -w -H windowsgui -X github.com/seramys/lanhive/server/internal/api.Version=$Version -X github.com/seramys/lanhive/server/internal/setup.Version=$Version"
    Invoke-Native $go @('build', '-trimpath', '-ldflags', $ld, '-o', 'bin/Lanhive-Setup.exe', './cmd/lanhive-setup')
} finally { Pop-Location }

$exe = Join-Path $root 'server\bin\Lanhive.exe'
$setup = Join-Path $root 'server\bin\Lanhive-Setup.exe'

# --- Code signing ------------------------------------------------------------
# SmartScreen and the "unknown publisher" prompt go away only when both the
# app and the installer are signed with a certificate Windows trusts. The
# installer embeds the app, so the app is signed first: signing the outer exe
# after embedding would leave an unsigned payload inside it.
function Get-SignTool {
    $candidates = @()
    $candidates += (Get-Command signtool.exe -ErrorAction SilentlyContinue | Select-Object -First 1 -ExpandProperty Source)
    $kits = @("${env:ProgramFiles(x86)}\Windows Kits\10\bin", "${env:ProgramFiles}\Windows Kits\10\bin")
    foreach ($k in $kits) {
        if (Test-Path $k) {
            $candidates += Get-ChildItem -Path $k -Recurse -Filter signtool.exe -ErrorAction SilentlyContinue |
                Where-Object { $_.FullName -match 'x64' } |
                Sort-Object FullName -Descending |
                Select-Object -ExpandProperty FullName
        }
    }
    return ($candidates | Where-Object { $_ -and (Test-Path $_) } | Select-Object -First 1)
}

$signEnabled = $PfxPath -or $CertThumbprint
if ($signEnabled) {
    $signtool = Get-SignTool
    if (-not $signtool) {
        throw 'signtool.exe not found. Install the Windows SDK, or add it to PATH.'
    }
    $signArgs = @('sign', '/fd', 'SHA256', '/tr', $TimestampUrl, '/td', 'SHA256')
    if ($CertThumbprint) {
        $signArgs += @('/sha1', $CertThumbprint)
    } else {
        if (-not (Test-Path $PfxPath)) { throw "Certificate file not found: $PfxPath" }
        $signArgs += @('/f', $PfxPath)
        if ($PfxPassword) { $signArgs += @('/p', $PfxPassword) }
    }

    Write-Host '==> Signing app' -ForegroundColor Cyan
    Invoke-Native $signtool ($signArgs + @($exe))

    # The installer embeds the app, so it has to be rebuilt from the signed
    # copy. Rebuilding is cheap next to shipping an unsigned payload inside a
    # signed installer, which is what SmartScreen looks at when it runs.
    Write-Host '==> Rebuilding installer from signed app' -ForegroundColor Cyan
    Push-Location "$root\server"
    try {
        Copy-Item $exe cmd\lanhive-setup\payload\Lanhive.exe -Force
        $ld2 = "-s -w -H windowsgui -X github.com/seramys/lanhive/server/internal/api.Version=$Version -X github.com/seramys/lanhive/server/internal/setup.Version=$Version"
        Invoke-Native $go @('build', '-trimpath', '-ldflags', $ld2, '-o', 'bin/Lanhive-Setup.exe', './cmd/lanhive-setup')
    } finally { Pop-Location }

    Write-Host '==> Signing installer' -ForegroundColor Cyan
    Invoke-Native $signtool ($signArgs + @($setup))

    foreach ($f in @($exe, $setup)) {
        $sig = Get-AuthenticodeSignature $f
        if ($sig.Status -ne 'Valid') {
            throw "Signature check failed for $f : $($sig.Status) $($sig.StatusMessage)"
        }
        Write-Host "    signed: $([System.IO.Path]::GetFileName($f)) -> $($sig.SignerCertificate.Subject)" -ForegroundColor DarkGray
    }
} else {
    Write-Host '==> Skipping Authenticode signing (pass -PfxPath or -CertThumbprint)' -ForegroundColor Yellow
}

# --- minisign ---------------------------------------------------------------
# The signature is what the updater actually trusts. Authenticode above is for
# the SmartScreen prompt; this one is what makes a tampered installer
# impossible to install even if the release feed is compromised.
if ($MinisignKey) {
    if (-not (Test-Path $MinisignKey)) { throw "Minisign secret key not found: $MinisignKey" }
    Write-Host '==> Signing artifacts with minisign' -ForegroundColor Cyan
    Push-Location "$root\server"
    try {
        foreach ($f in @($exe, $setup)) {
            Invoke-Native $go @('run', 'tools/minisign-key.go', 'sign', '-key', $MinisignKey, '-file', $f)
        }
    } finally { Pop-Location }
    Write-Host "    wrote $([System.IO.Path]::GetFileName($setup)).minisig" -ForegroundColor DarkGray
} else {
    Write-Host '==> Skipping minisign (pass -MinisignKey to sign updates)' -ForegroundColor Yellow
}

$size = [math]::Round((Get-Item $exe).Length / 1MB, 1)
$setupSize = [math]::Round((Get-Item $setup).Length / 1MB, 1)
Write-Host "==> Done: $exe ($size MB)" -ForegroundColor Green
Write-Host "          $setup ($setupSize MB)" -ForegroundColor Green
Write-Host '    Run Lanhive-Setup.exe to install; no browser or terminal needed.' -ForegroundColor DarkGray
