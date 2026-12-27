# TaskMesh design

## Goal
Run submitted jobs reliably on a pool of workers, so that a worker crash does not lose a job.

## Non-goals (v1)
Exactly-once delivery across the network, multi-region operation, a web UI, job dependencies,
recurring schedules, leader election.

## Delivery semantics
At-least-once. A job can run again after a crash or lease expiry, so handlers must be idempotent.
Clients can retry submissions safely with an Idempotency-Key header.

## Decisions (chosen / rejected / why)
- Storage: PostgreSQL, not Redis. Transactions, one source of truth, FOR UPDATE SKIP LOCKED.
  Rejected: Redis lists, which have no built-in lease semantics.
- Claiming: one statement with FOR UPDATE SKIP LOCKED. Rejected: read then write (race window).
- Leases: each claim has locked_until. Workers renew it with heartbeats. Expired leases are
  reclaimed by a reaper that runs in every worker process.
- Fencing: completion requires locked_by to match and the lease to be unexpired.
- Heartbeat failure cancels the handler. Rejected: continuing, which risks two workers running one job.
- Time: scheduling uses the database clock (now()), not machine clocks.
- Retries: exponential backoff with full jitter, capped at one hour. Dead-letter after max_attempts.
- Idempotency keys: a repeated key returns the original job, but only if the request matches.
  A different request with the same key returns 409.
- Authentication (v1): one shared bearer token, compared in constant time. Rejected: no auth.
  This is a local tool; per-user authorisation is out of scope.

## Definition of correct
No job is lost. A job is succeeded only if its handler returned success while the worker held
a valid lease. Duplicate executions are counted and reported, never hidden.
