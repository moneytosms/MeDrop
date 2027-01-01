param(
    [Parameter(Mandatory = $true)][string]$Version,
    [Parameter(Mandatory = $true)][string]$OutputDir
)

$ErrorActionPreference = 'Stop'
if ($Version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.-]+)?$') {
    throw "Invalid version: $Version"
}

$Root = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$Desktop = Join-Path $Root 'apps\desktop'
$WailsJson = Join-Path $Desktop 'wails.json'
$WailsVersion = 'v2.17.4'
$Commands = @('share', 'shared', 'share-lan', 'share-pair')

New-Item -ItemType Directory -Force -Path $OutputDir | Out-Null
$OutputDir = (Resolve-Path $OutputDir).Path
$Tmp = Join-Path ([System.IO.Path]::GetTempPath()) ("medrop-win-" + [System.Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Force -Path $Tmp | Out-Null
$OriginalWailsJson = [System.IO.File]::ReadAllBytes($WailsJson)

try {
    $env:GOTELEMETRY = 'off'
    $env:GOENV = 'off'
    $env:GOWORK = 'off'
    $env:npm_config_audit = 'false'
    $env:npm_config_fund = 'false'

    # Set productVersion temporarily so Wails embeds the exact tag version into MeDrop.exe and manifest.
    $config = Get-Content -Raw -Path $WailsJson | ConvertFrom-Json
    $config.info | Add-Member -NotePropertyName productVersion -NotePropertyValue ($Version -replace '[+-].*$', '') -Force
    $utf8NoBom = New-Object System.Text.UTF8Encoding($false)
    [System.IO.File]::WriteAllText($WailsJson, ($config | ConvertTo-Json -Depth 10) + "`n", $utf8NoBom)

    $WailsBin = $env:WAILS_BIN
    if (-not $WailsBin) {
        $ToolDir = Join-Path $Tmp 'tools'
        New-Item -ItemType Directory -Force -Path $ToolDir | Out-Null
        $env:GOBIN = $ToolDir
        & go install "github.com/wailsapp/wails/v2/cmd/wails@$WailsVersion"
        if ($LASTEXITCODE -ne 0) { throw 'go install wails failed' }
        $WailsBin = Join-Path $ToolDir 'wails.exe'
        Remove-Item Env:GOBIN -ErrorAction SilentlyContinue
    }

    Push-Location (Join-Path $Desktop 'frontend')
    try {
        & npm.cmd ci
        if ($LASTEXITCODE -ne 0) { throw 'npm ci failed' }
        & npm.cmd run build
        if ($LASTEXITCODE -ne 0) { throw 'npm run build failed' }
    } finally {
        Pop-Location
    }

    Push-Location $Desktop
    try {
        $env:CGO_ENABLED = '0'
        & $WailsBin build -platform windows/amd64 -webview2 error -s -skipbindings -nosyncgomod -m -trimpath -ldflags "-X main.desktopVersion=$Version"
        if ($LASTEXITCODE -ne 0) { throw 'wails build failed' }
    } finally {
        Pop-Location
    }

    $Stage = Join-Path $Tmp 'MeDrop'
    $BinStage = Join-Path $Stage 'bin'
    New-Item -ItemType Directory -Force -Path $BinStage | Out-Null

    $ExeSrc = Join-Path $Desktop 'build\bin\MeDrop.exe'
    if (-not (Test-Path -LiteralPath $ExeSrc)) { throw "Missing built executable: $ExeSrc" }
    Copy-Item -LiteralPath $ExeSrc -Destination (Join-Path $Stage 'MeDrop.exe')
    Copy-Item -LiteralPath (Join-Path $Root 'LICENSE') -Destination (Join-Path $Stage 'LICENSE')
    Copy-Item -LiteralPath (Join-Path $Root 'SECURITY.md') -Destination (Join-Path $Stage 'SECURITY.md')
    Copy-Item -LiteralPath (Join-Path $Desktop 'README.md') -Destination (Join-Path $Stage 'DESKTOP-README.md')

    Push-Location $Root
    try {
        $env:CGO_ENABLED = '0'
        $env:GOOS = 'windows'
        $env:GOARCH = 'amd64'
        $env:GOAMD64 = 'v1'
        foreach ($cmd in $Commands) {
            $outExe = Join-Path $BinStage "$cmd.exe"
            if ($cmd -eq 'share') {
                & go build -mod=readonly -trimpath -buildvcs=false "-ldflags=-s -w -X main.releaseVersion=$Version" -o $outExe "./cmd/$cmd"
            } else {
                & go build -mod=readonly -trimpath -buildvcs=false -o $outExe "./cmd/$cmd"
            }
            if ($LASTEXITCODE -ne 0) { throw "go build $cmd failed" }
        }
    } finally {
        Pop-Location
    }

    $ZipOut = Join-Path $OutputDir 'MeDrop-windows-x64.zip'
    if (Test-Path -LiteralPath $ZipOut) { Remove-Item -LiteralPath $ZipOut -Force }
    Compress-Archive -Path $Stage -DestinationPath $ZipOut -CompressionLevel Optimal

    $Makensis = (Get-Command makensis.exe -ErrorAction SilentlyContinue).Source
    if (-not $Makensis) {
        $fallback = 'C:\Program Files (x86)\NSIS\makensis.exe'
        if (Test-Path -LiteralPath $fallback) { $Makensis = $fallback }
    }
    if (-not $Makensis) {
        $NsisVersion = '3.11'
        # Verified independently from two sources:
        # - Official SourceForge release archive nsis-3.11.zip (2361546 bytes,
        #   sha1 ef7ff767e5cbd9edd22add3a32c9b8f4500bb10d)
        # - ScoopInstaller/Extras commit 3c03a9d0 (bucket/nsis.json for 3.11,
        #   sha1 ef7ff767e5cbd9edd22add3a32c9b8f4500bb10d)
        $NsisSha256 = 'c7d27f780ddb6cffb4730138cd1591e841f4b7edb155856901cdf5f214394fa1'
        $NsisZip = Join-Path $Tmp "nsis-$NsisVersion.zip"
        $NsisUrl = "https://downloads.sourceforge.net/project/nsis/NSIS%203/$NsisVersion/nsis-$NsisVersion.zip"
        # Use curl.exe so SourceForge mirror redirects return the ZIP archive
        # rather than an HTML interstitial page.
        & curl.exe -fsSL --retry 3 --retry-delay 2 -o $NsisZip $NsisUrl
        if ($LASTEXITCODE -ne 0) { throw "Failed to download NSIS $NsisVersion (curl exit $LASTEXITCODE)" }
        $bytes = [System.IO.File]::ReadAllBytes($NsisZip)
        if ($bytes.Length -lt 4 -or $bytes[0] -ne 0x50 -or $bytes[1] -ne 0x4B) {
            $preview = [System.Text.Encoding]::ASCII.GetString($bytes, 0, [Math]::Min(120, $bytes.Length))
            throw "Downloaded NSIS file ($($bytes.Length) bytes) is not a ZIP archive: $preview"
        }
        $ActualSha = (Get-FileHash -Algorithm SHA256 -LiteralPath $NsisZip).Hash.ToLowerInvariant()
        if ($ActualSha -ne $NsisSha256) {
            throw "NSIS SHA-256 mismatch ($($bytes.Length) bytes): got $ActualSha, want $NsisSha256"
        }
        $NsisDir = Join-Path $Tmp 'nsis'
        Expand-Archive -LiteralPath $NsisZip -DestinationPath $NsisDir -Force
        $Makensis = Join-Path $NsisDir "nsis-$NsisVersion\makensis.exe"
    }
    if (-not (Test-Path -LiteralPath $Makensis)) { throw 'NSIS (makensis.exe) is required' }

    $SetupOut = Join-Path $OutputDir 'MeDrop-windows-x64-setup.exe'
    $Nsi = Join-Path $PSScriptRoot 'windows\installer.nsi'
    $Icon = Join-Path $Desktop 'build\windows\icon.ico'
    $DisplayVer = ($Version -replace '[+-].*$', '')
    & $Makensis /V2 "/DVERSION=$DisplayVer" "/DSTAGE_DIR=$Stage" "/DICON_FILE=$Icon" "/DOUT_FILE=$SetupOut" $Nsi
    if ($LASTEXITCODE -ne 0) { throw 'makensis failed' }

    Write-Output "Built:"
    Write-Output "  $ZipOut"
    Write-Output "  $SetupOut"
} finally {
    [System.IO.File]::WriteAllBytes($WailsJson, $OriginalWailsJson)
    Remove-Item -LiteralPath $Tmp -Recurse -Force -ErrorAction SilentlyContinue
}
