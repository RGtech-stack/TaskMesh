package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RGtech-stack/TaskMesh/internal/handlers"
	"github.com/RGtech-stack/TaskMesh/internal/metrics"
	"github.com/RGtech-stack/TaskMesh/internal/store"
)

type Config struct {
	Name           string
	Concurrency    int
	Lease          time.Duration
	HeartbeatEvery time.Duration
	ReapEvery      time.Duration
	PollEvery      time.Duration
	ShutdownGrace  time.Duration
}

type Runner struct {
	st  *store.Store
	m   *metrics.Set
	log *slog.Logger
	cfg Config
}

func NewRunner(st *store.Store, m *metrics.Set, log *slog.Logger, cfg Config) (*Runner, error) {
	if cfg.Concurrency < 1 {
		return nil, errors.New("concurrency must be at least 1")
	}
	if 3*cfg.HeartbeatEvery > cfg.Lease {
		return nil, errors.New("heartbeat interval must be at most one third of the lease")
	}
	return &Runner{st: st, m: m, log: log, cfg: cfg}, nil
}

// Run blocks until ctx is cancelled. It then waits up to ShutdownGrace for in-flight
// jobs to finish, and cancels them after that so their state is still recorded.
func (r *Runner) Run(ctx context.Context) {
	base, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()

	var wg sync.WaitGroup
	for i := 0; i < r.cfg.Concurrency; i++ {
		slotID := fmt.Sprintf("%s-%d", r.cfg.Name, i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.slot(ctx, base, slotID)
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		r.reapLoop(ctx)
	}()

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	<-ctx.Done()
	r.log.Info("stopping: finishing in-flight jobs", "grace", r.cfg.ShutdownGrace.String())
	select {
	case <-done:
	case <-time.After(r.cfg.ShutdownGrace):
		r.log.Warn("grace period exceeded: cancelling in-flight jobs")
		cancelBase()
		<-done
	}
}

func (r *Runner) slot(ctx, base context.Context, workerID string) {
	for ctx.Err() == nil {
		j, err := r.st.Claim(ctx, workerID, r.cfg.Lease)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			r.m.ClaimErrors.Inc()
			r.log.Error("claim failed", "worker", workerID, "err", err)
			pause(ctx, time.Second)
			continue
		}
		if j == nil {
			pause(ctx, r.cfg.PollEvery)
			continue
		}
		r.execute(base, workerID, j)
	}
}

func bookkeeping() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Second)
}

func (r *Runner) execute(base context.Context, workerID string, j *store.Job) {
	started := time.Now()

	bk, cancelBK := bookkeeping()
	execID, err := r.st.StartExecution(bk, j.ID, j.Attempts, workerID)
	cancelBK()
	if err != nil {
		// Fail closed: without a record of this attempt, do not run the handler.
		// The lease expires and the reaper requeues the job.
		r.log.Error("cannot record execution; skipping job", "job", j.ID, "err", err)
		return
	}

	ctx, cancel := context.WithTimeout(base, time.Duration(j.TimeoutSeconds)*time.Second)
	defer cancel()

	var lost, cancelReq atomic.Bool
	hbDone := make(chan struct{})
	go r.heartbeat(ctx, cancel, j.ID, workerID, &lost, &cancelReq, hbDone)

	var runErr error
	if fn, ok := handlers.Lookup(j.Type); ok {
		runErr = fn(ctx, json.RawMessage(j.Payload))
	} else {
		runErr = fmt.Errorf("no handler registered for type %q", j.Type)
	}
	cancel()
	<-hbDone

	bk, cancelBK = bookkeeping()
	defer cancelBK()
	outcome, err := r.settle(bk, j, workerID, runErr, lost.Load(), cancelReq.Load())
	if err != nil {
		r.log.Error("cannot record job result", "job", j.ID, "err", err)
	}
	if ferr := r.st.FinishExecution(bk, execID, outcome); ferr != nil {
		r.log.Error("cannot finish execution record", "exec", execID, "err", ferr)
	}
	r.m.Finished.WithLabelValues(outcome).Inc()
	r.m.Duration.Observe(time.Since(started).Seconds())
	r.log.Info("execution finished", "job", j.ID, "type", j.Type, "attempt", j.Attempts, "outcome", outcome)
}

// settle decides what the job's final state is. Lost leases never change the job row,
// because another worker may now own it.
func (r *Runner) settle(ctx context.Context, j *store.Job, workerID string,
	runErr error, lost, cancelled bool) (string, error) {
	switch {
	case lost:
		r.m.LeaseLost.Inc()
		return "lease_lost", nil
	case cancelled:
		ok, err := r.st.MarkCancelled(ctx, j.ID, workerID)
		if err != nil {
			return "cancelled", err
		}
		if !ok {
			r.m.LeaseLost.Inc()
			return "lease_lost", nil
		}
		return "cancelled", nil
	case runErr != nil:
		ok, err := r.st.Fail(ctx, j.ID, workerID, runErr.Error())
		if err != nil {
			return "failed", err
		}
		if !ok {
			r.m.LeaseLost.Inc()
			return "lease_lost", nil
		}
		return "failed", nil
	default:
		ok, err := r.st.Complete(ctx, j.ID, workerID)
		if err != nil {
			return "succeeded", err
		}
		if !ok {
			r.m.LeaseLost.Inc()
			return "lease_lost", nil
		}
		return "succeeded", nil
	}
}

// heartbeat renews the lease. If it cannot, it stops the handler, because another
// worker may take the job once the lease expires.
func (r *Runner) heartbeat(ctx context.Context, cancel context.CancelFunc, jobID, workerID string,
	lost, cancelReq *atomic.Bool, done chan<- struct{}) {
	defer close(done)
	t := time.NewTicker(r.cfg.HeartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			hbCtx, c := context.WithTimeout(ctx, r.cfg.HeartbeatEvery)
			ok, want, err := r.st.Heartbeat(hbCtx, jobID, workerID, r.cfg.Lease)
			c()
			if ctx.Err() != nil {
				return // the job ended normally, or the timeout fired; not a lost lease
			}
			if err != nil || !ok {
				lost.Store(true)
				r.log.Warn("lease lost", "job", jobID, "worker", workerID, "err", err)
				cancel()
				return
			}
			if want {
				cancelReq.Store(true)
				cancel()
				return
			}
		}
	}
}

func (r *Runner) reapLoop(ctx context.Context) {
	t := time.NewTicker(r.cfg.ReapEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n, err := r.st.ReapExpired(ctx)
			if err != nil {
				if ctx.Err() == nil {
					r.log.Error("reap failed", "err", err)
				}
				continue
			}
			if n > 0 {
				r.m.Reaped.Add(float64(n))
				r.log.Info("reaped expired leases", "count", n)
			}
		}
	}
}

func pause(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}
