$ErrorActionPreference = 'Stop'
$root = Join-Path ([IO.Path]::GetTempPath()) ("runinbg-manifest-test-" + [guid]::NewGuid())
$assets = Join-Path $root 'assets'
$output = Join-Path $root 'output'
$generator = Join-Path $PSScriptRoot 'new-winget-manifests.ps1'

try {
    New-Item -ItemType Directory -Path $assets | Out-Null
    $checksums = foreach ($arch in @('amd64', 'arm64')) {
        $name = "runinbg_1.2.3_windows_$arch.zip"
        $file = Join-Path $assets $name
        [IO.File]::WriteAllText($file, "fixture-$arch")
        "$((Get-FileHash $file -Algorithm SHA256).Hash)  $name"
    }
    Set-Content -LiteralPath (Join-Path $assets 'checksums_1.2.3.txt') -Value $checksums
    $params = @{
        Tag = 'v1.2.3'
        PackageIdentifier = 'Example.Runinbg'
        Publisher = 'Example'
        License = 'Example'
        AssetsDirectory = $assets
        OutputDirectory = $output
    }
    & $generator @params
    $installer = Get-Content -Raw (Join-Path $output 'Example.Runinbg.installer.yaml')
    foreach ($value in @('Architecture: x64', 'Architecture: arm64', 'PortableCommandAlias: runinbg', 'releases/download/v1.2.3/runinbg_1.2.3_windows_amd64.zip', 'releases/download/v1.2.3/runinbg_1.2.3_windows_arm64.zip')) {
        if (-not $installer.Contains($value)) { throw "Missing $value in installer manifest." }
    }
    foreach ($line in $checksums) {
        if (-not $installer.Contains($line.Substring(0, 64))) { throw 'Missing installer checksum.' }
    }
    try {
        & $generator @params -Tag 'invalid'
        throw 'Invalid tag was accepted.'
    } catch {
        if ($_.Exception.Message -notmatch 'stable vMAJOR') { throw }
    }
    [IO.File]::AppendAllText((Join-Path $assets 'runinbg_1.2.3_windows_amd64.zip'), 'tampered')
    try {
        & $generator @params
        throw 'Invalid checksum was accepted.'
    } catch {
        if ($_.Exception.Message -notmatch 'SHA256 mismatch') { throw }
    }
    Write-Output 'WinGet manifest generation tests passed.'
} finally {
    if (Test-Path -LiteralPath $root) { Remove-Item -LiteralPath $root -Recurse -Force }
}
