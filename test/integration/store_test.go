package integration

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/RGtech-stack/TaskMesh/internal/metrics"
	"github.com/RGtech-stack/TaskMesh/internal/store"
	"github.com/RGtech-stack/TaskMesh/internal/worker"
)

// testStore connects to TASKMESH_TEST_DB_URL and empties the tables.
// It refuses any database whose name does not end in _test, so development data is safe.
func testStore(t *testing.T) *store.Store {
	t.Helper()
	raw := os.Getenv("TASKMESH_TEST_DB_URL")
	if raw == "" {
		t.Skip("TASKMESH_TEST_DB_URL is not set; run scripts/migrate.ps1 and scripts/test.ps1")
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.HasSuffix(u.Path, "_test") {
		t.Fatal("TASKMESH_TEST_DB_URL must point at a database whose name ends in _test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, raw)
	if err != nil {
		t.Fatal("cannot connect to the test database")
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "TRUNCATE executions, jobs"); err != nil {
		t.Fatal(err)
	}
	return store.New(pool)
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// A worker whose lease expired must not be able to complete the job after another worker took it.
func TestStaleWorkerCannotComplete(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	id, _, err := st.Submit(ctx, store.SubmitParams{Type: "echo", Payload: "{}", MaxAttempts: 5, TimeoutSeconds: 30})
	if err != nil {
		t.Fatal(err)
	}
	a, err := st.Claim(ctx, "A", time.Second)
	if err != nil || a == nil {
		t.Fatalf("worker A could not claim: %v", err)
	}
	time.Sleep(1500 * time.Millisecond)
	if n, err := st.ReapExpired(ctx); err != nil || n != 1 {
		t.Fatalf("expected 1 reaped job, got n=%d err=%v", n, err)
	}
	b, err := st.Claim(ctx, "B", 30*time.Second)
	if err != nil || b == nil || b.ID != id {
		t.Fatalf("worker B did not receive the job: %v", err)
	}
	if ok, err := st.Complete(ctx, id, "B"); err != nil || !ok {
		t.Fatalf("worker B could not complete: ok=%v err=%v", ok, err)
	}
	if ok, _ := st.Complete(ctx, id, "A"); ok {
		t.Fatal("stale worker A completed the job")
	}
}

func TestIdempotencyKeys(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	key := "order-42"
	p := store.SubmitParams{Type: "echo", Payload: `{"a":1}`, MaxAttempts: 5, TimeoutSeconds: 30, IdempotencyKey: &key}

	id1, created, err := st.Submit(ctx, p)
	if err != nil || !created {
		t.Fatalf("first submit: created=%v err=%v", created, err)
	}
	same := p
	same.Payload = `{ "a" : 1 }` // same JSON, different whitespace
	id2, created2, err := st.Submit(ctx, same)
	if err != nil || created2 || id2 != id1 {
		t.Fatalf("repeat submit should return the original job: id2=%s created=%v err=%v", id2, created2, err)
	}
	different := p
	different.Payload = `{"a":2}`
	if _, _, err := st.Submit(ctx, different); !errors.Is(err, store.ErrIdempotencyConflict) {
		t.Fatalf("want ErrIdempotencyConflict, got %v", err)
	}
}

// Ten concurrent workers process 1000 jobs. Every job must run exactly once.
func TestExactlyOnceUnderConcurrency(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	const n = 1000
	for i := 0; i < n; i++ {
		if _, _, err := st.Submit(ctx, store.SubmitParams{Type: "echo", Payload: "{}", MaxAttempts: 5, TimeoutSeconds: 30}); err != nil {
			t.Fatal(err)
		}
	}

	r, err := worker.NewRunner(st, metrics.New(prometheus.NewRegistry()), quietLog(), worker.Config{
		Name: "test", Concurrency: 10, Lease: 10 * time.Second, HeartbeatEvery: time.Second,
		ReapEvery: time.Second, PollEvery: 10 * time.Millisecond, ShutdownGrace: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	finished := make(chan struct{})
	go func() {
		r.Run(runCtx)
		close(finished)
	}()

	deadline := time.Now().Add(90 * time.Second)
	for {
		counts, err := st.CountByState(ctx)
		if err != nil {
			stop()
			t.Fatal(err)
		}
		if counts["succeeded"] == n {
			break
		}
		if time.Now().After(deadline) {
			stop()
			t.Fatalf("timed out; states: %v", counts)
		}
		time.Sleep(100 * time.Millisecond)
	}
	stop()
	<-finished

	stats, err := st.ExecutionStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != n {
		t.Errorf("want %d executions, got %d", n, stats.Total)
	}
	if stats.JobsRunMoreThanOnce != 0 {
		t.Errorf("%d jobs ran more than once", stats.JobsRunMoreThanOnce)
	}
	if stats.ByOutcome["succeeded"] != n {
		t.Errorf("want %d succeeded outcomes, got %v", n, stats.ByOutcome)
	}
}
