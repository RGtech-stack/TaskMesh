# TaskMesh

[![CI](https://github.com/RGtech-stack/TaskMesh/actions/workflows/ci.yml/badge.svg)](https://github.com/RGtech-stack/TaskMesh/actions)

A PostgreSQL-backed job scheduler written in Go. Clients submit jobs through an HTTP API, and workers claim jobs with leases and fenced completion.

## Status

| Component | Status |
|---|---|
| Submit, get and cancel jobs | Implemented and tested |
| Atomic claiming with `FOR UPDATE SKIP LOCKED` | Implemented and tested |
| Leases, heartbeats and fenced completion | Implemented and tested |
| Retries with exponential backoff and jitter | Implemented and tested |
| Idempotency keys | Implemented and tested |
| Bearer-token authentication | Implemented and tested |
| Prometheus metrics | Implemented |
| Chaos test: kill a worker mid-job | Tested; results in `docs/BENCHMARKS.md` |
| Throughput benchmarks | Tested; results in `docs/BENCHMARKS.md` |
| Job dependencies (DAG) | Not implemented |
| Recurring schedules | Not implemented |
| Leader election | Not implemented |

**Delivery guarantee:** at-least-once. A job can run more than once after a crash or lease expiry, so handlers must be idempotent.

## Quick start

Requirements: Go, Docker Desktop and PowerShell.

1. Clone the repository:

   ```powershell
   git clone https://github.com/RGtech-stack/TaskMesh.git
   cd TaskMesh
   ```

2. Copy `.env.example` to `.env` and fill in every value:

   - `POSTGRES_PASSWORD` and `GRAFANA_ADMIN_PASSWORD`
   - `TASKMESH_DB_URL` and `TASKMESH_TEST_DB_URL`
   - `TASKMESH_API_TOKEN`, at least 32 characters

   `.env` is ignored by Git. Never commit it.

3. Start PostgreSQL and apply migrations:

   ```powershell
   docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres
   .\scripts\migrate.ps1
   ```

   PostgreSQL listens on `127.0.0.1:5433` locally so it can coexist with a PostgreSQL installation on port `5432`.

4. Run verification:

   ```powershell
   .\scripts\test.ps1
   ```

   Use `.\scripts\test.ps1 -NoRace` on Windows when a compatible C compiler for Go's race detector is unavailable.

5. Start the API and a worker in separate terminals:

   ```powershell
   . .\scripts\load-env.ps1
   go run ./cmd/api
   ```

   ```powershell
   . .\scripts\load-env.ps1
   go run ./cmd/worker
   ```

## API

Job endpoints require `Authorization: Bearer <TASKMESH_API_TOKEN>`.

| Method | Path | Purpose |
|---|---|---|
| `GET` | `/healthz` | Liveness and database check |
| `POST` | `/jobs` | Submit a job |
| `GET` | `/jobs/{id}` | Read a job |
| `POST` | `/jobs/{id}/cancel` | Cancel or request cancellation |

Submit a job:

```powershell
. .\scripts\load-env.ps1
$headers = @{
  Authorization = "Bearer $env:TASKMESH_API_TOKEN"
  'Idempotency-Key' = 'readme-1'
}
Invoke-RestMethod -Method Post -Uri http://127.0.0.1:8080/jobs `
  -Headers $headers -ContentType 'application/json' `
  -Body '{"type":"echo","payload":{"hello":"world"}}'
```

## Scripts

| Script | Purpose |
|---|---|
| `scripts/migrate.ps1` | Create the test database and apply migrations |
| `scripts/test.ps1` | Run vet and tests |
| `scripts/chaos-kill-worker.ps1` | Kill a worker mid-job and verify recovery |
| `scripts/bench.ps1` | Measure throughput |
| `scripts/run-all.ps1` | Run the full pipeline and save a transcript |
| `scripts/check-files.ps1` | Verify the expected file set |

## Documentation

- [docs/DESIGN.md](docs/DESIGN.md): design decisions
- [docs/LIMITATIONS.md](docs/LIMITATIONS.md): limitations and security boundaries
- [docs/BENCHMARKS.md](docs/BENCHMARKS.md): measured test and benchmark results
- [docs/requests.http](docs/requests.http): example HTTP requests

## License

MIT. See [LICENSE](LICENSE).
