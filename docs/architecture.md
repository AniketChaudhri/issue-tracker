# Architecture

## The picture

```
                    ┌────────────────────────── docker compose network ──────────────────────────┐
 browser / curl     │                                                                             │
 ───────────────▶ nginx :8080 ──/api/──▶ api1 :8080 (primary) ──┐                                 │
                    │   │                  api2 :8080 (backup)  ──┼──▶ MariaDB   (source of truth) │
                    │   └─ /  static UI (web/)                    │                                │
                    │                                             └──▶ RabbitMQ  exchange "issues" │
                    │                                                    │  queue "search-indexer" │
                    │                                                    ▼                         │
                    │                                           indexer ──▶ re-read from MariaDB   │
                    │                                                   └──▶ OpenSearch  ◀── /api/v1/search
                    │                                                                             │
                    │  Prometheus scrapes /metrics on api1, api2, indexer, rabbitmq ─▶ Grafana    │
                    └─────────────────────────────────────────────────────────────────────────────┘
```

| Component | Code | Role |
|---|---|---|
| nginx | `deploy/nginx/nginx.conf` | Entry point, request ID, access log, failover between API nodes |
| api | `cmd/api`, `internal/api`, `internal/httpx`, `internal/service`, `internal/store` | HTTP API |
| indexer | `cmd/indexer` | Consumes events, keeps OpenSearch in sync; backfills on an empty index |
| migrate | `cmd/migrate`, `migrations/` | Applies schema changes before the API starts |
| seed | `cmd/seed` | Demo users and fake data, up to millions of rows |

## Following one write request

`PATCH /api/v1/issues/42 {"version": 3, "status": "in_progress"}`

1. **nginx** generates `$request_id`, writes it into `X-Request-ID`, and proxies
   to `api1`. If api1 refuses the connection, nginx retries on `api2`.
2. **Go's `net/http`** starts a new goroutine for the connection. There's no
   fixed thread pool, so goroutines are cheap and unbounded.
3. **The middleware chain** (`internal/api/server.go`, `Handler()`) runs,
   outermost first:
   - `Recover` turns a panic into a 500.
   - `RequestID` puts the nginx ID into the `context.Context` and response headers.
   - `Timeout` gives the context a 30s deadline. Every DB call downstream gets
     cancelled when it expires.
   - `Observe` records Prometheus metrics and writes the access-log line after
     the handler returns.
   - The **router** matches `PATCH /api/v1/issues/{id}`.
   - `Auth` (per route) looks up the bearer token and puts the user in the context.
4. The **handler** decodes JSON and calls `service.Issues.Update`.
5. The **service** reads the issue, applies the patch with domain rules
   (`internal/domain`: allowed status transitions, validation), and saves with
   **optimistic locking**: `UPDATE ... WHERE id = 42 AND version = 3`. If
   someone else saved first, 0 rows match and the client gets 409.
6. After the commit, the service **publishes** `{"issue_id":42,"version":4}` to
   RabbitMQ and waits for the broker's confirm. If that fails, the request still
   succeeds; the failure is logged and counted.
7. The response goes back out through the middleware, then nginx, to the client.

**Async part:**

8. The **indexer** receives the message (manual ack, prefetch 10), **re-reads
   issue 42 from MariaDB**, and writes it to OpenSearch with
   `version=4&version_type=external`. If an older event arrives late,
   OpenSearch rejects it (409 → counted as `stale`). Then the indexer acks.
9. If OpenSearch is down, the indexer nacks with requeue, and the message is
   retried until it succeeds.

## Reads

- `GET /api/v1/issues` goes to **MariaDB**: filters, `ORDER BY updated_at`,
  `LIMIT/OFFSET`, plus a `COUNT(*)` for the total.
- `POST /api/v1/search` goes to **OpenSearch**: the query language is
  `field:value` filters plus free text (`internal/search/query.go`), and it
  returns facets. It creates a **search session**, and later pages use
  `GET /api/v1/search/{session}?offset=N`.

## Observability

| Signal | Where | Use it for |
|---|---|---|
| Logs | `docker compose logs <svc>`; JSON lines with `request_id`, `node`, `user` | What happened to *this* request |
| Metrics | Prometheus → Grafana "Issue Tracker: service health" | Is the system healthy, and where is the time going? |
| Alerts | `deploy/prometheus/alerts.yml` → Prometheus /alerts | Who needs to act, with a runbook link |
| Profiles | `docker compose exec api1 wget -qO- localhost:6060/debug/pprof/goroutine?debug=1` | Where are all the goroutines stuck? |

Key metrics:
- `http_requests_total` and `http_request_duration_seconds`, labelled by route
  pattern, never by raw URL.
- `go_sql_*`: DB pool in use, waits, wait time.
- `events_published_total`.
- `indexer_events_consumed_total` and `indexer_lag_seconds`.
- `rabbitmq_queue_messages_ready`.

## Deploys

`scripts/deploy.sh <tag>` runs a rolling deploy:
1. migrations;
2. replace api2, wait until healthy;
3. replace api1 (nginx fails over to api2 meanwhile);
4. replace the indexer;
5. smoke test.

On SIGTERM, the API fails `/readyz`, waits 2s, then lets in-flight requests
finish (up to 20s) before exiting. Tested: 0 failed requests out of 1,290 during
a deploy under load.

CI (`.github/workflows/ci.yml`) runs lint, unit tests with `-race`, a secret
scan, then the whole stack in Docker with the smoke test and a k6 run with SLO
thresholds. It publishes `ghcr.io/<owner>/issue-tracker:<sha>` on main. CD
(`deploy.yml`) deploys a chosen tag to staging or prod.

## Known limitations (see the backlog)

These are deliberate starting points. Each one has a ticket.

- **No rate or concurrency limits.** One client can use up the DB pool for everyone.
- **Search sessions live in one node's memory.** After failover, paging returns 404.
- **Deep paging is slow.** `OFFSET` on MariaDB, `from` on OpenSearch (hard wall at 10,000).
- **Dual write.** An event is lost if RabbitMQ is down at commit time.
- **Poison messages.** The indexer retries forever, with no dead-letter queue.
- **Missing indexes.** Only primary and foreign keys exist, so filtered lists
  scan the table once it's big.
- **API tokens are stored in plain text.**
- **No tracing.** Correlation is by request ID only.
