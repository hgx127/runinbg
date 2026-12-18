[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [string]$Version,
    [Parameter(Mandatory)]
    [string]$AssetsDirectory,
    [Parameter(Mandatory)]
    [string]$OutputPath,
    [string]$TemplatePath = (Join-Path $PSScriptRoot '..\packaging\scoop\runinbg.json.template')
)

$ErrorActionPreference = 'Stop'
if ($Version -notmatch '^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$') {
    throw 'Version must be a stable MAJOR.MINOR.PATCH value without the v prefix.'
}

$checksumFile = "checksums_$Version.txt"
$checksumLines = Get-Content -LiteralPath (Join-Path $AssetsDirectory $checksumFile)
$hashes = @{}
foreach ($arch in @('amd64', 'arm64')) {
    $name = "runinbg_${Version}_windows_$arch.zip"
    $matchesForFile = @($checksumLines | Where-Object { $_ -match "^[a-fA-F0-9]{64}\s+\*?$([regex]::Escape($name))$" })
    if ($matchesForFile.Count -ne 1) {
        throw "Expected one SHA256 entry for $name in $checksumFile."
    }
    $expected = $matchesForFile[0].Substring(0, 64)
    $path = Join-Path $AssetsDirectory $name
    $actual = (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash
    if ($expected -ne $actual) {
        throw "SHA256 mismatch for $name."
    }
    $hashes[$arch] = $actual
}

$manifest = Get-Content -LiteralPath $TemplatePath -Raw
$manifest = $manifest.Replace('<VERSION>', $Version).
    Replace('<AMD64_SHA256>', $hashes['amd64']).
    Replace('<ARM64_SHA256>', $hashes['arm64'])
if ($manifest -match '<(?:VERSION|AMD64_SHA256|ARM64_SHA256)>') {
    throw 'Scoop manifest template contains unresolved placeholders.'
}
$null = ConvertFrom-Json -InputObject $manifest

$parent = Split-Path -Parent $OutputPath
if ($parent) {
    New-Item -ItemType Directory -Force -Path $parent | Out-Null
}
[IO.File]::WriteAllText($OutputPath, $manifest, [Text.UTF8Encoding]::new($false))
Write-Output "Generated Scoop manifest for runinbg $Version at $OutputPath."
