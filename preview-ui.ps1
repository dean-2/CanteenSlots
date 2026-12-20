# Run this file in a separate PowerShell process. Uses the existing local ExtendDB.
# Snapshot the committed backend so an in-progress CLI edit cannot change this build.
[CmdletBinding()]
param(
    [string]$BackendRef = 'HEAD',
    [string]$ServiceDate = ([DateTime]::UtcNow.AddHours(5.5).AddDays(2).ToString('yyyyMMdd'))
)
$ErrorActionPreference = 'Stop'
$runId = [guid]::NewGuid().ToString('N')
$folder = New-Item -ItemType Directory -Path (Join-Path ([IO.Path]::GetTempPath()) "canteen-preview-$runId")
$archive = Join-Path $folder.FullName 'backend.zip'
$previous = @{}
foreach ($key in 'CANTEEN_STORE','EXTENDDB_ENDPOINT','CANTEEN_DATE','CANTEEN_REHEARSAL') {
    $previous[$key] = [Environment]::GetEnvironmentVariable($key)
}
Push-Location $PSScriptRoot
try {
    $commit = git rev-parse --verify --end-of-options "$BackendRef^{commit}"
    if ($LASTEXITCODE -ne 0) { throw 'Backend branch unavailable. Supply -BackendRef with the integrated commit.' }
    git archive --format=zip "--output=$archive" $commit -- '*.go' go.mod go.sum
    if ($LASTEXITCODE -ne 0) { throw 'Could not snapshot the Go backend.' }
    Expand-Archive -LiteralPath $archive -DestinationPath $folder.FullName
    Copy-Item -LiteralPath index.html,app.js,sw.js,winter-fair.png -Destination $folder.FullName
    Set-Location $folder.FullName
    $env:CANTEEN_STORE = 'local'
    $env:EXTENDDB_ENDPOINT = 'http://127.0.0.1:18080'
    $env:CANTEEN_REHEARSAL = $runId
    $env:CANTEEN_DATE = $ServiceDate
    Write-Host "Local rehearsal with backend $commit in $folder"
    go run .
    if ($LASTEXITCODE -ne 0) { throw 'Could not start local preview.' }
} finally {
    Pop-Location
    foreach ($key in $previous.Keys) {
        [Environment]::SetEnvironmentVariable($key, $previous[$key])
    }
}
