// Package metrics defines the Prometheus metrics. Prometheus scrapes
// GET /metrics on every process every few seconds and stores the time series.
//
// Naming follows Prometheus conventions: counters end in _total, durations
// are histograms in seconds, and labels stay low-cardinality (route pattern,
// never the raw URL or user ID).
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// RED metrics for the API: Rate, Errors, Duration.
	HTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "http_requests_total",
		Help: "HTTP requests by route pattern, method and status code.",
	}, []string{"route", "method", "code"})

	HTTPDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "http_request_duration_seconds",
		Help:    "HTTP request latency by route pattern.",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
	}, []string{"route", "method"})

	HTTPInFlight = promauto.NewGauge(prometheus.GaugeOpts{
		Name: "http_requests_in_flight",
		Help: "Requests currently being served by this node.",
	})

	EventsPublished = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "events_published_total",
		Help: "Issue events sent to RabbitMQ, by result (ok, error).",
	}, []string{"result"})

	// Indexer metrics.
	EventsConsumed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "indexer_events_consumed_total",
		Help: "Events processed by the indexer, by result (indexed, stale, not_found, error).",
	}, []string{"result"})

	IndexLag = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "indexer_lag_seconds",
		Help:    "Time from the issue change to the document being searchable.",
		Buckets: []float64{.05, .1, .25, .5, 1, 2, 5, 10, 30, 60, 300},
	})

	BackfillIndexed = promauto.NewCounter(prometheus.CounterOpts{
		Name: "indexer_backfill_documents_total",
		Help: "Documents written by the full reindex (backfill).",
	})
)
