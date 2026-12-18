[CmdletBinding()]
param(
    [Parameter(Mandatory)] [string]$Tag,
    [Parameter(Mandatory)] [string]$PackageIdentifier,
    [Parameter(Mandatory)] [string]$Publisher,
    [Parameter(Mandatory)] [string]$License,
    [Parameter(Mandatory)] [string]$AssetsDirectory,
    [Parameter(Mandatory)] [string]$OutputDirectory
)

$ErrorActionPreference = 'Stop'
if ($Tag -notmatch '^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$') {
    throw 'WinGet generation requires a stable vMAJOR.MINOR.PATCH tag.'
}
if ($PackageIdentifier -notmatch '^[A-Za-z0-9][A-Za-z0-9-]*(\.[A-Za-z0-9][A-Za-z0-9-]*)+$') {
    throw 'PackageIdentifier must contain valid dot-separated publisher and package names.'
}
if ([string]::IsNullOrWhiteSpace($Publisher) -or [string]::IsNullOrWhiteSpace($License)) {
    throw 'Publisher and License must be provided.'
}
$version = $Tag.Substring(1)
$hashes = @{}
$checksumFile = "checksums_$version.txt"
$lines = Get-Content -LiteralPath (Join-Path $AssetsDirectory $checksumFile)
foreach ($arch in @('amd64', 'arm64')) {
    $name = "runinbg_${version}_windows_$arch.zip"
    $matchesForFile = @($lines | Where-Object { $_ -match "^[a-fA-F0-9]{64}\s+\*?$([regex]::Escape($name))$" })
    if ($matchesForFile.Count -ne 1) { throw "Expected one SHA256 entry for $name." }
    $expected = $matchesForFile[0].Substring(0, 64)
    $actual = (Get-FileHash -LiteralPath (Join-Path $AssetsDirectory $name) -Algorithm SHA256).Hash
    if ($expected -ne $actual) { throw "SHA256 mismatch for $name." }
    $hashes[$arch] = $actual
}

$id = ConvertTo-Json -Compress -InputObject $PackageIdentifier
$ver = ConvertTo-Json -Compress -InputObject $version
$publisherValue = ConvertTo-Json -Compress -InputObject $Publisher
$licenseValue = ConvertTo-Json -Compress -InputObject $License
$baseUrl = "https://github.com/hgx127/runinbg/releases/download/$Tag"
New-Item -ItemType Directory -Force -Path $OutputDirectory | Out-Null
@"
# yaml-language-server: `$schema=https://aka.ms/winget-manifest.version.1.12.0.schema.json
PackageIdentifier: $id
PackageVersion: $ver
DefaultLocale: en-US
ManifestType: version
ManifestVersion: 1.12.0
"@ | Set-Content -LiteralPath (Join-Path $OutputDirectory "$PackageIdentifier.yaml") -Encoding utf8NoBOM
@"
# yaml-language-server: `$schema=https://aka.ms/winget-manifest.defaultLocale.1.12.0.schema.json
PackageIdentifier: $id
PackageVersion: $ver
PackageLocale: en-US
Publisher: $publisherValue
PackageName: runinbg
PackageUrl: https://github.com/hgx127/runinbg
License: $licenseValue
ShortDescription: Windows detached job manager
ManifestType: defaultLocale
ManifestVersion: 1.12.0
"@ | Set-Content -LiteralPath (Join-Path $OutputDirectory "$PackageIdentifier.locale.en-US.yaml") -Encoding utf8NoBOM
@"
# yaml-language-server: `$schema=https://aka.ms/winget-manifest.installer.1.12.0.schema.json
PackageIdentifier: $id
PackageVersion: $ver
InstallerType: zip
NestedInstallerType: portable
NestedInstallerFiles:
  - RelativeFilePath: runinbg.exe
    PortableCommandAlias: runinbg
Installers:
  - Architecture: x64
    InstallerUrl: $baseUrl/runinbg_${version}_windows_amd64.zip
    InstallerSha256: $($hashes['amd64'])
  - Architecture: arm64
    InstallerUrl: $baseUrl/runinbg_${version}_windows_arm64.zip
    InstallerSha256: $($hashes['arm64'])
ManifestType: installer
ManifestVersion: 1.12.0
"@ | Set-Content -LiteralPath (Join-Path $OutputDirectory "$PackageIdentifier.installer.yaml") -Encoding utf8NoBOM
