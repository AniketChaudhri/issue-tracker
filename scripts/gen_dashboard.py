"""Generates deploy/grafana/dashboards/issue-tracker.json.
Edit the PANELS list and re-run: python scripts/gen_dashboard.py"""
import json, pathlib

API = 'job="api",route=~"/api/.*"'
PANELS = [
    # (title, unit, [(expr, legend)])
    ("Requests per second, by node", "reqps",
     [(f'sum by (instance) (rate(http_requests_total{{{API}}}[1m]))', "{{instance}}")]),
    ("Error rate (5xx %)", "percent",
     [(f'100 * sum(rate(http_requests_total{{{API},code=~"5.."}}[1m])) / clamp_min(sum(rate(http_requests_total{{{API}}}[1m])), 0.001)', "5xx %")]),
    ("Latency p50 / p95 / p99", "s",
     [(f'histogram_quantile({q}, sum by (le) (rate(http_request_duration_seconds_bucket{{{API}}}[1m])))', f"p{int(q*100)}") for q in (0.5, 0.95, 0.99)]),
    ("p95 latency by route", "s",
     [(f'histogram_quantile(0.95, sum by (le, route) (rate(http_request_duration_seconds_bucket{{{API}}}[1m])))', "{{route}}")]),
    ("In-flight requests and goroutines", "short",
     [('http_requests_in_flight{job="api"}', "in-flight {{instance}}"), ('go_goroutines{job="api"}', "goroutines {{instance}}")]),
    ("DB pool: in use vs max", "short",
     [('go_sql_in_use_connections{job="api"}', "in use {{instance}}"), ('go_sql_max_open_connections{job="api"}', "max {{instance}}")]),
    ("DB pool: waits per second", "short",
     [('rate(go_sql_wait_count_total{job="api"}[1m])', "{{instance}}")]),
    ("Events published", "short",
     [('sum by (result) (rate(events_published_total[1m]))', "{{result}}")]),
    ("Indexer: events consumed", "short",
     [('sum by (result) (rate(indexer_events_consumed_total[1m]))', "{{result}}")]),
    ("Indexer queue depth", "short",
     [('rabbitmq_queue_messages_ready{queue="search-indexer"}', "ready"), ('rabbitmq_queue_messages_unacked{queue="search-indexer"}', "unacked")]),
    ("Search index lag p95 (change -> searchable)", "s",
     [('histogram_quantile(0.95, sum by (le) (rate(indexer_lag_seconds_bucket[5m])))', "p95")]),
    ("Status codes", "reqps",
     [(f'sum by (code) (rate(http_requests_total{{{API}}}[1m]))', "{{code}}")]),
]

panels = []
for i, (title, unit, targets) in enumerate(PANELS):
    panels.append({
        "id": i + 1, "type": "timeseries", "title": title,
        "datasource": {"type": "prometheus", "uid": "prometheus"},
        "gridPos": {"h": 8, "w": 12, "x": (i % 2) * 12, "y": (i // 2) * 8},
        "fieldConfig": {"defaults": {"unit": unit}, "overrides": []},
        "targets": [{"refId": chr(65 + j), "expr": e, "legendFormat": l} for j, (e, l) in enumerate(targets)],
    })

dash = {"uid": "issue-tracker", "title": "Issue Tracker: service health", "schemaVersion": 39,
        "time": {"from": "now-30m", "to": "now"}, "refresh": "10s", "panels": panels}
out = pathlib.Path(__file__).resolve().parent.parent / "deploy/grafana/dashboards/issue-tracker.json"
out.write_text(json.dumps(dash, indent=2))
print("wrote", out)
