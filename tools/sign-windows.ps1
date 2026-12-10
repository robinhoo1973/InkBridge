param(
  [Parameter(Mandatory = $true)][string[]]$Files,
  [string]$Certificate = $env:WINDOWS_SIGN_CERT,
  [string]$Password = $env:WINDOWS_SIGN_PASSWORD,
  [string]$Timestamp = "http://timestamp.digicert.com"
)
$ErrorActionPreference = "Stop"
if (-not $Certificate -or -not (Test-Path $Certificate)) { throw "WINDOWS_SIGN_CERT is required" }
$signtool = (Get-Command signtool.exe -ErrorAction SilentlyContinue).Source
if (-not $signtool) {
  $signtool = Get-ChildItem "${env:ProgramFiles(x86)}\Windows Kits\10\bin" -Recurse -Filter signtool.exe |
    Where-Object { $_.FullName -match '\\x64\\' } | Select-Object -Last 1 -ExpandProperty FullName
}
if (-not $signtool) { throw "signtool.exe not found" }
foreach ($file in $Files) {
  if (-not (Test-Path $file)) { throw "missing $file" }
  & $signtool sign /fd SHA256 /f $Certificate /p $Password /tr $Timestamp /td SHA256 $file
  if ($LASTEXITCODE -ne 0) { throw "signing failed: $file" }
  & $signtool verify /pa /v $file
  if ($LASTEXITCODE -ne 0) { throw "verification failed: $file" }
}
