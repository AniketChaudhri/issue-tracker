# issue-tracker

A small issue tracker built like a production system: a Go API running on two
nodes behind nginx, MariaDB, RabbitMQ, an async search indexer, OpenSearch, and
Prometheus/Grafana monitoring, with CI/CD and zero-downtime deploys.

It exists to practise running a backend the way a team does: incidents,
design docs, migrations, rollouts and rollbacks.

## Quick start

Needs Docker (with Compose v2) and Go 1.27+.

```sh
docker compose up -d --build     # whole stack; first run seeds 500 issues
sh scripts/smoke.sh              # end-to-end check
```

| What | Where |
|---|---|
| UI | http://localhost:8080 (pick a user at the top right) |
| Grafana dashboard | http://localhost:3000 |
| Prometheus | http://localhost:9090 (alerts: /alerts) |
| RabbitMQ console | http://localhost:15672 (guest / guest) |
| OpenSearch | http://localhost:9200 |
| MariaDB | localhost:3307 (tracker / tracker) |

API example (demo tokens are `dev-<login>`):

```sh
curl -H 'Authorization: Bearer dev-alice' localhost:8080/api/v1/issues?limit=5
curl -H 'Authorization: Bearer dev-alice' -d '{"query":"status:open component:search"}' localhost:8080/api/v1/search
```

## Everyday commands

```sh
go test ./...                                   # unit tests
docker compose up -d --build api1 api2          # rebuild and restart the API
docker compose logs -f api1                     # follow one service's logs
sh scripts/deploy.sh local                      # rolling deploy of the local build
docker compose run --rm migrate /app/seed -issues 1000000   # big database
docker compose run --rm indexer /app/indexer -reindex        # rebuild the search index
docker run --rm -i --network issue-tracker_default -e BASE=http://nginx grafana/k6 run - < k6/load.js
```

## Docs

- [Architecture](docs/architecture.md): how a request travels, and why it's built this way
- [Onboarding](docs/onboarding.md): start here if you're new to the team
- [ADRs](docs/adr/): decisions and their reasons
- [Runbooks](docs/runbooks/): what to do when an alert fires
