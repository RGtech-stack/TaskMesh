# Throughput benchmark. Usage:  .\scripts\bench.ps1 -Workers 4 -Jobs 10000
param([int]$Workers = 4, [int]$Jobs = 10000)
. (Join-Path $PSScriptRoot "load-env.ps1")
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
$compose = @("compose", "--env-file", ".env", "-f", "deploy\docker-compose.yml")

function Sql([string]$query) {
    & docker @compose exec -T postgres psql -U taskmesh -d taskmesh_test -tAc $query
}

$env:TASKMESH_DB_URL = $env:TASKMESH_TEST_DB_URL
$env:TASKMESH_WORKER_CONCURRENCY = "4"
New-Item -ItemType Directory -Force logs, bin | Out-Null
go build -o bin\worker.exe .\cmd\worker
if ($LASTEXITCODE -ne 0) { throw "build failed" }

Sql "TRUNCATE executions, jobs"
Sql "INSERT INTO jobs (type, payload) SELECT 'echo', ('{' || chr(34) || 'run' || chr(34) || ': ' || chr(34) || 'bench' || chr(34) || '}')::jsonb FROM generate_series(1, $Jobs)"

$procs = @()
$start = Get-Date
foreach ($i in 1..$Workers) {
    $env:TASKMESH_WORKER_NAME = "bench-$i"
    $procs += Start-Process -FilePath (Join-Path $root "bin\worker.exe") -PassThru -WindowStyle Hidden `
        -RedirectStandardOutput (Join-Path $root "logs\bench-$i.log") `
        -RedirectStandardError (Join-Path $root "logs\bench-$i.err.log")
}

$deadline = (Get-Date).AddMinutes(20)
$done = 0
do {
    Start-Sleep -Milliseconds 500
    $done = [int]("$(Sql "SELECT count(*) FROM jobs WHERE state = 'succeeded'")".Trim())
} while ($done -lt $Jobs -and (Get-Date) -lt $deadline)

$elapsed = ((Get-Date) - $start).TotalSeconds
$procs | ForEach-Object { Stop-Process -Id $_.Id -Force -ErrorAction SilentlyContinue }
if ($done -lt $Jobs) { throw "benchmark timed out: $done of $Jobs jobs succeeded" }

Write-Host ("workers={0} jobs={1} elapsed={2:N2}s throughput={3:N0} jobs/s" -f `
    $Workers, $Jobs, $elapsed, ($Jobs / $elapsed))
Write-Host "Latency (queue wait under backlog):"
Get-Content -Raw (Join-Path $root "scripts\sql\latency.sql") | & docker @compose exec -T postgres psql -U taskmesh -d taskmesh_test
