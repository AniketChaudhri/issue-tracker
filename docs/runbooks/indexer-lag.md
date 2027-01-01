# Runbook: SearchIndexLagging / EventsNotPublished

**Alert:** the `search-indexer` queue has more than 100 ready messages for 5
minutes, or the API failed to publish events.

Search results are stale, but writes still work. That makes it urgent, not an outage.

## First 3 checks
1. **Is the indexer running?** `docker compose ps indexer`, then `docker compose logs --since 10m indexer | tail -50`.
2. **Is it failing on one message over and over?** Look for the same `issue_id`
   repeating with "requeueing". That's a poison message.
3. **Is OpenSearch healthy?** `curl -s localhost:9200/_cluster/health?pretty`

## Mitigate
- **Indexer down:** `docker compose up -d indexer`. The queue is durable, so nothing is lost.
- **OpenSearch down:** fix OpenSearch. The messages wait in the queue.
- **Poison message:** in the RabbitMQ console (localhost:15672, Queues →
  search-indexer → Get messages), find it, then purge only if you understand
  the loss. Re-index afterwards.
- **Events were lost** (`EventsNotPublished`): the index is missing changes.
  Rebuild it with `docker compose run --rm indexer /app/indexer -reindex`.
