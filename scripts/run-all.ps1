# Runs the full TaskMesh pipeline in order and stops at the first failure.
param([switch]$NoRace)
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
New-Item -ItemType Directory -Force logs | Out-Null
$log = Join-Path $root ("logs\run-{0}.txt" -f (Get-Date -Format "yyyyMMdd-HHmmss"))
Start-Transcript -Path $log | Out-Null

function Must([string]$what) {
    if ($LASTEXITCODE -ne 0) { throw "$what failed (exit code $LASTEXITCODE)" }
}

try {
    Write-Host "== 1. Tools and secrets"
    if (-not (Test-Path .env)) { throw ".env is missing: copy .env.example and fill it in" }
    go version;  Must "go"
    git --version; Must "git"
    docker version --format "{{.Server.Version}}"; Must "docker (is Docker Desktop running?)"
    if (Get-Command gitleaks -ErrorAction SilentlyContinue) {
        gitleaks detect --source . --log-opts="--all"; Must "gitleaks"
    } else {
        Write-Warning "gitleaks is not installed: the secrets scan was skipped"
    }

    Write-Host "== 2. Postgres"
    docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres; Must "docker compose up"
    $cid = docker compose --env-file .env -f deploy/docker-compose.yml ps -q postgres
    $deadline = (Get-Date).AddSeconds(120)
    do {
        Start-Sleep -Seconds 2
        $health = docker inspect -f "{{.State.Health.Status}}" $cid
    } while ($health -ne "healthy" -and (Get-Date) -lt $deadline)
    if ($health -ne "healthy") { throw "Postgres did not become healthy" }

    Write-Host "== 3. Migrations"
    .\scripts\migrate.ps1

    Write-Host "== 4. Vet and tests"
    $testArgs = @{}
    if ($NoRace) { $testArgs.NoRace = $true }
    .\scripts\test.ps1 @testArgs

    Write-Host "== 5. Integration tests must run, not skip"
    $out = go test -count=1 -v ./test/integration/ | Out-String
    Must "integration tests"
    if ($out -match "--- SKIP") { throw "integration tests were skipped: TASKMESH_TEST_DB_URL is not set" }
    Write-Host "Integration tests ran with no skips."

    Write-Host "== 6. Chaos test (kill a worker mid-job)"
    .\scripts\chaos-kill-worker.ps1

    Write-Host "== 7. Benchmarks (three runs each for 1, 4 and 16 workers)"
    foreach ($w in 1, 4, 16) {
        foreach ($run in 1..3) {
            Write-Host "-- workers=$w run=$run"
            .\scripts\bench.ps1 -Workers $w -Jobs 10000
        }
    }

    Write-Host "== DONE. Full transcript: $log"
    Write-Host "Copy the numbers into docs/BENCHMARKS.md, citing this transcript."
} finally {
    Stop-Transcript | Out-Null
}
