# Runbook: APIHighErrorRate

**Alert:** more than 2% of API requests return 5xx for 2 minutes.

## First 3 checks
1. **Which route and node?** In Grafana, check "Status codes" and "Requests per
   second, by node". Is it one route, or everything?
2. **What do the logs say?** `docker compose logs --since 10m api1 api2 | grep '"level":"ERROR"'`.
   Take one `request_id` and grep it in nginx as well.
3. **Did something just change?** Run `tail .deploy-history`. If a deploy
   happened in the last hour, suspect it first.

## Mitigate
- **Bad deploy:** roll back with `scripts/deploy.sh <previous tag>`. Debug after.
- **DB down** (`auth unavailable`, connection errors): `docker compose ps mariadb`,
  then `docker compose logs mariadb`.
- **One node broken:** `docker compose restart api1`. nginx fails over to api2 meanwhile.

## After
Open an `incident` issue. If users were affected, write a postmortem.
