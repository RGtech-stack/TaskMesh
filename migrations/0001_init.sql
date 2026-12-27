-- Final schema for TaskMesh v1. Every statement is idempotent so re-running is safe.
CREATE TABLE IF NOT EXISTS jobs (
  id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
  type             TEXT NOT NULL,
  payload          JSONB NOT NULL DEFAULT '{}'::jsonb
                   CHECK (jsonb_typeof(payload) = 'object'),
  priority         INT  NOT NULL DEFAULT 0 CHECK (priority BETWEEN -10 AND 10),
  state            TEXT NOT NULL DEFAULT 'queued'
                   CHECK (state IN ('queued','running','succeeded','dead','cancelled')),
  run_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
  attempts         INT  NOT NULL DEFAULT 0 CHECK (attempts >= 0),
  max_attempts     INT  NOT NULL DEFAULT 5 CHECK (max_attempts BETWEEN 1 AND 20),
  timeout_seconds  INT  NOT NULL DEFAULT 60 CHECK (timeout_seconds BETWEEN 1 AND 3600),
  cancel_requested BOOLEAN NOT NULL DEFAULT false,
  locked_by        TEXT,
  locked_until     TIMESTAMPTZ,
  idempotency_key  TEXT UNIQUE,              -- NULLs do not conflict with each other
  last_error       TEXT,
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  -- A running job must always record who holds it and until when.
  CHECK (state <> 'running' OR (locked_by IS NOT NULL AND locked_until IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS jobs_ready_idx
  ON jobs (priority DESC, run_at, id) WHERE state = 'queued';
CREATE INDEX IF NOT EXISTS jobs_lease_idx
  ON jobs (locked_until) WHERE state = 'running';

CREATE TABLE IF NOT EXISTS executions (
  id          BIGSERIAL PRIMARY KEY,
  job_id      UUID NOT NULL REFERENCES jobs(id) ON DELETE CASCADE,
  attempt     INT  NOT NULL,
  worker_id   TEXT NOT NULL,
  started_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  finished_at TIMESTAMPTZ,
  -- NULL outcome means the attempt never finished, usually because the worker died.
  outcome     TEXT CHECK (outcome IN ('succeeded','failed','cancelled','lease_lost'))
);

CREATE INDEX IF NOT EXISTS executions_job_idx ON executions (job_id);
