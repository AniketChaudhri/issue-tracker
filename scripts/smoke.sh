#!/usr/bin/env sh
# End-to-end smoke test against a running stack (local or CI).
# Usage: scripts/smoke.sh [base_url]
set -eu
BASE=${1:-http://localhost:8080}
AUTH="Authorization: Bearer dev-alice"
fail() { echo "FAIL: $*"; exit 1; }

echo "1. create an issue through nginx"
TITLE="smoke-$(date +%s)"
ID=$(curl -fsS -H "$AUTH" -H 'Content-Type: application/json' \
  -d "{\"title\":\"$TITLE\",\"component\":\"search\",\"priority\":\"p1\"}" \
  "$BASE/api/v1/issues" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
[ -n "$ID" ] || fail "no id returned"
echo "   created #$ID"

echo "2. read it back"
curl -fsS -H "$AUTH" "$BASE/api/v1/issues/$ID" | grep -q "$TITLE" || fail "issue not readable"

echo "3. wait for it to become searchable (queue -> indexer -> OpenSearch)"
i=0
until curl -fsS -H "$AUTH" -H 'Content-Type: application/json' -d "{\"query\":\"$TITLE\"}" \
    "$BASE/api/v1/search" | grep -q "\"id\":$ID"; do
  i=$((i+1)); [ $i -lt 30 ] || fail "not searchable after 15s"; sleep 0.5
done
echo "   searchable after ~$((i*500)) ms"

echo "4. stale update is rejected with 409"
CODE=$(curl -s -o /dev/null -w '%{http_code}' -X PATCH -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"version":0,"title":"stale"}' "$BASE/api/v1/issues/$ID")
[ "$CODE" = 409 ] || fail "expected 409, got $CODE"

echo "5. no token is rejected with 401"
CODE=$(curl -s -o /dev/null -w '%{http_code}' "$BASE/api/v1/issues")
[ "$CODE" = 401 ] || fail "expected 401, got $CODE"
echo "PASS"
