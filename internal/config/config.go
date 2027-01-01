// Package config reads settings from environment variables (12-factor style),
// so the same image runs in every environment with different settings.
package config

import (
	"os"
	"strconv"
	"time"
)

type Config struct {
	NodeName       string        // shows up in logs, metrics and the X-Served-By header
	HTTPAddr       string        // where the API listens
	MetricsAddr    string        // where the indexer exposes /metrics
	DBDSN          string        // MariaDB DSN, go-sql-driver format
	DBMaxOpenConns int           // size of the DB connection pool per process
	AMQPURL        string        // RabbitMQ
	OpenSearchURL  string        // search index
	RequestTimeout time.Duration // deadline attached to every API request
	ShutdownGrace  time.Duration // how long to drain in-flight requests on SIGTERM
}

func Load() Config {
	return Config{
		NodeName:       env("NODE_NAME", hostname()),
		HTTPAddr:       env("HTTP_ADDR", ":8080"),
		MetricsAddr:    env("METRICS_ADDR", ":9100"),
		DBDSN:          env("DB_DSN", "tracker:tracker@tcp(localhost:3307)/tracker?parseTime=true&multiStatements=true"),
		DBMaxOpenConns: envInt("DB_MAX_OPEN_CONNS", 20),
		AMQPURL:        env("AMQP_URL", "amqp://guest:guest@localhost:5672/"),
		OpenSearchURL:  env("OPENSEARCH_URL", "http://localhost:9200"),
		RequestTimeout: envDuration("REQUEST_TIMEOUT", 30*time.Second),
		ShutdownGrace:  envDuration("SHUTDOWN_GRACE", 20*time.Second),
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func envDuration(k string, def time.Duration) time.Duration {
	if v, err := time.ParseDuration(os.Getenv(k)); err == nil {
		return v
	}
	return def
}

func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return "unknown"
	}
	return h
}
