#Requires -Version 5.1
# InkBridge installer for Windows.
#
# Usage (PowerShell):
#   irm https://robinhoo1973.github.io/InkBridge/install.ps1 | iex
#
# Environment overrides:
#   INKBRIDGE_REPO    GitHub owner/repo (default: robinhoo1973/InkBridge)
#   INKBRIDGE_BRANCH  branch for the Python runtime (default: main)
#   INKBRIDGE_RUNTIME python|go|auto (auto: go when INKBRIDGE_TAG is set)
#   INKBRIDGE_TAG     exact release tag, e.g. v1.2.0-r1
#   INKBRIDGE_HOME    install directory (default: %LOCALAPPDATA%\Programs\InkBridge)
#
# Installs to %LOCALAPPDATA%\Programs\InkBridge, adds it to the user PATH,
# and creates the `inkbridge` command. Old kws.* files are removed.

$ErrorActionPreference = "Stop"
try { [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 } catch {}

$Repo = if ($env:INKBRIDGE_REPO) { $env:INKBRIDGE_REPO } else { "robinhoo1973/InkBridge" }
$Branch = if ($env:INKBRIDGE_BRANCH) { $env:INKBRIDGE_BRANCH } else { "main" }
$Tag = if ($env:INKBRIDGE_TAG) { $env:INKBRIDGE_TAG } else { "" }
$Runtime = if ($env:INKBRIDGE_RUNTIME) { $env:INKBRIDGE_RUNTIME } else { "auto" }
$ApiBase = if ($env:INKBRIDGE_API_BASE) { $env:INKBRIDGE_API_BASE } else { "https://api.github.com" }
if ($Runtime -eq "auto") {
    if ($Tag) {
        $Runtime = "go"
    } else {
        try {
            $Latest = Invoke-RestMethod -UseBasicParsing -Uri "$ApiBase/repos/$Repo/releases/latest"
            $AssetNames = @($Latest.assets | ForEach-Object { $_.name }) -join " "
            if ($AssetNames -match "_go\.zip") {
                $Tag = $Latest.tag_name
                $Runtime = "go"
            } else {
                $Runtime = "python"
            }
        } catch {
            $Runtime = "python"
        }
    }
}
if ($Tag -and -not ($Tag -match '^v[0-9]+\.[0-9]+\.[0-9]+-r[0-9]+$')) { throw "Invalid INKBRIDGE_TAG: $Tag" }
$LocalBase = if ($env:LOCALAPPDATA) { $env:LOCALAPPDATA } else { Join-Path $env:USERPROFILE "AppData\Local" }
$InstallDir = if ($env:INKBRIDGE_HOME) { $env:INKBRIDGE_HOME } else { Join-Path $LocalBase "Programs\InkBridge" }
$ZipUrl = if ($env:INKBRIDGE_ARCHIVE) {
    $env:INKBRIDGE_ARCHIVE
} elseif ($Tag) {
    "https://github.com/$Repo/archive/refs/tags/$Tag.zip"
} else {
    "https://github.com/$Repo/archive/refs/heads/$Branch.zip"
}
$Tmp = Join-Path ([IO.Path]::GetTempPath()) ("inkbridge-" + [Guid]::NewGuid().ToString("N"))

function Write-Say([string]$Text) { Write-Host $Text }
function Fail([string]$Text) { throw $Text }

try {
    New-Item -ItemType Directory -Force -Path $Tmp | Out-Null
    Write-Say "Installing to $InstallDir"
    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    foreach ($Old in @("kws.py", "kws.sh", "kws.cmd", "kws-installed.cmd")) {
        $OldPath = Join-Path $InstallDir $Old
        if (Test-Path $OldPath) { Remove-Item -Path $OldPath -Force }
    }

    if ($Runtime -eq "go") {
        foreach ($PythonFile in @("inkbridge.py", "inkbridge.sh", "inkbridge.cmd", "kws.py", "kws.sh", "kws.cmd")) {
            Remove-Item -Path (Join-Path $InstallDir $PythonFile) -Force -ErrorAction SilentlyContinue
        }
        foreach ($OldCommand in @("inkbridge", "kws", "kws.cmd")) {
            Remove-Item -Path (Join-Path $InstallDir $OldCommand) -Force -ErrorAction SilentlyContinue
        }
        $Arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
        if (-not $Tag) {
            $Latest = Invoke-RestMethod -UseBasicParsing -Uri "https://api.github.com/repos/$Repo/releases/latest"
            $Tag = $Latest.tag_name
        }
        if (-not ($Tag -match '^v[0-9]+\.[0-9]+\.[0-9]+-r[0-9]+$')) { Fail "Invalid release tag: $Tag" }
        $Asset = "inkbridge_$($Tag.Substring(1))_windows_${Arch}_go.zip"
        $Base = if ($env:INKBRIDGE_RELEASE_BASE) { $env:INKBRIDGE_RELEASE_BASE } else { "https://github.com/$Repo/releases/download/$Tag" }
        Write-Say "Downloading InkBridge Go $Tag (windows/$Arch)..."
        $Zip = Join-Path $Tmp $Asset
        Invoke-WebRequest -UseBasicParsing -Uri "$Base/$Asset" -OutFile $Zip
        $SumsPath = Join-Path $Tmp "SHA256SUMS"
        Invoke-WebRequest -UseBasicParsing -Uri "$Base/SHA256SUMS" -OutFile $SumsPath
        $Line = Get-Content $SumsPath | Where-Object { $_ -match "  $([regex]::Escape($Asset))$" } | Select-Object -First 1
        if (-not $Line) { Fail "SHA256SUMS does not contain $Asset" }
        $Want = ($Line -split '\s+')[0].ToLowerInvariant()
        $Got = (Get-FileHash -Algorithm SHA256 -Path $Zip).Hash.ToLowerInvariant()
        if ($Want -ne $Got) { Fail "SHA-256 mismatch for $Asset" }
        Expand-Archive -Path $Zip -DestinationPath $InstallDir -Force
        Remove-Item -Path (Join-Path $InstallDir "inkbridge.cmd") -Force -ErrorAction SilentlyContinue
        $Launch = "inkbridge.exe"
    } else {
        if ($Tag -and -not $env:INKBRIDGE_ARCHIVE) {
            $Asset = "inkbridge_$($Tag.Substring(1))_source.zip"
            $Base = if ($env:INKBRIDGE_RELEASE_BASE) { $env:INKBRIDGE_RELEASE_BASE } else { "https://github.com/$Repo/releases/download/$Tag" }
            Write-Say "Downloading InkBridge source $Tag..."
            $Zip = Join-Path $Tmp $Asset
            Invoke-WebRequest -UseBasicParsing -Uri "$Base/$Asset" -OutFile $Zip
            $SumsPath = Join-Path $Tmp "SHA256SUMS"
            Invoke-WebRequest -UseBasicParsing -Uri "$Base/SHA256SUMS" -OutFile $SumsPath
            $Line = Get-Content $SumsPath | Where-Object { $_ -match "  $([regex]::Escape($Asset))$" } | Select-Object -First 1
            if (-not $Line) { Fail "SHA256SUMS does not contain $Asset" }
            $Want = ($Line -split '\s+')[0].ToLowerInvariant()
            $Got = (Get-FileHash -Algorithm SHA256 -Path $Zip).Hash.ToLowerInvariant()
            if ($Want -ne $Got) { Fail "SHA-256 mismatch for $Asset" }
        } else {
            $ArchiveLabel = if ($Tag) { $Tag } else { $Branch }
            Write-Say "Downloading InkBridge ($Repo@$ArchiveLabel)..."
            $Zip = Join-Path $Tmp "inkbridge.zip"
            Invoke-WebRequest -UseBasicParsing -Uri $ZipUrl -OutFile $Zip
        }
        $Src = Join-Path $Tmp "src"
        Expand-Archive -Path $Zip -DestinationPath $Src -Force
        $Root = Get-ChildItem -Path $Src -Directory | Select-Object -First 1
        if (-not $Root) { Fail "The downloaded archive is empty." }
        foreach ($Name in @("inkbridge.py", "inkbridge.sh", "inkbridge.cmd", "install.sh", "install.ps1", "install.cmd", "README.md", "CHANGELOG.md", "LICENSE", "version.txt", "build-info.json")) {
            $Source = Join-Path $Root.FullName $Name
            if (Test-Path $Source) {
                Copy-Item -Path $Source -Destination (Join-Path $InstallDir $Name) -Force
            }
        }
        $Docs = Join-Path $Root.FullName "docs"
        if (Test-Path $Docs) {
            $DocsTarget = Join-Path $InstallDir "docs"
            New-Item -ItemType Directory -Force -Path $DocsTarget | Out-Null
            Copy-Item -Path (Join-Path $Docs "*") -Destination $DocsTarget -Recurse -Force
        }
        $Launch = "inkbridge.cmd"
    }

    $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if ($null -eq $UserPath) { $UserPath = "" }
    $Parts = @($UserPath -split ";" | Where-Object { $_ })
    if ($Parts -notcontains $InstallDir) {
        $NewPath = (@($Parts) + $InstallDir) -join ";"
        [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
        Write-Say "Added $InstallDir to the user PATH (new terminals only)"
    }
    $env:Path = "$InstallDir;$env:Path"

    if ($env:INKBRIDGE_SKIP_DEPS -ne "1" -and $Runtime -ne "go") {
        Write-Say "Installing/checking runtime components (first run may take a few minutes)..."
        & (Join-Path $InstallDir $Launch) --install --yes
        if ($LASTEXITCODE -ne 0) {
            Write-Warning "Some components could not be installed; inkbridge will retry on first launch."
        }
    }

    Write-Host ""
    Write-Say "InkBridge installed."
    Write-Say "  Program dir: $InstallDir"
    Write-Say "  Command:     inkbridge"
    Write-Say "  If the command is not found, open a new terminal."
}
finally {
    if (Test-Path $Tmp) { Remove-Item -Path $Tmp -Recurse -Force -ErrorAction SilentlyContinue }
}
