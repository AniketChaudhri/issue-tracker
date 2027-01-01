// Command indexer keeps the search index in sync with the database.
//
// It consumes "issue.upserted" events from RabbitMQ, re-reads each issue from
// the DB (the source of truth) and writes it to OpenSearch. When the index is
// new (or with -reindex) it first backfills every issue in batches.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/config"
	"github.com/AniketChaudhri/issue-tracker/internal/domain"
	"github.com/AniketChaudhri/issue-tracker/internal/events"
	"github.com/AniketChaudhri/issue-tracker/internal/logging"
	"github.com/AniketChaudhri/issue-tracker/internal/metrics"
	"github.com/AniketChaudhri/issue-tracker/internal/reqctx"
	"github.com/AniketChaudhri/issue-tracker/internal/search"
	"github.com/AniketChaudhri/issue-tracker/internal/store"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	amqp "github.com/rabbitmq/amqp091-go"
)

const prefetch = 10 // unacked messages the broker will hand us at once

func main() {
	reindexOnly := flag.Bool("reindex", false, "backfill the whole index, then exit")
	flag.Parse()

	cfg := config.Load()
	log := logging.New("indexer", cfg.NodeName)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()

	db, err := store.Open(cfg.DBDSN, 5)
	if err != nil {
		log.Error("open db", "err", err)
		os.Exit(1)
	}
	defer db.Close()
	idx := search.NewClient(cfg.OpenSearchURL)

	created, err := retry(ctx, log, "opensearch", func() (bool, error) { return idx.EnsureIndex(ctx) })
	if err != nil {
		log.Error("opensearch unavailable", "err", err)
		return
	}
	if created || *reindexOnly {
		if err := backfill(ctx, log, db, idx); err != nil {
			log.Error("backfill failed", "err", err)
			return
		}
	}
	if *reindexOnly {
		return
	}

	go serveMetrics(cfg.MetricsAddr, log)

	// Reconnect loop: if RabbitMQ restarts, the channel closes and we dial again.
	for ctx.Err() == nil {
		if err := consume(ctx, log, cfg.AMQPURL, db, idx); err != nil {
			log.Error("consumer stopped; reconnecting in 2s", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	log.Info("indexer stopped")
}

func consume(ctx context.Context, log *slog.Logger, url string, db *store.Store, idx *search.Client) error {
	conn, err := amqp.Dial(url)
	if err != nil {
		return err
	}
	defer conn.Close()
	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	if err := events.DeclareTopology(ch); err != nil {
		return err
	}
	if err := ch.Qos(prefetch, 0, false); err != nil {
		return err
	}
	// autoAck=false: a message is only removed from the queue when we ack it,
	// so a crash mid-processing means redelivery (at-least-once delivery).
	deliveries, err := ch.Consume(events.IndexQueue, "", false, false, false, false, nil)
	if err != nil {
		return err
	}
	log.Info("consuming", "queue", events.IndexQueue)
	for {
		select {
		case <-ctx.Done():
			return nil
		case d, ok := <-deliveries:
			if !ok {
				return errors.New("delivery channel closed")
			}
			handle(ctx, log, db, idx, d)
		}
	}
}

func handle(ctx context.Context, log *slog.Logger, db *store.Store, idx *search.Client, d amqp.Delivery) {
	var e domain.IssueEvent
	if err := json.Unmarshal(d.Body, &e); err != nil {
		// A message we can never parse. Dropping it is the only option without a dead-letter queue.
		log.Error("dropping malformed message", "err", err, "body", string(d.Body))
		metrics.EventsConsumed.WithLabelValues("malformed").Inc()
		_ = d.Ack(false)
		return
	}
	ctx = reqctx.WithRequestID(ctx, e.RequestID)

	issue, err := db.GetIssue(ctx, e.IssueID)
	if errors.Is(err, domain.ErrNotFound) {
		metrics.EventsConsumed.WithLabelValues("not_found").Inc()
		_ = d.Ack(false)
		return
	}
	if err == nil {
		var stale bool
		stale, err = idx.IndexIssue(ctx, issue)
		if err == nil {
			result := "indexed"
			if stale {
				result = "stale"
			}
			metrics.EventsConsumed.WithLabelValues(result).Inc()
			metrics.IndexLag.Observe(time.Since(e.OccurredAt).Seconds())
			log.InfoContext(ctx, "indexed", "issue_id", issue.ID, "version", issue.Version, "result", result,
				"lag_ms", time.Since(e.OccurredAt).Milliseconds())
			_ = d.Ack(false)
			return
		}
	}
	// Transient failure (DB or OpenSearch down): put it back and try again.
	// Note: this retries forever, with no limit and no dead-letter queue.
	metrics.EventsConsumed.WithLabelValues("error").Inc()
	log.ErrorContext(ctx, "index failed; requeueing", "issue_id", e.IssueID, "err", err)
	time.Sleep(500 * time.Millisecond)
	_ = d.Nack(false, true)
}

// backfill walks the issues table by primary key (keyset pagination) and bulk-indexes.
func backfill(ctx context.Context, log *slog.Logger, db *store.Store, idx *search.Client) error {
	const batch = 1000
	start := time.Now()
	var after int64
	total := 0
	for {
		issues, err := retry(ctx, log, "db", func() ([]domain.Issue, error) { return db.IssuesAfter(ctx, after, batch) })
		if err != nil {
			return err
		}
		if len(issues) == 0 {
			break
		}
		if err := idx.BulkIndex(ctx, issues); err != nil {
			return err
		}
		after = issues[len(issues)-1].ID
		total += len(issues)
		metrics.BackfillIndexed.Add(float64(len(issues)))
		if total%10000 == 0 {
			log.Info("backfill progress", "indexed", total)
		}
	}
	log.Info("backfill done", "indexed", total, "took", time.Since(start).String())
	return nil
}

// retry calls fn with backoff until it succeeds, ctx ends, or ~1 minute passes.
func retry[T any](ctx context.Context, log *slog.Logger, what string, fn func() (T, error)) (T, error) {
	var zero T
	wait := 500 * time.Millisecond
	deadline := time.Now().Add(time.Minute)
	for {
		v, err := fn()
		if err == nil {
			return v, nil
		}
		if time.Now().After(deadline) {
			return zero, err
		}
		log.Warn("waiting for dependency", "dependency", what, "err", err, "retry_in", wait.String())
		select {
		case <-ctx.Done():
			return zero, ctx.Err()
		case <-time.After(wait):
		}
		wait = min(wait*2, 8*time.Second)
	}
}

func serveMetrics(addr string, log *slog.Logger) {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok")) })
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Error("metrics server", "err", err)
	}
}
