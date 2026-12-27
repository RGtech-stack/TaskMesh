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

	"github.com/RGtech-stack/TaskMesh/internal/config"
	"github.com/RGtech-stack/TaskMesh/internal/metrics"
	"github.com/RGtech-stack/TaskMesh/internal/store"
	"github.com/RGtech-stack/TaskMesh/internal/worker"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log); err != nil {
		log.Error("worker stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	dbURL, err := config.Required("TASKMESH_DB_URL")
	if err != nil {
		return err
	}
	conc, err := config.Int("TASKMESH_WORKER_CONCURRENCY", 4, 1, 64)
	if err != nil {
		return err
	}
	lease, err := config.Int("TASKMESH_LEASE_SECONDS", 30, 5, 600)
	if err != nil {
		return err
	}
	hb, err := config.Int("TASKMESH_HEARTBEAT_SECONDS", 10, 1, 300)
	if err != nil {
		return err
	}
	metricsAddr := config.Str("TASKMESH_WORKER_METRICS_ADDR", "127.0.0.1:9101")
	if !config.IsLoopback(metricsAddr) {
		return fmt.Errorf("refusing to expose metrics on %s", metricsAddr)
	}
	host, _ := os.Hostname()
	if host == "" {
		host = "worker"
	}
	name := config.Str("TASKMESH_WORKER_NAME", fmt.Sprintf("%s-%d", host, os.Getpid()))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pcfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		return errors.New("invalid TASKMESH_DB_URL")
	}
	pcfg.MaxConns = int32(conc + 2) // one connection per slot, plus spares for bookkeeping
	pool, err := pgxpool.NewWithConfig(ctx, pcfg)
	if err != nil {
		return errors.New("cannot create database pool")
	}
	defer pool.Close()
	pingCtx, cancelPing := context.WithTimeout(ctx, 5*time.Second)
	defer cancelPing()
	if err := pool.Ping(pingCtx); err != nil {
		return errors.New("database is not reachable; is docker compose running?")
	}

	reg := prometheus.NewRegistry()
	m := metrics.New(reg)
	r, err := worker.NewRunner(store.New(pool), m, log, worker.Config{
		Name:           name,
		Concurrency:    conc,
		Lease:          time.Duration(lease) * time.Second,
		HeartbeatEvery: time.Duration(hb) * time.Second,
		ReapEvery:      5 * time.Second,
		PollEvery:      200 * time.Millisecond,
		ShutdownGrace:  30 * time.Second,
	})
	if err != nil {
		return err
	}

	msrv := metrics.Serve(metricsAddr, reg)
	go func() {
		if err := msrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("metrics server stopped", "err", err)
		}
	}()

	log.Info("worker started", "name", name, "concurrency", conc, "lease_s", lease, "heartbeat_s", hb)
	r.Run(ctx)

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelShutdown()
	_ = msrv.Shutdown(shutdownCtx)
	log.Info("worker stopped cleanly")
	return nil
}
