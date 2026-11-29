#Requires -Version 5.1
# InkBridge installer for Windows.
#
# Usage (PowerShell):
#   irm https://robinhoo1973.github.io/InkBridge/install.ps1 | iex
#
# Environment overrides:
#   INKBRIDGE_REPO    GitHub owner/repo (default: robinhoo1973/InkBridge)
#   INKBRIDGE_BRANCH  branch or tag (default: main)
#   INKBRIDGE_HOME    install directory (default: %LOCALAPPDATA%\Programs\InkBridge)
#
# Installs to %LOCALAPPDATA%\Programs\InkBridge, adds it to the user PATH,
# and creates the `inkbridge` command. Old kws.* files are removed.

$ErrorActionPreference = "Stop"
try { [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 } catch {}

$Repo = if ($env:INKBRIDGE_REPO) { $env:INKBRIDGE_REPO } else { "robinhoo1973/InkBridge" }
$Branch = if ($env:INKBRIDGE_BRANCH) { $env:INKBRIDGE_BRANCH } else { "main" }
$LocalBase = if ($env:LOCALAPPDATA) { $env:LOCALAPPDATA } else { Join-Path $env:USERPROFILE "AppData\Local" }
$InstallDir = if ($env:INKBRIDGE_HOME) { $env:INKBRIDGE_HOME } else { Join-Path $LocalBase "Programs\InkBridge" }
$ZipUrl = if ($env:INKBRIDGE_ARCHIVE) { $env:INKBRIDGE_ARCHIVE } else { "https://github.com/$Repo/archive/refs/heads/$Branch.zip" }
$Tmp = Join-Path ([IO.Path]::GetTempPath()) ("inkbridge-" + [Guid]::NewGuid().ToString("N"))

function Write-Say([string]$Text) { Write-Host $Text }
function Fail([string]$Text) { throw $Text }

try {
    Write-Say "Downloading InkBridge ($Repo@$Branch)..."
    New-Item -ItemType Directory -Force -Path $Tmp | Out-Null
    $Zip = Join-Path $Tmp "inkbridge.zip"
    Invoke-WebRequest -UseBasicParsing -Uri $ZipUrl -OutFile $Zip

    $Src = Join-Path $Tmp "src"
    Expand-Archive -Path $Zip -DestinationPath $Src -Force
    $Root = Get-ChildItem -Path $Src -Directory | Select-Object -First 1
    if (-not $Root) { Fail "The downloaded archive is empty." }

    Write-Say "Installing to $InstallDir"
    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
    foreach ($Old in @("kws.py", "kws.sh", "kws.cmd", "kws-installed.cmd")) {
        $OldPath = Join-Path $InstallDir $Old
        if (Test-Path $OldPath) { Remove-Item -Path $OldPath -Force }
    }
    foreach ($Name in @("inkbridge.py", "inkbridge.sh", "inkbridge.cmd", "install.sh", "install.ps1", "install.cmd", "README.md", "CHANGELOG.md", "LICENSE")) {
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

    $UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
    if ($null -eq $UserPath) { $UserPath = "" }
    $Parts = @($UserPath -split ";" | Where-Object { $_ })
    if ($Parts -notcontains $InstallDir) {
        $NewPath = (@($Parts) + $InstallDir) -join ";"
        [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
        Write-Say "Added $InstallDir to the user PATH (new terminals only)"
    }
    $env:Path = "$InstallDir;$env:Path"

    if ($env:INKBRIDGE_SKIP_DEPS -ne "1") {
        Write-Say "Installing/checking runtime components (first run may take a few minutes)..."
        & (Join-Path $InstallDir "inkbridge.cmd") --install --yes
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
