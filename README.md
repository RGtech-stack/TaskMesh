# TaskMesh

A job scheduler that runs submitted jobs on a pool of workers and keeps them safe when workers crash.
Built on PostgreSQL with leases, heartbeats, retries and fencing.

## Status
| Component | Status |
|---|---|
| Submit, get, cancel (API) | Implemented and tested |
| Claim, heartbeat, complete, fail, reaper | Implemented and tested |
| Idempotency keys | Implemented and tested |
| Concurrency test (1000 jobs, 10 workers) | Implemented and tested |
| Chaos test (kill a worker) | Implemented; results in docs/BENCHMARKS.md |
| Metrics | Implemented; Grafana dashboard not included |
| Job dependencies, recurring schedules, leader election | Not implemented |

## Quick start (Windows, PowerShell, from the repository root)
1. Copy `.env.example` to `.env` and fill it in. Generate the API token:
   