$expected = @(
  '.gitignore', '.env.example', 'go.mod', 'README.md',
  'docs\DESIGN.md', 'docs\LIMITATIONS.md', 'docs\BENCHMARKS.md', 'docs\requests.http',
  'deploy\docker-compose.yml', 'deploy\prometheus.yml',
  'migrations\0001_init.sql',
  'scripts\load-env.ps1', 'scripts\migrate.ps1', 'scripts\test.ps1',
  'scripts\chaos-kill-worker.ps1', 'scripts\bench.ps1', 'scripts\sql\latency.sql',
  'scripts\run-all.ps1', 'scripts\check-files.ps1',
  'cmd\api\main.go', 'cmd\worker\main.go',
  'internal\config\config.go', 'internal\metrics\metrics.go', 'internal\handlers\handlers.go',
  'internal\store\store.go', 'internal\worker\worker.go',
  'internal\api\api.go', 'internal\api\api_test.go',
  'test\integration\store_test.go', 'test\security\static_test.go',
  '.github\workflows\ci.yml', '.github\dependabot.yml'
)
$missing = $expected | Where-Object { -not (Test-Path $_) }
if ($missing) { Write-Host "MISSING:"; $missing } else { Write-Host "All $($expected.Count) expected files are present." }
