# Limitations

- Delivery is at-least-once. After a crash a job may run twice. Handlers must be idempotent.
  Side effects outside the database (emails, payments) are not protected by fencing.
- A database outage longer than the lease can cancel healthy jobs through the heartbeat rule.
- Priority ordering can starve low-priority jobs under constant high-priority load. No ageing.
- One Postgres instance. If it goes down the system stops. There is no replication or failover.
- One API instance. No leader election.
- Not implemented: job dependencies (DAG), recurring schedules, web UI.
- Authentication is one shared token. There is no per-user authorisation and no TLS.
  Run it on localhost only.
- The metrics endpoints have no authentication. They bind to loopback only.
- last_error is shown to anyone with the API token. Handlers must not put secrets in errors.
- Throughput numbers depend on connection-pool size, hardware and Postgres settings.
  Record all of them with each result.
- The race detector needs a C compiler on Windows. CI runs it on Linux.
- Prometheus running in Docker may not reach metrics bound to 127.0.0.1. If scraping fails,
  open http://127.0.0.1:9100/metrics and http://127.0.0.1:9101/metrics in a browser instead.
