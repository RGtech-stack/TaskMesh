-- Queue wait per benchmark job: time from run_at to the first execution start.
-- Benchmark jobs are all due at insert time, so this measures backlog wait, not idle start delay.
SELECT
  round((percentile_cont(0.50) WITHIN GROUP (ORDER BY lat))::numeric, 1) AS p50_ms,
  round((percentile_cont(0.99) WITHIN GROUP (ORDER BY lat))::numeric, 1) AS p99_ms,
  count(*) AS jobs
FROM (
  SELECT EXTRACT(EPOCH FROM (min(e.started_at) - j.run_at)) * 1000 AS lat
  FROM jobs j JOIN executions e ON e.job_id = j.id
  WHERE j.payload->>'run' = 'bench'
  GROUP BY j.id, j.run_at
) t;
