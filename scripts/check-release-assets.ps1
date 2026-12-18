[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [string]$AssetsDirectory,
    [string]$ExpectedVersion,
    [string]$ExpectedCommit
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.IO.Compression.FileSystem

$archives = @(Get-ChildItem -LiteralPath $AssetsDirectory -File -Filter 'runinbg_*_windows_*.zip')
if ($archives.Count -ne 2) {
    throw 'Expected exactly two versioned Windows release archives.'
}
$versions = @{}
$architectures = @{}
foreach ($archive in $archives) {
    if ($archive.Name -notmatch '^runinbg_(.+)_windows_(amd64|arm64)\.zip$') {
        throw "Unexpected archive name: $($archive.Name)"
    }
    $archiveVersion, $architecture = $Matches[1], $Matches[2]
    if ($versions.Count -gt 0 -and -not $versions.ContainsKey($archiveVersion)) {
        throw 'Release archives do not share one version.'
    }
    $versions[$archiveVersion] = $true
    if ($architectures.ContainsKey($architecture)) {
        throw "Duplicate architecture archive: $architecture"
    }
    $architectures[$architecture] = $true
}
if (-not $architectures.ContainsKey('amd64') -or -not $architectures.ContainsKey('arm64')) {
    throw 'Release archives must include amd64 and arm64.'
}
$archiveVersion = @($versions.Keys)[0]
if ($ExpectedVersion -and $archiveVersion -ne $ExpectedVersion) {
    throw "Expected archive version $ExpectedVersion; got $archiveVersion."
}
$checksumsFile = "checksums_$archiveVersion.txt"
$expectedEntries = @(
    'runinbg.exe',
    'README.md',
    'README.en.md',
    'LICENSE',
    'third_party/go-yaml/LICENSE',
    'third_party/go-yaml/NOTICE',
    'third_party/go-yaml/APACHE-2.0.txt'
)
$checksums = @{}
foreach ($line in Get-Content -LiteralPath (Join-Path $AssetsDirectory $checksumsFile)) {
    if ($line -notmatch '^([a-fA-F0-9]{64})\s+\*?(.+?)\s*$') {
        throw "Invalid checksum line: $line"
    }
    if ($checksums.ContainsKey($Matches[2])) {
        throw "Duplicate checksum: $($Matches[2])"
    }
    $checksums[$Matches[2]] = $Matches[1]
}
if ($checksums.Count -ne $archives.Count) {
    throw "$checksumsFile must contain exactly the two release archives."
}

foreach ($archive in $archives) {
    $name = $archive.Name
    $path = Join-Path $AssetsDirectory $name
    if (-not $checksums.ContainsKey($name)) {
        throw "Missing checksum for $name"
    }
    if ((Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash -ne $checksums[$name]) {
        throw "Checksum mismatch for $name"
    }
    $zip = [IO.Compression.ZipFile]::OpenRead((Resolve-Path -LiteralPath $path).Path)
    try {
        $entries = @($zip.Entries | Where-Object { -not $_.FullName.EndsWith('/') } | ForEach-Object { $_.FullName })
        if ($entries.Count -ne $expectedEntries.Count -or (Compare-Object $entries $expectedEntries)) {
            throw "Unexpected contents in ${name}: $($entries -join ', ')"
        }
        if ($name -match '_windows_amd64\.zip$') {
            $tempDir = Join-Path ([IO.Path]::GetTempPath()) ("runinbg-release-check-" + [guid]::NewGuid())
            New-Item -ItemType Directory -Path $tempDir | Out-Null
            $exe = Join-Path $tempDir 'runinbg.exe'
            try {
                [IO.Compression.ZipFileExtensions]::ExtractToFile($zip.GetEntry('runinbg.exe'), $exe)
                $version = @(& $exe version)
                if ($LASTEXITCODE -ne 0 -or $version.Count -ne 3 -or $version[0] -notmatch '^runinbg .+') {
                    throw "Invalid version output: $($version -join '; ')"
                }
                if ($ExpectedVersion -and $version[0] -ne "runinbg $ExpectedVersion") {
                    throw "Expected version $ExpectedVersion; got $($version[0])"
                }
                if ($version[1] -notmatch '^commit: \S+' -or $version[2] -notmatch '^build date: \S+') {
                    throw "Missing build information: $($version -join '; ')"
                }
                if ($ExpectedCommit -and $version[1] -ne "commit: $ExpectedCommit") {
                    throw "Expected commit $ExpectedCommit; got $($version[1])"
                }
                $buildDate = [DateTimeOffset]::MinValue
                if (-not [DateTimeOffset]::TryParse($version[2].Substring('build date: '.Length), [ref]$buildDate)) {
                    throw "Invalid build date: $($version[2])"
                }
            }
            finally {
                if (Test-Path -LiteralPath $exe) { Remove-Item -LiteralPath $exe }
                Remove-Item -LiteralPath $tempDir
            }
        }
    }
    finally {
        $zip.Dispose()
    }
}
Write-Output 'Release archives, checksums and AMD64 version verified.'
