# Onboarding

Welcome to the team. This system is small enough to read in a day and real
enough to break in interesting ways. Your first week is about knowing it well
enough to be on call for it.

## Day 1: run it and take the tour

1. `docker compose up -d --build`, then `sh scripts/smoke.sh`. Open the UI (:8080) and Grafana (:3000).
2. Read [architecture.md](architecture.md) with the code open beside it.
3. Do the tour below. Write down anything that surprised you; those notes
   become your first doc PR.

### The tour (about 1 hour)

| # | Do | What you should see | Why it matters |
|---|---|---|---|
| 1 | Edit an issue in the UI. Copy the `request_id` from the footer. Run `docker compose logs nginx api1 api2 indexer \| grep <id>` | The same ID in nginx, API and indexer logs | Correlating one request across services |
| 2 | `docker compose stop api1`, then keep using the UI. Check the footer's "served by" | api2 takes over. Search "Next page" breaks with 404 | Failover, and state held in one node's memory |
| 3 | `docker compose start api1`. After 10s, requests go back to api1 | nginx's `fail_timeout` | Primary/backup upstreams |
| 4 | `docker compose stop indexer`. Edit 3 issues, then search for them. Open RabbitMQ :15672 → Queues | Search shows old data; `search-indexer` has 3 ready messages | Eventual consistency; durable queues |
| 5 | `docker compose start indexer` | The queue drains, and search catches up | At-least-once delivery, backlog recovery |
| 6 | Open the same issue in two tabs. Save in one, then save in the other | The second save gets 409 | Optimistic locking |
| 7 | Run the k6 load test (see README) and watch Grafana | Requests/s, p95, DB pool in use | What "healthy" looks like: your baseline |
| 8 | `sh scripts/deploy.sh local` while k6 runs | 0 failed requests | Rolling deploy, graceful shutdown, readiness |

## How we work

- **All work starts as a GitHub issue.** Labels: type (`bug`, `feature`,
  `incident`, `tech-debt`), priority (`p0` is urgent, `p3` is someday), and
  size (`S` is under a day, `M` is a few days, `L` needs a design doc first).
- **Branches:** `<type>/<issue>-<short-name>`, e.g. `fix/2-panic-request-id`.
  Short-lived; merge within a few days.
- **Pull requests:** fill in the template, including the rollback plan. CI must
  be green. One review from a teammate. Squash-merge, with a title like
  `fix: log request ID on panics (#2)`.
- **`L`-sized work** starts with a design doc (`docs/design/TEMPLATE.md`),
  reviewed before any code is written.
- **Decisions** that future you will ask "why?" about get an ADR in `docs/adr/`.
- **Releases:** every merge to main publishes an image tagged with the commit
  SHA. Deploys go to staging, get smoke-tested, then go to prod. Rollback means
  deploying the previous tag.
- **Migrations** must be backward compatible with the currently running code
  (expand, migrate, contract). Never rename or drop a column in the same
  release that stops using it.
- **On call:** when an alert fires, follow its runbook: mitigate first, then
  find the root cause. Anything that affected users gets a blameless postmortem.

## Starter backlog

These become GitHub issues. Take them roughly in order.

| # | Title | Type / size | What you'll learn |
|---|---|---|---|
| 1 | Add `GET /api/v1/users` and use it in the UI instead of the hard-coded list | feature / S | The handler → service → store path; tests; your first PR |
| 2 | Panic logs have no `request_id` | bug / S | Middleware order; reproducing before fixing |
| 3 | Filtered issue lists are slow on a big database | perf / M | Seeding millions of rows, the slow-query log, `EXPLAIN`, adding an index online |
| 4 | One client can exhaust the DB pool for everyone | incident → feature / L | Per-user rate and concurrency limits, 429 + `Retry-After`, a kill switch |
| 5 | Limits don't hold across API nodes | feature / L | Redis shared state, atomic Lua, fail-open vs fail-closed, shadow-mode rollout |
| 6 | Search paging breaks after failover and slows down on deep pages | feature / L | Stateless cursors, keyset pagination, API versioning and deprecation |
| 7 | Indexer retries a bad message forever | bug / M | Retry limits, dead-letter queues |
| 8 | Changes go missing from search when RabbitMQ is down | bug / L | Transactional outbox, reconciliation |
| 9 | Store API tokens hashed | security / M | Expand/contract migration with zero downtime |
| 10 | Add tracing across nginx → API → queue → indexer | feature / M | OpenTelemetry, context propagation through a queue |
| 11 | Separate staging and prod environments | infra / M | Environment promotion, a self-hosted runner, deploy approvals |
