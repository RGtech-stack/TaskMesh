package metrics

import (
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Set holds every metric the processes export.
type Set struct {
	Submitted   prometheus.Counter
	Finished    *prometheus.CounterVec
	Duration    prometheus.Histogram
	LeaseLost   prometheus.Counter
	Reaped      prometheus.Counter
	ClaimErrors prometheus.Counter
	QueueDepth  *prometheus.GaugeVec
}

func New(reg prometheus.Registerer) *Set {
	f := promauto.With(reg)
	return &Set{
		Submitted: f.NewCounter(prometheus.CounterOpts{
			Name: "taskmesh_jobs_submitted_total", Help: "Jobs accepted by the API."}),
		Finished: f.NewCounterVec(prometheus.CounterOpts{
			Name: "taskmesh_executions_finished_total", Help: "Execution attempts finished, by outcome."},
			[]string{"outcome"}),
		Duration: f.NewHistogram(prometheus.HistogramOpts{
			Name: "taskmesh_execution_duration_seconds", Help: "Wall time of one execution attempt."}),
		LeaseLost: f.NewCounter(prometheus.CounterOpts{
			Name: "taskmesh_lease_lost_total", Help: "Attempts whose lease was lost before completion."}),
		Reaped: f.NewCounter(prometheus.CounterOpts{
			Name: "taskmesh_reaped_total", Help: "Jobs reclaimed from expired leases."}),
		ClaimErrors: f.NewCounter(prometheus.CounterOpts{
			Name: "taskmesh_claim_errors_total", Help: "Failed attempts to claim a job."}),
		QueueDepth: f.NewGaugeVec(prometheus.GaugeOpts{
			Name: "taskmesh_queue_depth", Help: "Jobs by state."}, []string{"state"}),
	}
}

// Serve returns an HTTP server for /metrics. Callers must bind it to loopback.
func Serve(addr string, reg *prometheus.Registry) *http.Server {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	return &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
}
