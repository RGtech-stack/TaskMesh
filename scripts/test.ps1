param([switch]$NoRace)
. (Join-Path $PSScriptRoot "load-env.ps1")
$ErrorActionPreference = "Stop"
Set-Location (Split-Path -Parent $PSScriptRoot)

go vet ./...
if ($LASTEXITCODE -ne 0) { throw "go vet failed" }

if ($NoRace) {
    Write-Warning "Running WITHOUT the race detector. Record this in docs/BENCHMARKS.md."
    go test -count=1 ./...
} else {
    go test -race -count=1 ./...
}
if ($LASTEXITCODE -ne 0) { throw "tests failed" }
Write-Host "All tests passed."
