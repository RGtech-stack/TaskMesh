# Creates taskmesh_test once, then applies every migration to both databases.
# Run from the repository root:  .\scripts\migrate.ps1
$ErrorActionPreference = "Stop"
$root = Split-Path -Parent $PSScriptRoot
$compose = @("compose", "--env-file", (Join-Path $root ".env"),
             "-f", (Join-Path $root "deploy\docker-compose.yml"))

function Invoke-Psql {
    param([string]$Database, [string[]]$Arguments)
    & docker @compose exec -T postgres psql -U taskmesh -d $Database -v ON_ERROR_STOP=1 @Arguments
    if ($LASTEXITCODE -ne 0) { throw "psql failed on database '$Database'" }
}

$exists = & docker @compose exec -T postgres psql -U taskmesh -d taskmesh -tAc `
    "SELECT 1 FROM pg_database WHERE datname = 'taskmesh_test'"
if ("$exists".Trim() -ne "1") {
    Invoke-Psql -Database taskmesh -Arguments @('-c', 'CREATE DATABASE taskmesh_test')
}

Get-ChildItem (Join-Path $root "migrations\*.sql") | Sort-Object Name | ForEach-Object {
    foreach ($db in @("taskmesh", "taskmesh_test")) {
        Write-Host "Applying $($_.Name) to $db"
        Invoke-Psql -Database $db -Arguments @('-f', "/migrations/$($_.Name)")
    }
}
Write-Host "Migrations complete."
