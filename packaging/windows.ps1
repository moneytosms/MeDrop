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
        & $WailsBin build -platform windows/amd64 -webview2 error -s -skipbindings -nosyncgomod -m -trimpath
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
                & go build -mod=readonly -trimpath -buildvcs=false "-ldflags=-X main.releaseVersion=$Version" -o $outExe "./cmd/$cmd"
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
        $NsisSha256 = 'c7d27f780ddb6cffb4730138cd1591e841f4b7edb155856901cdf5f214394fa1'
        $NsisZip = Join-Path $Tmp "nsis-$NsisVersion.zip"
        $NsisUrl = "https://downloads.sourceforge.net/project/nsis/NSIS%203/$NsisVersion/nsis-$NsisVersion.zip"
        [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
        $downloaded = $false
        for ($attempt = 1; $attempt -le 3; $attempt++) {
            try {
                Invoke-WebRequest -UseBasicParsing -Uri $NsisUrl -OutFile $NsisZip
                $downloaded = $true
                break
            } catch {
                if ($attempt -eq 3) { throw }
                Start-Sleep -Seconds 2
            }
        }
        if (-not $downloaded) { throw 'Failed to download NSIS' }
        $ActualSha = (Get-FileHash -Algorithm SHA256 -LiteralPath $NsisZip).Hash.ToLowerInvariant()
        if ($ActualSha -ne $NsisSha256) {
            throw "NSIS SHA-256 mismatch: got $ActualSha, want $NsisSha256"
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
