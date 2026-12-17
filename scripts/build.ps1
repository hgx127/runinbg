[CmdletBinding()]
param(
    [string]$Output = (Join-Path $PSScriptRoot "..\bin\runinbg.exe")
)

$ErrorActionPreference = "Stop"
$root = [System.IO.Path]::GetFullPath((Join-Path $PSScriptRoot ".."))
Push-Location $root
try {
    $null = Get-Command go -ErrorAction Stop
    $parent = Split-Path -Parent $Output
    New-Item -ItemType Directory -Force -Path $parent | Out-Null
    & go build -trimpath -ldflags "-s -w" -o $Output ./cmd/runinbg
    if ($LASTEXITCODE -ne 0) {
        throw "go build failed with exit code $LASTEXITCODE"
    }
    Write-Host "Built $([System.IO.Path]::GetFullPath($Output))"
}
finally {
    Pop-Location
}
