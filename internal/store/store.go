package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound            = errors.New("job not found")
	ErrNotCancellable      = errors.New("job already finished")
	ErrIdempotencyConflict = errors.New("idempotency key reused for a different request")
)

// Store is the only code that runs SQL. Every statement uses bound parameters.
type Store struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

type SubmitParams struct {
	Type           string
	Payload        string // JSON object as text
	Priority       int
	RunAt          *time.Time
	MaxAttempts    int
	TimeoutSeconds int
	IdempotencyKey *string
}

// Job is what a worker receives after claiming.
type Job struct {
	ID             string
	Type           string
	Payload        string
	Attempts       int
	MaxAttempts    int
	TimeoutSeconds int
}

// JobView is what the API returns.
type JobView struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	State       string    `json:"state"`
	Attempts    int       `json:"attempts"`
	MaxAttempts int       `json:"max_attempts"`
	RunAt       time.Time `json:"run_at"`
	CreatedAt   time.Time `json:"created_at"`
	LastError   *string   `json:"last_error"`
}

type ExecutionStats struct {
	Total               int64
	JobsRunMoreThanOnce int64
	ByOutcome           map[string]int64
}

const insertSQL = `
INSERT INTO jobs (type, payload, priority, run_at, max_attempts, timeout_seconds, idempotency_key)
VALUES ($1, $2::jsonb, $3, COALESCE($4::timestamptz, now()), $5, $6, $7)
ON CONFLICT (idempotency_key) DO NOTHING
RETURNING id::text`

const existingSQL = `
SELECT id::text, (type = $2 AND payload = $3::jsonb)
FROM jobs WHERE idempotency_key = $1`

// Submit returns the job ID and whether a new job was created.
// A repeated idempotency key returns the original job, but only if the request matches.
func (s *Store) Submit(ctx context.Context, p SubmitParams) (string, bool, error) {
	var id string
	err := s.pool.QueryRow(ctx, insertSQL, p.Type, p.Payload, p.Priority, p.RunAt,
		p.MaxAttempts, p.TimeoutSeconds, p.IdempotencyKey).Scan(&id)
	if err == nil {
		return id, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) || p.IdempotencyKey == nil {
		return "", false, err
	}
	var same bool
	if err := s.pool.QueryRow(ctx, existingSQL, *p.IdempotencyKey, p.Type, p.Payload).Scan(&id, &same); err != nil {
		return "", false, err
	}
	if !same {
		return "", false, ErrIdempotencyConflict
	}
	return id, false, nil
}

const getSQL = `
SELECT id::text, type, state, attempts, max_attempts, run_at, created_at, last_error
FROM jobs WHERE id = $1::uuid`

func (s *Store) Get(ctx context.Context, id string) (JobView, error) {
	var v JobView
	err := s.pool.QueryRow(ctx, getSQL, id).Scan(&v.ID, &v.Type, &v.State, &v.Attempts,
		&v.MaxAttempts, &v.RunAt, &v.CreatedAt, &v.LastError)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}

// Cancel marks a queued job cancelled, or asks a running job to stop.
const cancelSQL = `
UPDATE jobs SET
  cancel_requested = cancel_requested OR state = 'running',
  state = CASE WHEN state = 'queued' THEN 'cancelled' ELSE state END,
  updated_at = now()
WHERE id = $1::uuid AND state IN ('queued','running')`

func (s *Store) Cancel(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, cancelSQL, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	if _, err := s.Get(ctx, id); err != nil {
		return err // ErrNotFound when the job does not exist
	}
	return ErrNotCancellable
}

// claimSQL takes the highest-priority due job and leases it in one statement.
// SKIP LOCKED makes concurrent workers skip rows another worker is claiming.
const claimSQL = `
WITH next AS (
  SELECT id FROM jobs
  WHERE state = 'queued' AND run_at <= now()
  ORDER BY priority DESC, run_at, id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
UPDATE jobs j SET
  state = 'running',
  locked_by = $1,
  locked_until = now() + make_interval(secs => $2),
  attempts = j.attempts + 1,
  updated_at = now()
FROM next
WHERE j.id = next.id
RETURNING j.id::text, j.type, j.payload::text, j.attempts, j.max_attempts, j.timeout_seconds`

func (s *Store) Claim(ctx context.Context, workerID string, lease time.Duration) (*Job, error) {
	var j Job
	err := s.pool.QueryRow(ctx, claimSQL, workerID, lease.Seconds()).
		Scan(&j.ID, &j.Type, &j.Payload, &j.Attempts, &j.MaxAttempts, &j.TimeoutSeconds)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

const heartbeatSQL = `
UPDATE jobs SET locked_until = now() + make_interval(secs => $3), updated_at = now()
WHERE id = $1::uuid AND locked_by = $2 AND state = 'running'
RETURNING cancel_requested`

// Heartbeat extends the lease. ok is false if this worker no longer owns the job.
func (s *Store) Heartbeat(ctx context.Context, jobID, workerID string, lease time.Duration) (ok, cancelRequested bool, err error) {
	err = s.pool.QueryRow(ctx, heartbeatSQL, jobID, workerID, lease.Seconds()).Scan(&cancelRequested)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, cancelRequested, nil
}

// Fencing: completion requires the lease to still be valid, so a worker that
// lost its lease cannot record success.
const completeSQL = `
UPDATE jobs SET state = 'succeeded', locked_by = NULL, locked_until = NULL, updated_at = now()
WHERE id = $1::uuid AND state = 'running' AND locked_by = $2 AND locked_until > now()`

const markCancelledSQL = `
UPDATE jobs SET state = 'cancelled', locked_by = NULL, locked_until = NULL, updated_at = now()
WHERE id = $1::uuid AND state = 'running' AND locked_by = $2`

// Fail retries with exponential backoff and full jitter, or dead-letters after max_attempts.
const failSQL = `
UPDATE jobs SET
  state = CASE WHEN attempts >= max_attempts THEN 'dead' ELSE 'queued' END,
  run_at = now() + make_interval(secs => LEAST(3600, power(2, attempts)) * random()),
  locked_by = NULL, locked_until = NULL,
  last_error = left($3::text, 500),
  updated_at = now()
WHERE id = $1::uuid AND state = 'running' AND locked_by = $2`

const reapSQL = `
WITH r AS (
  UPDATE jobs SET
    state = CASE WHEN attempts >= max_attempts THEN 'dead' ELSE 'queued' END,
    locked_by = NULL, locked_until = NULL,
    last_error = 'lease expired', updated_at = now()
  WHERE state = 'running' AND locked_until < now()
  RETURNING 1
)
SELECT count(*) FROM r`

func affected(tag pgconn.CommandTag, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

func (s *Store) Complete(ctx context.Context, jobID, workerID string) (bool, error) {
	return affected(s.pool.Exec(ctx, completeSQL, jobID, workerID))
}

func (s *Store) MarkCancelled(ctx context.Context, jobID, workerID string) (bool, error) {
	return affected(s.pool.Exec(ctx, markCancelledSQL, jobID, workerID))
}

func (s *Store) Fail(ctx context.Context, jobID, workerID, message string) (bool, error) {
	return affected(s.pool.Exec(ctx, failSQL, jobID, workerID, message))
}

// ReapExpired requeues jobs whose workers stopped renewing their leases.
func (s *Store) ReapExpired(ctx context.Context) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, reapSQL).Scan(&n)
	return n, err
}

const startExecSQL = `
INSERT INTO executions (job_id, attempt, worker_id)
VALUES ($1::uuid, $2, $3) RETURNING id`

func (s *Store) StartExecution(ctx context.Context, jobID string, attempt int, workerID string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, startExecSQL, jobID, attempt, workerID).Scan(&id)
	return id, err
}

const finishExecSQL = `UPDATE executions SET finished_at = now(), outcome = $2 WHERE id = $1`

func (s *Store) FinishExecution(ctx context.Context, execID int64, outcome string) error {
	_, err := s.pool.Exec(ctx, finishExecSQL, execID, outcome)
	return err
}

const countSQL = `SELECT state, count(*) FROM jobs GROUP BY state`

func (s *Store) CountByState(ctx context.Context) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, countSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var state string
		var n int64
		if err := rows.Scan(&state, &n); err != nil {
			return nil, err
		}
		out[state] = n
	}
	return out, rows.Err()
}

const statsSQL = `
SELECT
  (SELECT count(*) FROM executions),
  (SELECT count(*) FROM (SELECT job_id FROM executions GROUP BY job_id HAVING count(*) > 1) d)`

const outcomesSQL = `SELECT COALESCE(outcome, 'unfinished'), count(*) FROM executions GROUP BY 1`

func (s *Store) ExecutionStats(ctx context.Context) (ExecutionStats, error) {
	st := ExecutionStats{ByOutcome: map[string]int64{}}
	if err := s.pool.QueryRow(ctx, statsSQL).Scan(&st.Total, &st.JobsRunMoreThanOnce); err != nil {
		return st, err
	}
	rows, err := s.pool.Query(ctx, outcomesSQL)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var outcome string
		var n int64
		if err := rows.Scan(&outcome, &n); err != nil {
			return st, err
		}
		st.ByOutcome[outcome] = n
	}
	return st, rows.Err()
}
