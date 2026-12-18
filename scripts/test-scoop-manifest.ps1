$ErrorActionPreference = 'Stop'
$root = Join-Path ([IO.Path]::GetTempPath()) ('runinbg-scoop-test-' + [guid]::NewGuid())
$assets = Join-Path $root 'assets'
$output = Join-Path $root 'bucket\runinbg.json'
$generator = Join-Path $PSScriptRoot 'new-scoop-manifest.ps1'

try {
    New-Item -ItemType Directory -Force -Path $assets | Out-Null
    $checksums = foreach ($arch in @('amd64', 'arm64')) {
        $name = "runinbg_0.1.2_windows_$arch.zip"
        $file = Join-Path $assets $name
        [IO.File]::WriteAllText($file, "fixture-$arch")
        "$((Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash)  $name"
    }
    Set-Content -LiteralPath (Join-Path $assets 'checksums_0.1.2.txt') -Value $checksums

    & $generator -Version '0.1.2' -AssetsDirectory $assets -OutputPath $output
    $manifest = Get-Content -LiteralPath $output -Raw | ConvertFrom-Json
    if ($manifest.version -ne '0.1.2') { throw 'Incorrect manifest version.' }
    if ($manifest.architecture.'64bit'.url -ne 'https://github.com/hgx127/runinbg/releases/download/v0.1.2/runinbg_0.1.2_windows_amd64.zip') {
        throw 'Incorrect AMD64 versioned archive URL.'
    }
    if ($manifest.architecture.arm64.url -ne 'https://github.com/hgx127/runinbg/releases/download/v0.1.2/runinbg_0.1.2_windows_arm64.zip') {
        throw 'Incorrect ARM64 versioned archive URL.'
    }
    foreach ($arch in @('amd64', 'arm64')) {
        $entry = if ($arch -eq 'amd64') { $manifest.architecture.'64bit' } else { $manifest.architecture.arm64 }
        $expectedHash = (Get-FileHash -LiteralPath (Join-Path $assets "runinbg_0.1.2_windows_$arch.zip") -Algorithm SHA256).Hash
        if ($entry.hash -ne $expectedHash) { throw "Incorrect $arch checksum." }
    }
    if ($manifest.autoupdate.architecture.'64bit'.url -ne 'https://github.com/hgx127/runinbg/releases/download/v$version/runinbg_$version_windows_amd64.zip' -or
        $manifest.autoupdate.architecture.arm64.url -ne 'https://github.com/hgx127/runinbg/releases/download/v$version/runinbg_$version_windows_arm64.zip' -or
        $manifest.autoupdate.hash.url -ne '$baseurl/checksums_$version.txt') {
        throw 'Autoupdate templates do not use the versioned release assets.'
    }

    [IO.File]::AppendAllText((Join-Path $assets 'runinbg_0.1.2_windows_amd64.zip'), 'tampered')
    try {
        & $generator -Version '0.1.2' -AssetsDirectory $assets -OutputPath $output
        throw 'Tampered release archive was accepted.'
    } catch {
        if ($_.Exception.Message -notmatch 'SHA256 mismatch') { throw }
    }
    Write-Output 'Scoop manifest generation tests passed.'
} finally {
    if (Test-Path -LiteralPath $root) { Remove-Item -LiteralPath $root -Recurse -Force }
}
