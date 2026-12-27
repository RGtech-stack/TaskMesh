# Chaos test: kill a worker in the middle of a job and check that no job is lost.
# Uses taskmesh_test only. Run from the repository root after migrate.ps1.
. (Join-Path $PSScriptRoot "load-env.ps1")
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
Set-Location $root
$compose = @("compose", "--env-file", ".env", "-f", "deploy\docker-compose.yml")
$jobs = 200

function Sql([string]$query) {
    & docker @compose exec -T postgres psql -U taskmesh -d taskmesh_test -tAc $query
}

# Short lease so recovery happens in seconds.
$env:TASKMESH_DB_URL = $env:TASKMESH_TEST_DB_URL
$env:TASKMESH_LEASE_SECONDS = "6"
$env:TASKMESH_HEARTBEAT_SECONDS = "2"

New-Item -ItemType Directory -Force logs, bin | Out-Null
go build -o bin\worker.exe .\cmd\worker
if ($LASTEXITCODE -ne 0) { throw "build failed" }

Sql "TRUNCATE executions, jobs"
Sql "INSERT INTO jobs (type, payload) SELECT 'sleep', ('{' || chr(34) || 'seconds' || chr(34) || ': 2}')::jsonb FROM generate_series(1, 200)"

$workers = @()
foreach ($i in 1..3) {
    $env:TASKMESH_WORKER_NAME = "chaos-$i"
    $workers += Start-Process -FilePath (Join-Path $root "bin\worker.exe") -PassThru -WindowStyle Hidden `
        -RedirectStandardOutput (Join-Path $root "logs\chaos-$i.log") `
        -RedirectStandardError (Join-Path $root "logs\chaos-$i.err.log")
}

Start-Sleep -Seconds 5
$victim = $workers[0]
Write-Host "Killing worker PID $($victim.Id) without warning..."
Stop-Process -Id $victim.Id -Force

$deadline = (Get-Date).AddSeconds(240)
do {
    Start-Sleep -Seconds 2
    $finished = "$(Sql "SELECT count(*) FROM jobs WHERE state IN ('succeeded','dead','cancelled')")".Trim()
} while ([int]$finished -lt $jobs -and (Get-Date) -lt $deadline)

Write-Host "`n== Job states =="
Sql "SELECT state, count(*) FROM jobs GROUP BY state ORDER BY state"
Write-Host "`n== Jobs that ran more than once (duplicates are expected after a crash) =="
Sql "SELECT count(*) FROM (SELECT job_id FROM executions GROUP BY job_id HAVING count(*) > 1) d"
Write-Host "`n== Execution outcomes (unfinished = cut short by the crash) =="
Sql "SELECT COALESCE(outcome,'unfinished') AS outcome, count(*) FROM executions GROUP BY 1 ORDER BY 1"

if ([int]$finished -eq $jobs) {
    Write-Host "`nPASS: all $jobs jobs reached a terminal state."
} else {
    Write-Host "`nFAIL: only $finished of $jobs jobs reached a terminal state."
}

$workers | ForEach-Object { Stop-Process -Id $_.Id -Force -ErrorAction SilentlyContinue }
