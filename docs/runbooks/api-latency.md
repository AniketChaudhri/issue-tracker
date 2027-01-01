# Runbook: APISlow / DBPoolSaturated

**Alert:** API p95 above 500ms for 5 minutes, or the DB pool is more than 90% in use.

## First 3 checks
1. **Which route?** See "p95 latency by route". Is one route slow, or all of them?
2. **Is the DB pool full?** See "DB pool: in use vs max" and "waits per second".
   If in-use equals max and waits climb, requests are queueing for a connection.
3. **Who is sending the traffic?** `docker compose logs --since 5m nginx | grep -o '"ua":"[^"]*"' | sort | uniq -c | sort -rn | head`
   The API logs have `user` too.

## Dig deeper
- Goroutine dump: `docker compose exec api1 wget -qO- 'localhost:6060/debug/pprof/goroutine?debug=1' | head -60`.
  Many goroutines in `database/sql.(*DB).conn` means they're waiting for the pool.
- Slow queries: `docker compose exec mariadb tail -50 /var/lib/mysql/slow.log`.
- Running queries: `docker compose exec mariadb mariadb -utracker -ptracker -e 'SHOW FULL PROCESSLIST'`.

## Mitigate
- **One abusive client:** there is no limiter yet (see backlog). You can kill its
  queries with `KILL <id>` from the process list, then add a block in nginx as a last resort.
- **A slow query after a deploy:** roll back.
