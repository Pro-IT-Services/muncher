<#
.SYNOPSIS
  Builds Muncher's Windows installer, dist\muncher-windows-amd64.msi.

.DESCRIPTION
  Runs on Windows (the release workflow's windows job, or by hand). Takes the
  download scripts/package.sh made, dist\muncher-windows-amd64.zip (Muncher
  and its FFmpeg build), and builds packaging\windows\muncher.wxs with the WiX
  Toolset 5.0.2, installed as a local .NET tool under .tools\wix (needs the
  .NET SDK 8 or newer).

.PARAMETER Version
  The release version, e.g. 0.1.2 or v0.1.2. Default: from git describe.
#>
param([string]$Version = "")

$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")

$WixVersion = "5.0.2"
$Tools = Join-Path (Get-Location) ".tools\wix"
$Wix = Join-Path $Tools "wix.exe"

if (-not $Version) { $Version = (git describe --tags --always 2>$null) }
# An MSI version is three numbers; anything after them (v0.1.2-3-gabc) is dropped.
if ($Version -notmatch '^v?(\d+)\.(\d+)\.(\d+)') { throw "No release version in '$Version': pass -Version 0.1.2" }
$MsiVersion = "$($Matches[1]).$($Matches[2]).$($Matches[3])"

$Zip = "dist\muncher-windows-amd64.zip"
if (-not (Test-Path $Zip)) { throw "$Zip is missing: run scripts/package.sh windows-amd64 first" }

if (-not (Test-Path $Wix)) {
  dotnet tool install wix --version $WixVersion --tool-path $Tools | Out-Host
  if ($LASTEXITCODE -ne 0) { throw "could not install WiX $WixVersion" }
}
# The extensions must match WiX's own version.
foreach ($ext in "WixToolset.Util.wixext", "WixToolset.Firewall.wixext", "WixToolset.UI.wixext") {
  & $Wix extension add -g "$ext/$WixVersion" | Out-Host
  if ($LASTEXITCODE -ne 0) { throw "could not add $ext" }
}

$Work = Join-Path ([IO.Path]::GetTempPath()) ("muncher-msi-" + [guid]::NewGuid())
try {
  Expand-Archive $Zip -DestinationPath $Work
  $Stage = Join-Path $Work "muncher-windows-amd64"
  $Out = "dist\muncher-windows-amd64.msi"
  & $Wix build packaging\windows\muncher.wxs -arch x64 `
    -ext "WixToolset.Util.wixext/$WixVersion" -ext "WixToolset.Firewall.wixext/$WixVersion" -ext "WixToolset.UI.wixext/$WixVersion" `
    -d "Version=$MsiVersion" -d "StageDir=$Stage" `
    -d "IconFile=packaging\windows\muncher.ico" -d "LicenseFile=packaging\windows\license.rtf" `
    -o $Out | Out-Host
  if ($LASTEXITCODE -ne 0) { throw "wix build failed" }
  Remove-Item "dist\muncher-windows-amd64.wixpdb" -ErrorAction SilentlyContinue
  "packaged $Out ($([math]::Round((Get-Item $Out).Length / 1MB)) MB, version $MsiVersion)"
} finally {
  Remove-Item $Work -Recurse -Force -ErrorAction SilentlyContinue
}
