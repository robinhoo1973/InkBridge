#Requires -Version 5.1
# InkBridge GUI installer for Windows.
#
# Usage (PowerShell):
#   irm https://robinhoo1973.github.io/InkBridge/install.ps1 | iex
#
# Environment overrides:
#   INKBRIDGE_REPO          GitHub owner/repo (default: robinhoo1973/InkBridge)
#   INKBRIDGE_TAG           exact release tag, e.g. v0.1.0-r1
#   INKBRIDGE_HOME          install directory (default: %LOCALAPPDATA%\Programs\InkBridge)
#   INKBRIDGE_ARCHIVE       local/alternative GUI archive path or URL
#   INKBRIDGE_RELEASE_BASE  override release download base URL
#   INKBRIDGE_API_BASE      override GitHub API base URL
#
# Installs the single GUI (inkbridge.exe) and adds its directory to the user
# PATH. The pre-rename inkbridge-gui.exe is removed from older installs; the
# new GUI takes over the previous console launcher's inkbridge name.

$PreviousErrorActionPreference = $ErrorActionPreference
$ErrorActionPreference = "Stop"
try { [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 } catch {}

function Write-Say([string]$Text) { Write-Host $Text }
function Fail([string]$Text) { throw $Text }

$Repo = if ($env:INKBRIDGE_REPO) { $env:INKBRIDGE_REPO } else { "robinhoo1973/InkBridge" }
$Tag = if ($env:INKBRIDGE_TAG) { $env:INKBRIDGE_TAG } else { "" }
$ApiBase = if ($env:INKBRIDGE_API_BASE) { $env:INKBRIDGE_API_BASE } else { "https://api.github.com" }
$LocalBase = if ($env:LOCALAPPDATA) { $env:LOCALAPPDATA } else { Join-Path $env:USERPROFILE "AppData\Local" }
if ($env:INKBRIDGE_HOME) {
    if ($env:INKBRIDGE_HOME.Contains(";")) { Fail "INKBRIDGE_HOME must not contain ';'." }
    $InstallDir = [IO.Path]::GetFullPath($env:INKBRIDGE_HOME).TrimEnd('\')
} else {
    $InstallDir = Join-Path $LocalBase "Programs\InkBridge"
}
$Tmp = Join-Path ([IO.Path]::GetTempPath()) ("inkbridge-" + [Guid]::NewGuid().ToString("N"))

try {
    New-Item -ItemType Directory -Force -Path $Tmp | Out-Null
    Write-Say "Installing InkBridge GUI to $InstallDir"
    New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null

    # A machine-wide or custom-home copy earlier in PATH can shadow this one.
    $OtherDirs = @(
        (Join-Path $env:ProgramFiles "InkBridge"),
        (Join-Path $LocalBase "Programs\InkBridge")
    )
    $ProgramFilesX86 = [Environment]::GetEnvironmentVariable("ProgramFiles(x86)")
    if ($ProgramFilesX86) { $OtherDirs += Join-Path $ProgramFilesX86 "InkBridge" }
    $OtherInstalls = @($OtherDirs | Where-Object {
        if (-not $_ -or ($_.TrimEnd('\') -ieq $InstallDir.TrimEnd('\'))) { return $false }
        (Test-Path -LiteralPath (Join-Path $_ "inkbridge.exe")) -or
        (Test-Path -LiteralPath (Join-Path $_ "inkbridge-gui.exe"))
    })
    if ($OtherInstalls.Count -gt 0) {
        Write-Warning ("Another InkBridge install was found at: " + ($OtherInstalls -join ", ") + ". PATH order decides which copy runs; uninstall the old copy if the wrong version starts.")
    }

    # RuntimeInformation reports the OS, not the PowerShell process, so an
    # emulated x64 shell on Windows ARM64 still selects the native arm64 asset.
    $OSArch = ""
    try { $OSArch = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString() } catch {}
    switch ($OSArch) {
        "Arm64" { $Arch = "arm64" }
        "X64" { $Arch = "amd64" }
        "X86" { Fail "32-bit Windows is not supported; use a 64-bit Windows release." }
        default {
            # Fallback for older .NET: PROCESSOR_ARCHITEW6432 tells an x64
            # PowerShell (under WOW64) what the real OS architecture is.
            $ProcArch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
            switch ($ProcArch) {
                "ARM64" { $Arch = "arm64" }
                "AMD64" { $Arch = "amd64" }
                "x86" { Fail "32-bit Windows is not supported; use a 64-bit Windows release." }
                default { Fail "Unsupported architecture: $ProcArch" }
            }
        }
    }

    # A local archive is trusted like a manual download and works offline; do
    # not require GitHub API access just to learn a tag for it.
    $LocalArchive = if ($env:INKBRIDGE_ARCHIVE) {
        Test-Path -LiteralPath $env:INKBRIDGE_ARCHIVE -PathType Leaf -ErrorAction SilentlyContinue
    } else { $false }
    if (-not $Tag -and -not $LocalArchive) {
        $Latest = Invoke-RestMethod -UseBasicParsing -TimeoutSec 60 -Uri "$ApiBase/repos/$Repo/releases/latest"
        $Tag = $Latest.tag_name
    }
    if ($Tag -and -not ($Tag -cmatch '^v[0-9]+\.[0-9]+\.[0-9]+-r[0-9]+$')) {
        Fail "Invalid release tag: $Tag"
    }

    if ($LocalArchive) {
        $Archive = $env:INKBRIDGE_ARCHIVE
        $Zip = Join-Path $Tmp ([IO.Path]::GetFileName($Archive))
        Copy-Item -LiteralPath $Archive -Destination $Zip -Force
    } else {
        if (-not $Tag) { Fail "INKBRIDGE_TAG is required when INKBRIDGE_ARCHIVE is not a local file." }
        $Asset = "inkbridge_$($Tag.Substring(1))_windows_${Arch}_go.zip"
        $Base = if ($env:INKBRIDGE_RELEASE_BASE) { $env:INKBRIDGE_RELEASE_BASE } else { "https://github.com/$Repo/releases/download/$Tag" }
        $Archive = if ($env:INKBRIDGE_ARCHIVE) { $env:INKBRIDGE_ARCHIVE } else { "$Base/$Asset" }
        $Zip = Join-Path $Tmp $Asset

        if ($env:INKBRIDGE_ARCHIVE) {
            # A URL override (mirror) still gets the official checksum check.
            Invoke-WebRequest -UseBasicParsing -TimeoutSec 120 -Uri $Archive -OutFile $Zip
        } else {
            Write-Say "Downloading InkBridge GUI $Tag (windows/$Arch)..."
            Invoke-WebRequest -UseBasicParsing -TimeoutSec 120 -Uri $Archive -OutFile $Zip
        }
        $SumsPath = Join-Path $Tmp "SHA256SUMS"
        Invoke-WebRequest -UseBasicParsing -TimeoutSec 60 -Uri "$Base/SHA256SUMS" -OutFile $SumsPath
        $Line = Get-Content $SumsPath | Where-Object { $_ -match "  $([regex]::Escape($Asset))$" } | Select-Object -First 1
        if (-not $Line) { Fail "SHA256SUMS does not contain $Asset" }
        $Want = ($Line -split '\s+')[0].ToLowerInvariant()
        $Got = (Get-FileHash -Algorithm SHA256 -Path $Zip).Hash.ToLowerInvariant()
        if ($Want -ne $Got) { Fail "SHA-256 mismatch for $Asset" }
    }

    # Validate the archive before touching the live install directory.
    $Stage = Join-Path $Tmp "stage"
    Expand-Archive -Path $Zip -DestinationPath $Stage -Force
    $StagedGui = Join-Path $Stage "inkbridge.exe"
    if (-not (Test-Path -LiteralPath $StagedGui)) { Fail "GUI binary missing from archive" }

    # Only processes started from this exact directory may be stopped. A raw
    # prefix check would also match a sibling ...\InkBridgeOld directory.
    $InInstallDir = {
        try {
            if (-not $_.Path) { return $false }
            $dir = [IO.Path]::GetDirectoryName($_.Path)
            return $dir -and ($dir.TrimEnd('\') -ieq $InstallDir.TrimEnd('\'))
        } catch { return $false }
    }

    # Stop the current name, the pre-rename -gui name, and the old console
    # launcher that shared the inkbridge name.
    $Running = @(
        Get-Process -Name "inkbridge-gui" -ErrorAction SilentlyContinue |
            Where-Object $InInstallDir
        Get-Process -Name "inkbridge" -ErrorAction SilentlyContinue |
            Where-Object $InInstallDir
    )
    if ($Running.Count -gt 0) {
        foreach ($Proc in $Running) {
            try { $null = $Proc.CloseMainWindow() } catch {}
        }
        # The app's own shutdown budget is up to 5s (3s workers + 2s service).
        $Running | Wait-Process -Timeout 8 -ErrorAction SilentlyContinue
        $Running | Stop-Process -Force -ErrorAction SilentlyContinue
    }

    # Replace through a sibling file + File.Replace. A failed copy must never
    # leave a truncated exe or a deleted old GUI behind.
    $Gui = Join-Path $InstallDir "inkbridge.exe"
    $NewGui = Join-Path $InstallDir "inkbridge.exe.new"
    $OldGui = Join-Path $InstallDir "inkbridge.exe.old"
    Copy-Item -LiteralPath $StagedGui -Destination $NewGui -Force
    Remove-Item -LiteralPath $OldGui -Force -ErrorAction SilentlyContinue
    if (Test-Path -LiteralPath $Gui) {
        try {
            [IO.File]::Replace($NewGui, $Gui, $OldGui, $true)
        } catch {
            # Fallback for filesystems without ReplaceFile support.
            Move-Item -LiteralPath $Gui -Destination $OldGui -Force
            try {
                Move-Item -LiteralPath $NewGui -Destination $Gui -Force
            } catch {
                $RestoreErr = $null
                try { Move-Item -LiteralPath $OldGui -Destination $Gui -Force } catch { $RestoreErr = $_ }
                if ($RestoreErr) {
                    Fail "GUI replacement failed and the old binary could not be restored: $($RestoreErr.Exception.Message)"
                }
                throw
            }
        }
        Remove-Item -LiteralPath $OldGui -Force -ErrorAction SilentlyContinue
    } else {
        Move-Item -LiteralPath $NewGui -Destination $Gui -Force
    }
    Remove-Item -LiteralPath $NewGui -Force -ErrorAction SilentlyContinue

    foreach ($Name in @("build-info.json", "README.md", "LICENSE")) {
        $Source = Join-Path $Stage $Name
        if (Test-Path -LiteralPath $Source) {
            try {
                Copy-Item -LiteralPath $Source -Destination (Join-Path $InstallDir $Name) -Force
            } catch {
                Write-Warning "Could not update ${Name}: $($_.Exception.Message)"
            }
        }
    }

    # Previous names: the -gui binary, the console launchers and kws.
    # Never match BaseName "inkbridge"; that is the current GUI.
    $Retired = {
        $_.BaseName -eq "inkbridge-gui" -or
        $_.BaseName -eq "kws" -or
        $_.Name -in @("inkbridge.cmd", "inkbridge.py", "inkbridge.sh", "kws-installed.cmd")
    }
    Get-ChildItem -Path $InstallDir -File -ErrorAction SilentlyContinue |
        Where-Object $Retired |
        Remove-Item -Force -ErrorAction SilentlyContinue
    # Older installs left version.txt, which overrides build-info.json.
    Remove-Item -LiteralPath (Join-Path $InstallDir "version.txt") -Force -ErrorAction SilentlyContinue
    if (Test-Path -LiteralPath (Join-Path $InstallDir "inkbridge-gui.exe")) {
        Write-Warning "The previous inkbridge-gui.exe is still in use and could not be removed. Close old terminals and rerun the installer."
    }
    # A custom INKBRIDGE_HOME can leave an old per-user install behind; there
    # the bare inkbridge name is the previous console CLI, so remove it too.
    $LegacyDir = Join-Path $LocalBase "Programs\InkBridge"
    if ($LegacyDir -ne $InstallDir -and (Test-Path -LiteralPath $LegacyDir)) {
        $RetiredLegacy = {
            $_.BaseName -eq "inkbridge" -or
            $_.BaseName -eq "inkbridge-gui" -or
            $_.BaseName -eq "kws" -or
            $_.Name -in @("inkbridge.cmd", "inkbridge.py", "inkbridge.sh", "kws-installed.cmd")
        }
        Get-ChildItem -Path $LegacyDir -File -ErrorAction SilentlyContinue |
            Where-Object $RetiredLegacy |
            Remove-Item -Force -ErrorAction SilentlyContinue
        Remove-Item -LiteralPath (Join-Path $LegacyDir "version.txt") -Force -ErrorAction SilentlyContinue
    }

    # Preserve the registry value kind. [Environment]::SetEnvironmentVariable
    # reads an expanded PATH and writes REG_SZ, which loses %VAR% entries.
    $PathKey = $null
    try {
        $PathKey = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey("Environment", $true)
        if (-not $PathKey) { $PathKey = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey("Environment") }
        $PathKind = [Microsoft.Win32.RegistryValueKind]::ExpandString
        try {
            $ExistingKind = $PathKey.GetValueKind("Path")
            if ($ExistingKind -eq [Microsoft.Win32.RegistryValueKind]::String -or
                $ExistingKind -eq [Microsoft.Win32.RegistryValueKind]::ExpandString) {
                $PathKind = $ExistingKind
            }
        } catch {}
        $UserPath = [string]$PathKey.GetValue("Path", "", [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $Parts = @($UserPath -split ";" | Where-Object { $_ })
        $Normalized = $InstallDir.TrimEnd('\')
        $Present = @($Parts | Where-Object {
            $Expanded = [Environment]::ExpandEnvironmentVariables($_.Trim().Trim('"'))
            $Expanded.TrimEnd('\') -ieq $Normalized
        }).Count -gt 0
        if (-not $Present) {
            $NewPath = (@($Parts) + $Normalized) -join ";"
            $PathKey.SetValue("Path", $NewPath, $PathKind)
            # Registry writes do not broadcast; make Explorer's new terminals
            # pick up the user PATH without requiring a sign-out.
            try {
                Add-Type -Namespace InkBridge -Name NativeMethods -MemberDefinition @'
[DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Auto)]
public static extern IntPtr SendMessageTimeout(IntPtr hWnd, uint Msg, UIntPtr wParam, string lParam, uint fuFlags, uint uTimeout, out UIntPtr lpdwResult);
'@
                $BroadcastResult = [UIntPtr]::Zero
                [void][InkBridge.NativeMethods]::SendMessageTimeout([IntPtr]0xffff, 0x001A, [UIntPtr]::Zero, "Environment", 2, 5000, [ref]$BroadcastResult)
            } catch {}
            Write-Say "Added $InstallDir to the user PATH (new terminals only)"
        }
    } catch {
        Write-Warning "Could not update the user PATH: $($_.Exception.Message)"
    } finally {
        if ($PathKey) { $PathKey.Close() }
    }
    $env:Path = "$InstallDir;$env:Path"

    Write-Host ""
    Write-Say "InkBridge GUI installed."
    Write-Say "  Program dir: $InstallDir"
    Write-Say "  Executable:  $Gui"
    Write-Say "  Command:     inkbridge"
    Write-Say "  If the command is not found, open a new terminal."
}
finally {
    $ErrorActionPreference = $PreviousErrorActionPreference
    if (Test-Path $Tmp) { Remove-Item -Path $Tmp -Recurse -Force -ErrorAction SilentlyContinue }
}
