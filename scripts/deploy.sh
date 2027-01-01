#!/usr/bin/env sh
# Rolling deploy: replace one API node at a time so users never see downtime.
#
#   scripts/deploy.sh <tag>          deploy ghcr image <tag> (IMAGE env overrides the repo)
#   scripts/deploy.sh local          deploy the locally built image
#   Rollback: run it again with the previous tag (see .deploy-history).
#
# Order matters:
#   1. migrate first. The OLD code keeps running against the NEW schema for a
#      few minutes, so every migration must be backward compatible.
#   2. api2 (backup) first, then api1 (primary). While api1 restarts, nginx
#      sends traffic to api2, which already runs the new version.
#   3. indexer last.
#   4. smoke test; on failure, print the rollback command.
set -eu
TAG=${1:?usage: deploy.sh <tag>}
export TAG
if [ "$TAG" = local ]; then export IMAGE=issue-tracker; else export IMAGE=${IMAGE:-ghcr.io/aniketchaudhri/issue-tracker}; fi
PREV=$(tail -n 1 .deploy-history 2>/dev/null | cut -d' ' -f2 || true)
echo "deploying $IMAGE:$TAG (previous: ${PREV:-none})"

[ "$TAG" = local ] || docker compose pull migrate api1 api2 indexer

echo "1/4 migrations"
docker compose run --rm migrate

wait_healthy() {
  cid=$(docker compose ps -q "$1")
  for _ in $(seq 1 60); do
    [ "$(docker inspect -f '{{.State.Health.Status}}' "$cid")" = healthy ] && return 0
    sleep 1
  done
  echo "$1 did not become healthy"; return 1
}

for node in api2 api1; do
  echo "2/4 replacing $node"
  docker compose up -d --no-deps --force-recreate "$node"
  wait_healthy "$node"
done

echo "3/4 indexer"
docker compose up -d --no-deps --force-recreate indexer

echo "4/4 smoke test"
if ! sh scripts/smoke.sh; then
  echo "SMOKE TEST FAILED. Roll back with: scripts/deploy.sh ${PREV:-<previous tag>}"
  exit 1
fi
echo "$(date -u +%Y-%m-%dT%H:%M:%SZ) $TAG" >> .deploy-history
echo "deployed $TAG"
