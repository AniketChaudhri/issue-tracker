// Command api is the HTTP API. Several copies run behind nginx; each is
// stateless apart from search sessions (see internal/api/search.go).
package main

import (
	"context"
	"errors"
	"net/http"
	_ "net/http/pprof" // /debug/pprof on the private debug port
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AniketChaudhri/issue-tracker/internal/api"
	"github.com/AniketChaudhri/issue-tracker/internal/config"
	"github.com/AniketChaudhri/issue-tracker/internal/events"
	"github.com/AniketChaudhri/issue-tracker/internal/logging"
	"github.com/AniketChaudhri/issue-tracker/internal/search"
	"github.com/AniketChaudhri/issue-tracker/internal/service"
	"github.com/AniketChaudhri/issue-tracker/internal/store"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

func main() {
	cfg := config.Load()
	log := logging.New("api", cfg.NodeName)

	db, err := store.Open(cfg.DBDSN, cfg.DBMaxOpenConns)
	if err != nil {
		log.Error("open db", "err", err)
		os.Exit(1)
	}
	defer db.Close()
	// Exposes pool stats: open, in use, idle, wait count, wait duration.
	prometheus.MustRegister(collectors.NewDBStatsCollector(db.DB(), "tracker"))

	pub := events.NewPublisher(cfg.AMQPURL)
	defer pub.Close()
	osClient := search.NewClient(cfg.OpenSearchURL)

	srv := api.New(api.Deps{
		Node:           cfg.NodeName,
		Issues:         service.NewIssues(db, pub, log),
		Search:         osClient,
		LookupUser:     db.UserByToken,
		Ready:          db.Ping,
		RequestTimeout: cfg.RequestTimeout,
		Log:            log,
	})

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	// pprof listens on a separate port that nginx never exposes.
	go func() {
		if err := http.ListenAndServe(":6060", nil); err != nil {
			log.Warn("pprof server stopped", "err", err)
		}
	}()

	go func() {
		log.Info("api listening", "addr", cfg.HTTPAddr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Error("listen", "err", err)
			os.Exit(1)
		}
	}()

	// Graceful shutdown: on SIGTERM (docker stop, a deploy), fail readiness so
	// nginx stops routing here, wait briefly, then let in-flight requests finish.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	<-stop
	log.Info("shutting down: draining")
	srv.Drain()
	time.Sleep(2 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownGrace)
	defer cancel()
	if err := httpServer.Shutdown(ctx); err != nil {
		log.Error("shutdown did not finish in time", "err", err)
	}
	log.Info("stopped")
}
