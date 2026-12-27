# Loads KEY=VALUE lines from .env into this PowerShell session without printing them.
# Dot-source it:  . .\scripts\load-env.ps1
$envFile = Join-Path $PSScriptRoot "..\.env"
if (-not (Test-Path $envFile)) {
    throw ".env not found. Copy .env.example to .env and fill it in."
}
Get-Content $envFile | ForEach-Object {
    if ($_ -match '^\s*([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(.*)$') {
        [Environment]::SetEnvironmentVariable($Matches[1], $Matches[2].Trim(), 'Process')
    }
}
Write-Host "Environment loaded from .env (values not shown)."
