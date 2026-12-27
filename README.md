# TaskMesh

[![ci](https://github.com/<your-username>/taskmesh/actions/workflows/ci.yml/badge.svg)](https://github.com/<your-username>/taskmesh/actions/workflows/ci.yml)

A job scheduler written in Go on PostgreSQL. Clients submit jobs over HTTP, and a pool of workers claims and runs them. The goal is that a worker can crash in the middle of a job without losing it, and that two workers do not run the same job at the same time unless a worker's lease has expired.

**Delivery guarantee: at-least-once.** A job can run more than once after a crash, so job handlers must be idempotent. Duplicate executions are recorded in the `executions` table, not hidden.

## Status

| Component | Status |
|---|---|
| Submit, get and cancel jobs (HTTP API) | Implemented and tested |
| Atomic claiming with `FOR UPDATE SKIP LOCKED` | Implemented and tested |
| Leases, heartbeats and fenced completion | Implemented and tested |
| Retries with exponential backoff and jitter, dead-letter state | Implemented and tested |
| Idempotency keys | Implemented and tested |
| Bearer-token authentication | Implemented and tested |
| Prometheus metrics and Grafana dashboard | Implemented; dashboard is provisioned from files |
| Job dependencies (DAG) | Implemented and tested |
| Recurring schedules (fixed interval) | Implemented and tested |
| Leader election (lease-based, on PostgreSQL) | Implemented and tested |
| Chaos test: kill a worker mid-job | Scripted; results in `docs/BENCHMARKS.md` |
| Throughput benchmarks | Scripted; results in `docs/BENCHMARKS.md` |

Measured results, with the exact commands and hardware, are in [docs/BENCHMARKS.md](docs/BENCHMARKS.md). Anything not recorded there has not been measured.

## Quick start (Windows, PowerShell)

**Requirements:** Go (the version in `go.mod`), Docker Desktop, PowerShell.

1. **Clone the repository**

   ```powershell
   git clone https://github.com/<your-username>/taskmesh.git
   cd taskmesh
   ```

2. **Create your local `.env` file**

   Copy `.env.example` to `.env` and fill in every value:
   - `POSTGRES_PASSWORD` and `GRAFANA_ADMIN_PASSWORD`: choose your own. Use letters and digits only, so the connection URLs stay valid.
   - `TASKMESH_DB_URL` and `TASKMESH_TEST_DB_URL`: use the same Postgres password.
   - `TASKMESH_API_TOKEN`: at least 32 characters. Generate one with:

     ```powershell
     $b = New-Object byte[] 32
     [Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($b)
     [Convert]::ToBase64String($b)
     ```

   `.env` is git-ignored. Never commit it.

3. **Start Postgres and apply migrations**

   ```powershell
   docker compose --env-file .env -f deploy/docker-compose.yml up -d postgres
   .\scripts\migrate.ps1
   ```

   Postgres listens on `127.0.0.1:5433`. The port is 5433 so it does not clash with a PostgreSQL install on the default 5432.

4. **Run the checks**

   ```powershell
   .\scripts\test.ps1
   ```

   The race detector needs a C compiler on Windows. If you don't have one, run `.\scripts\test.ps1 -NoRace`. CI runs with `-race` on Linux.

5. **Start the API** (terminal 1)

   ```powershell
   . .\scripts\load-env.ps1
   go run ./cmd/api
   ```

6. **Start a worker** (terminal 2, same folder)

   ```powershell
   . .\scripts\load-env.ps1
   go run ./cmd/worker
   ```

7. **Submit a job** (terminal 3)

   ```powershell
   . .\scripts\load-env.ps1
   $h = @{ Authorization = "Bearer $env:TASKMESH_API_TOKEN"; 'Idempotency-Key' = 'readme-1' }
   $job = Invoke-RestMethod -Method Post -Uri http://127.0.0.1:8080/jobs -Headers $h `
          -ContentType 'application/json' -Body '{"type":"echo","payload":{"hello":"world"}}'
   $job
   Start-Sleep -Seconds 2
   Invoke-RestMethod -Uri "http://127.0.0.1:8080/jobs/$($job.id)" `
          -Headers @{ Authorization = "Bearer $env:TASKMESH_API_TOKEN" }
   ```

   The job should move to `"state": "succeeded"`. You can also use `docs/requests.http` with the VS Code REST Client extension.

## Optional: monitoring

```powershell
docker compose --env-file .env -f deploy/docker-compose.yml --profile monitoring up -d
```

- Prometheus: http://127.0.0.1:9090
- Grafana: http://127.0.0.1:3000 (user `admin`, password from `GRAFANA_ADMIN_PASSWORD`). The TaskMesh dashboard is provisioned automatically.

The API and worker expose metrics on loopback only (ports 9100 and 9101). If Prometheus cannot scrape them from its container, see the note in [LIMITATIONS.md](docs/LIMITATIONS.md).

## API

All job endpoints need `Authorization: Bearer <TASKMESH_API_TOKEN>`.

| Method | Path | Purpose |
|---|---|---|
| GET | `/healthz` | Liveness and database check (no token) |
| POST | `/jobs` | Submit a job. Optional `Idempotency-Key` header |
| GET | `/jobs/{id}` | Read a job's state |
| POST | `/jobs/{id}/cancel` | Cancel a queued job, or ask a running job to stop |

Submit body fields: `type` (required), `payload` (JSON object, max 16 KB), `priority` (-10 to 10), `run_at` (RFC 3339, max 30 days ahead), `max_attempts` (1 to 20, default 5), `timeout_seconds` (1 to 3600, default 60). Unknown fields are rejected.

**Idempotency:** resending the same request with the same `Idempotency-Key` returns the original job. Reusing the key for a different request returns `409 Conflict`.

## Job types

| Type | Payload | Behaviour |
|---|---|---|
| `echo` | `{}` | Succeeds immediately |
| `sleep` | `{"seconds": 0 to 30}` | Waits, then succeeds. Cancellable |
| `flaky` | `{"fail_probability": 0 to 1}` | Fails at random, for retry tests |

To add a job type, register its handler in `internal/handlers/handlers.go`. The API accepts only registered types.

## How it works

- **Claiming.** A worker takes one due job in a single SQL statement using `FOR UPDATE SKIP LOCKED`. Two workers cannot claim the same row.
- **Leases.** A claim sets `locked_until`. The worker renews it with heartbeats.
- **Reaper.** Every worker periodically requeues jobs whose lease has expired, so a crashed worker's job is picked up again.
- **Fencing.** Completion requires the worker to still hold the lease. A slow worker that lost its lease cannot record success.
- **Heartbeat failure.** If a worker cannot renew its lease, it stops the handler, because another worker may take the job.
- **Retries.** Failures return the job to the queue with exponential backoff and full jitter, capped at one hour. After `max_attempts`, the job becomes `dead`.
- **Dependencies.** A job can depend on earlier jobs (up to 20). It runs only after all of them succeed. If a parent ends as `dead` or `cancelled`, its children are cancelled too.
- **Schedules.** A recurring schedule creates one job per interval. Each job has a unique key derived from its due time, so the same slot cannot produce two jobs. Missed slots are skipped, not replayed.
- **Leader election.** One worker at a time holds a lease in the `leases` table and runs the scheduler. This avoids duplicate scheduling work. Correctness does not depend on it, because the unique job keys also prevent duplicates. It is lease-based, not a consensus protocol such as Raft.

Design decisions and their reasons are in [docs/DESIGN.md](docs/DESIGN.md).

## Scripts

| Script | Purpose |
|---|---|
| `scripts/migrate.ps1` | Create the test database and apply all migrations to both databases |
| `scripts/test.ps1` | `go vet` and all tests (`-NoRace` to skip the race detector) |
| `scripts/chaos-kill-worker.ps1` | Start workers, kill one mid-job, check that no job is lost |
| `scripts/bench.ps1` | Throughput benchmark: `.\scripts\bench.ps1 -Workers 4 -Jobs 10000` |
| `scripts/run-all.ps1` | Run the whole pipeline in order and save a transcript to `logs/` |
| `scripts/check-files.ps1` | Confirm the expected project files exist |

## Repository layout

```
cmd/api/           HTTP API
cmd/worker/        worker process (claims, runs and settles jobs; runs the scheduler)
internal/api/      routes, validation, authentication
internal/store/    all SQL lives here, with bound parameters only
internal/worker/   claim, heartbeat, fence and retry logic
internal/handlers/ job types
internal/metrics/  Prometheus metrics
migrations/        ordered, idempotent SQL migrations
deploy/            Docker Compose, Prometheus and Grafana configuration
test/              integration and security tests
docs/              design, limitations, benchmarks, HTTP examples
```

## Security

- The API and metrics listen on `127.0.0.1` only. The program refuses to start on any other address.
- Job endpoints require a bearer token. The token is compared using its SHA-256 hash in constant time.
- The program has no default passwords or tokens. It refuses to start if a required variable is missing.
- Every SQL statement uses bound parameters. A test fails if SQL is built with string formatting, and another fails if the code starts a process.
- Request bodies are size-limited and decoded strictly. Validation errors name the field but never echo the submitted value.
- Secrets live in `.env`, which is git-ignored. `gitleaks` scans the working tree and the full history.

This is a local-use design, not a production security design. It uses one shared token and no TLS. See [LIMITATIONS.md](docs/LIMITATIONS.md).

## Documentation

- [docs/DESIGN.md](docs/DESIGN.md): goals, delivery semantics, decisions and their reasons
- [docs/LIMITATIONS.md](docs/LIMITATIONS.md): what this does not protect against
- [docs/BENCHMARKS.md](docs/BENCHMARKS.md): measured results with the commands used
- [docs/requests.http](docs/requests.http): example API requests

## Limitations (summary)

- At-least-once delivery: handlers must be idempotent.
- A database outage longer than a lease can cancel healthy jobs.
- Priority ordering can starve low-priority jobs under constant load.
- One PostgreSQL instance, with no replication or failover.
- Leader election is lease-based, not consensus.
- One shared API token, no TLS, local use only.

## Licence

MIT. See [LICENSE](LICENSE).
