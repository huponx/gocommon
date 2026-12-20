package metrics

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// JobMetrics is what the background jobs of a process tell Prometheus: worker.Every records every run of a job that has a name
// (worker.EveryName). Every registry made by NewRegistry exposes them, so a service needs no code of its own for them; the rules of
// mm-monitoring (WorkerJobStale, WorkerJobNeverSucceeded, WorkerJobFailing) read them for every service at once.
//
// The label is `task`, not `job`: `job` is the label Prometheus puts on every series for the scrape target.
type JobMetrics struct {
	runs     *prometheus.CounterVec
	seconds  *prometheus.HistogramVec
	last     *prometheus.GaugeVec
	interval *prometheus.GaugeVec
}

// Jobs is the one set of job metrics of the process (worker.Every records into it, NewRegistry exposes it).
var Jobs = newJobMetrics()

func newJobMetrics() *JobMetrics {
	return &JobMetrics{
		runs: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "worker_job_runs_total",
			Help: "Runs of a background job, by result: ok, error, panic."}, []string{"task", "result"}),
		seconds: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "worker_job_duration_seconds",
			Help: "How long a run of a background job takes.", Buckets: prometheus.ExponentialBuckets(0.01, 6, 7)}, []string{"task"}),
		last: prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "worker_job_last_success_timestamp_seconds",
			Help: "When a background job last ended without an error."}, []string{"task"}),
		interval: prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: "worker_job_interval_seconds",
			Help: "How often a background job is meant to run."}, []string{"task"}),
	}
}

func (j *JobMetrics) collectors() []prometheus.Collector {
	return []prometheus.Collector{j.runs, j.seconds, j.last, j.interval}
}

// Start says a job exists and how often it runs: its series are there from the start, so increase() works on the first run and a rule
// can tell a job that never ended well from one that does not exist.
func (j *JobMetrics) Start(task string, every time.Duration) {
	j.interval.WithLabelValues(task).Set(every.Seconds())
	for _, r := range []string{"ok", "error", "panic"} {
		j.runs.WithLabelValues(task, r)
	}
}

// Done records one run: err is how it ended, panicked says it panicked (err is then nil).
func (j *JobMetrics) Done(task string, d time.Duration, err error, panicked bool) {
	j.seconds.WithLabelValues(task).Observe(d.Seconds())
	switch {
	case panicked:
		j.runs.WithLabelValues(task, "panic").Inc()
	case err != nil:
		j.runs.WithLabelValues(task, "error").Inc()
	default:
		j.runs.WithLabelValues(task, "ok").Inc()
		j.last.WithLabelValues(task).SetToCurrentTime()
	}
}

// RunsFor, LastSuccessFor and IntervalFor give the series of one job (for tests).
func (j *JobMetrics) RunsFor(task, result string) prometheus.Counter {
	return j.runs.WithLabelValues(task, result)
}
func (j *JobMetrics) LastSuccessFor(task string) prometheus.Gauge {
	return j.last.WithLabelValues(task)
}
func (j *JobMetrics) IntervalFor(task string) prometheus.Gauge {
	return j.interval.WithLabelValues(task)
}
