package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/RGtech-stack/TaskMesh/internal/api"
	"github.com/RGtech-stack/TaskMesh/internal/config"
	"github.com/RGtech-stack/TaskMesh/internal/metrics"
	"github.com/RGtech-stack/TaskMesh/internal/store"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("api stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	dbURL, err := config.Required("TASKMESH_DB_URL")
	if err != nil {
		return err
	}
	token, err := config.Required("TASKMESH_API_TOKEN")
	if err != nil {
		return err
	}
	if len(token) < 32 {
		return errors.New("TASKMESH_API_TOKEN must be at least 32 characters")
	}
	addr := config.Str("TASKMESH_API_ADDR", "127.0.0.1:8080")
	metricsAddr := config.Str("TASKMESH_API_METRICS_ADDR", "127.0.0.1:9100")
	if !config.IsLoopback(addr) {
		return fmt.Errorf("refusing to listen on %s: this build is for local use only", addr)
	}
	if !config.IsLoopback(metricsAddr) {
		return fmt.Errorf("refusing to expose metrics on %s", metricsAddr)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Do not echo the connection string in errors: it contains the password.
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return errors.New("cannot create database pool; check TASKMESH_DB_URL")
	}
	defer pool.Close()
	pingCtx, cancelPing := context.WithTimeout(ctx, 5*time.Second)
	defer cancelPing()
	if err := pool.Ping(pingCtx); err != nil {
		return errors.New("database is not reachable; is docker compose running?")
	}

	reg := prometheus.NewRegistry()
	m := metrics.New(reg)
	st := store.New(pool)

	srv := &http.Server{
		Addr:              addr,
		Handler:           api.New(st, m, log, token).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
	msrv := metrics.Serve(metricsAddr, reg)

	go func() {
		if err := msrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("metrics server stopped", "err", err)
		}
	}()
	go queueDepthLoop(ctx, st, m, log)

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	log.Info("api listening", "addr", addr, "metrics", metricsAddr)

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()
	_ = srv.Shutdown(shutdownCtx)
	_ = msrv.Shutdown(shutdownCtx)
	log.Info("api stopped cleanly")
	return nil
}

func queueDepthLoop(ctx context.Context, st *store.Store, m *metrics.Set, log *slog.Logger) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			counts, err := st.CountByState(ctx)
			if err != nil {
				if ctx.Err() == nil {
					log.Warn("queue depth query failed", "err", err)
				}
				continue
			}
			for _, state := range []string{"queued", "running", "succeeded", "dead", "cancelled"} {
				m.QueueDepth.WithLabelValues(state).Set(float64(counts[state]))
			}
		}
	}
}
