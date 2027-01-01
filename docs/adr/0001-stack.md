# ADR 0001: Go, MariaDB, RabbitMQ and OpenSearch

**Status:** accepted · **Date:** 2027-01-01

## Context

We need an issue tracker with a relational source of truth, full-text search
with facets, and room to practise horizontal scaling. The team knows Go, and
the reference system we're modelled on uses a relational DB, a JMS broker and
Solr.

## Decision

- **Go `net/http`** for the API and the worker. Stdlib router (method + path
  patterns), middleware as plain functions, no framework.
- **MariaDB** as the source of truth, accessed with `database/sql` and
  hand-written SQL. Migrations with goose, embedded in the binary.
- **RabbitMQ** to decouple writes from indexing: the API publishes an event,
  the indexer consumes it.
- **OpenSearch** for search and facets, kept in sync asynchronously.
- **Two API nodes behind nginx** in primary/backup mode.

## Consequences

- Search is eventually consistent: a change is searchable after the indexer
  processes it (usually well under a second; unbounded if the indexer is down).
- The API writes to the DB and then publishes. If the publish fails, the index
  misses that change (the dual-write problem). Accepted for now; it's visible
  through `events_published_total{result="error"}`.
- No ORM: more SQL to write, but every query is visible and tunable.
- Primary/backup means the backup node idles. It gives failover, not extra capacity.
