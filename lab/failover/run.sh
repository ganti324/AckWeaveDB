#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
export PARROTDB_LAB_PASSWORD
PARROTDB_LAB_PASSWORD=$(openssl rand -hex 24)
project_id=$(openssl rand -hex 6)
PARROTDB_FAILOVER_PROJECT="parrotdb-failover-$project_id"
compose=(docker compose --project-name "$PARROTDB_FAILOVER_PROJECT" --file lab/failover/compose.yml)
export PARROTDB_FAILOVER_PROJECT
export PARROTDB_FAILOVER_ROOT
PARROTDB_FAILOVER_ROOT=$(pwd -P)

cleanup() {
  result=$?
  if [ "$result" -ne 0 ]; then
    "${compose[@]}" ps --all >&2 || true
    "${compose[@]}" logs --tail 50 >&2 || true
  fi
  "${compose[@]}" down --volumes || result=1
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

"${compose[@]}" up --build --wait --wait-timeout 180

addr=$("${compose[@]}" port haproxy 5432)
export PARROTDB_FAILOVER_PRIMARY="postgres://lab:${PARROTDB_LAB_PASSWORD}@${addr}/postgres?sslmode=disable"
for service in primary replica-a replica-b; do
  addr=$("${compose[@]}" port "$service" 8008)
  variable=$(printf 'PARROTDB_FAILOVER_REST_%s' "${service//-/_}" | tr '[:lower:]' '[:upper:]')
  printf -v "$variable" 'http://%s' "$addr"
  export "$variable"
done
go test -buildvcs=false -count=1 -timeout=300s -v ./lab/failover
