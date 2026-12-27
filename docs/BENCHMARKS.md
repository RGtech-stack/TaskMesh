# Benchmarks

Each number below comes from a command that was run. Do not add numbers without a command.

## Environment
- Date: 2026-12-25
- Hardware: Acer Aspire A515-57G; 12th Gen Intel Core i5-1240P (16 logical processors); 16 GB RAM
- OS: Microsoft Windows 11 Home Single Language
- Go version (`go version`): go1.27.5 windows/amd64
- PostgreSQL version (`SELECT version();`): PostgreSQL 17.12
- Docker Desktop version: 29.10.2

## Tests
- Command: `.\scripts\test.ps1 -NoRace`
- Result: `All tests passed.`
- Race detector: Disabled. The installed C compiler reported `cc1.exe: sorry, unimplemented: 64-bit mode not compiled in`.

## Chaos: worker killed mid-job
- Command: `.\scripts\chaos-kill-worker.ps1`
- Jobs: 200 (sleep, 2 s each), 3 workers, lease 6 s, heartbeat 2 s
- Result: PASS; all 200 jobs reached `succeeded`, 4 duplicate executions, 4 unfinished executions cut short by the crash.

## Throughput
- Command: `.\scripts\bench.ps1 -Workers N -Jobs 10000` (repeat for N = 1, 4, 16; three runs each)
- Full transcript: `logs\benchmark-results.txt`
- Results:

| Workers | Run | Elapsed | Throughput | Queue p50 | Queue p99 |
|---|---:|---:|---:|---:|---:|
| 1 | 1 | 137.01 s | 73 jobs/s | 63914.6 ms | 135600.7 ms |
| 1 | 2 | 133.23 s | 75 jobs/s | 66726.8 ms | 131040.3 ms |
| 1 | 3 | 130.95 s | 76 jobs/s | 65560.4 ms | 128610.5 ms |
| 4 | 1 | 51.77 s | 193 jobs/s | 26751.1 ms | 51340.8 ms |
| 4 | 2 | 57.67 s | 173 jobs/s | 26357.7 ms | 56296.6 ms |
| 4 | 3 | 53.04 s | 189 jobs/s | 26967.1 ms | 52366.5 ms |
| 16 | 1 | 39.48 s | 253 jobs/s | 20202.1 ms | 38216.5 ms |
| 16 | 2 | 36.73 s | 272 jobs/s | 19429.5 ms | 35060.0 ms |
| 16 | 3 | 36.75 s | 272 jobs/s | 20184.7 ms | 36127.9 ms |

## Not yet measured
- Race-enabled tests: not measured because the available C compiler is not 64-bit compatible.
