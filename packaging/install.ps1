# MeDrop installer for Windows (PowerShell 5.1 or 7).
#   irm https://moneytosms.github.io/MeDrop/install.ps1 | iex
# $env:MEDROP_VERSION = '1.0.0' installs one release; the default is the latest.
# $env:MEDROP_CLI = '1' installs only the terminal tools (ARM64 PCs always do).
# Downloads are checked against SHA256SUMS before anything runs.
# Works through iex: no top-level param block and no exit, which would close the window.

function Get-MeDropFile([string]$Url, [string]$Path) {
    $tries = 0
    while ($true) {
        $tries++
        try {
            Invoke-WebRequest -UseBasicParsing -Uri $Url -OutFile $Path
            return
        } catch {
            if ($tries -ge 3) { break }
            Start-Sleep -Seconds 2
        }
    }
    if ($Url -like 'https://github.com/*') {
        $curl = Get-Command curl.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
        if ($curl) {
            foreach ($ip in '185.199.108.133', '185.199.109.133', '185.199.110.133', '185.199.111.133') {
                & $curl.Source -q --fail --silent --show-error --location --proto '=https' --proto-redir '=https' `
                    --tlsv1.2 --retry 3 --connect-timeout 20 `
                    --resolve "release-assets.githubusercontent.com:443:$ip" --output $Path $Url
                if ($LASTEXITCODE -eq 0) { return }
            }
        }
    }
    throw "cannot download $($Url.Split('/')[-1]); nothing was installed"
}

function Test-MeDropSum([string]$Sums, [string]$Name, [string]$Path) {
    $hits = @()
    foreach ($line in Get-Content -LiteralPath $Sums) {
        if ($line -match '^([0-9A-Fa-f]{64}) [ *]?(.+)$' -and $Matches[2].Trim() -eq $Name) {
            $hits += $Matches[1].ToLower()
        }
    }
    if ($hits.Count -ne 1) { throw "SHA256SUMS has no single valid line for $Name; nothing was installed" }
    $got = (Get-FileHash -Algorithm SHA256 -LiteralPath $Path).Hash.ToLower()
    if ($got -ne $hits[0]) { throw "SHA-256 mismatch for $Name; nothing was installed" }
}

function Install-MeDrop {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'
    try {
        [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
    } catch { }

    $arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
    switch ($arch) {
        'AMD64' { $cpu = 'x64' }
        'ARM64' { $cpu = 'arm64' }
        default { throw "MeDrop needs a 64-bit Windows PC (x64 or ARM64); this one is $arch." }
    }

    if ($env:MEDROP_VERSION) {
        if ($env:MEDROP_VERSION -notmatch '^[0-9A-Za-z.+-]+$') {
            throw 'MEDROP_VERSION may contain only letters, digits, dot, plus and dash.'
        }
        $release = "https://github.com/moneytosms/MeDrop/releases/download/v$($env:MEDROP_VERSION)"
        Write-Host "Installing MeDrop $($env:MEDROP_VERSION)"
    } else {
        $release = 'https://github.com/moneytosms/MeDrop/releases/latest/download'
        Write-Host 'Installing latest MeDrop'
    }

    $cliOnly = ($cpu -eq 'arm64') -or ($env:MEDROP_CLI -eq '1')
    if ($cliOnly) { $asset = "medrop-cli-windows-$cpu.zip" } else { $asset = 'MeDrop-windows-x64-setup.exe' }

    $work = Join-Path ([IO.Path]::GetTempPath()) ('medrop-' + [guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory -Path $work | Out-Null
    try {
        $sums = Join-Path $work 'SHA256SUMS'
        Get-MeDropFile "$release/SHA256SUMS" $sums
        $file = Join-Path $work $asset
        Get-MeDropFile "$release/$asset" $file
        Test-MeDropSum $sums $asset $file

        if (-not $cliOnly) {
            $setup = Start-Process -FilePath $file -ArgumentList '/S' -Wait -PassThru
            if ($setup.ExitCode -ne 0) { throw "the MeDrop installer stopped with code $($setup.ExitCode)" }
            Write-Host 'Done. Open MeDrop from the Start menu'
            return
        }

        $stage = Join-Path $work 'cli'
        Expand-Archive -LiteralPath $file -DestinationPath $stage -Force
        $tools = 'share.exe', 'shared.exe', 'share-lan.exe', 'share-pair.exe'
        foreach ($tool in $tools) {
            if (-not (Test-Path -LiteralPath (Join-Path $stage $tool) -PathType Leaf)) {
                throw "the terminal tools archive has no $tool; nothing was installed"
            }
        }
        $version = (& (Join-Path $stage 'share.exe') --json version | Out-String)
        if ($LASTEXITCODE -ne 0 -or $version -notmatch '"version"') {
            throw 'the downloaded share does not run; nothing was installed'
        }

        $dest = Join-Path $env:LOCALAPPDATA 'Programs\MeDrop'
        New-Item -ItemType Directory -Force -Path $dest | Out-Null
        foreach ($tool in $tools) {
            Copy-Item -LiteralPath (Join-Path $stage $tool) -Destination (Join-Path $dest $tool) -Force
        }

        $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
        $parts = @($userPath -split ';' | Where-Object { $_ })
        $listed = $parts | Where-Object { $_.TrimEnd('\') -ieq $dest.TrimEnd('\') }
        if (-not $listed) {
            [Environment]::SetEnvironmentVariable('Path', (@($parts) + $dest) -join ';', 'User')
            Write-Host "Added $dest to your user PATH. Open a new terminal to use it."
        }
        Write-Host 'Done. Run: share tui'
    } finally {
        Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
    }
}

try {
    Install-MeDrop
} catch {
    Write-Host "MeDrop: $($_.Exception.Message)" -ForegroundColor Red
}
