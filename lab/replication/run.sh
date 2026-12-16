#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
export PARROTDB_LAB_PASSWORD
PARROTDB_LAB_PASSWORD=$(openssl rand -hex 24)
project_id=$(openssl rand -hex 6)
compose=(docker compose --project-name "parrotdb-lab-$project_id" --file lab/replication/compose.yml)

cleanup() {
  result=$?
  if [ "$result" -ne 0 ]; then
    "${compose[@]}" ps --all >&2 || true
    "${compose[@]}" logs --tail 30 >&2 || true
  fi
  "${compose[@]}" down --volumes || result=1
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

"${compose[@]}" up --wait --wait-timeout 90

postgres_url() {
  local addr
  addr=$("${compose[@]}" port "$1" 5432) || return
  printf 'postgres://lab:%s@%s/postgres?sslmode=disable' "$PARROTDB_LAB_PASSWORD" "$addr"
}
export PARROTDB_LAB_PRIMARY PARROTDB_LAB_REPLICA_A PARROTDB_LAB_REPLICA_B
PARROTDB_LAB_PRIMARY=$(postgres_url primary)
PARROTDB_LAB_REPLICA_A=$(postgres_url replica-a)
PARROTDB_LAB_REPLICA_B=$(postgres_url replica-b)
go test -buildvcs=false -count=1 -timeout=90s -v ./lab/replication
