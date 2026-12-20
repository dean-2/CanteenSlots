$ErrorActionPreference = 'Stop'
$previous = $env:CANTEEN_TEST_TABLE
$expected = $env:CANTEEN_EXPECT_CODE
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    $env:CANTEEN_TEST_TABLE = 'CanteenTest_' + [guid]::NewGuid().ToString('N')
    $env:CANTEEN_EXPECT_CODE = ''
    $output = go test -tags=integration -count=1 -v -run '^TestPersistence$' ./internal/server
    $output
    if ($LASTEXITCODE -ne 0) { throw 'Failed to prepare persistence fixture' }
    $code = [regex]::Match(($output -join "`n"), 'StoredCode=([A-Z2-7]{8})')
    if (!$code.Success) { throw 'Missing pickup code' }
    $env:CANTEEN_EXPECT_CODE = $code.Groups[1].Value
    docker compose restart db
    if ($LASTEXITCODE -ne 0) { throw 'Restart failed' }
    docker compose up -d --no-recreate --wait db
    if ($LASTEXITCODE -ne 0) { throw 'Store did not recover' }
    go test -tags=integration -count=1 -v -run '^TestPersistence$' ./internal/server
    if ($LASTEXITCODE -ne 0) { throw 'Failed to recover booking' }
} finally {
    Pop-Location
    $env:CANTEEN_TEST_TABLE = $previous
    $env:CANTEEN_EXPECT_CODE = $expected
}
