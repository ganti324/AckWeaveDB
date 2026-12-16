#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
export PARROTDB_LAB_PASSWORD
PARROTDB_LAB_PASSWORD=$(openssl rand -hex 24)
project_id=$(openssl rand -hex 6)
PARROTDB_LAB_PROJECT="parrotdb-lab-$project_id"
compose=(docker compose --project-name "$PARROTDB_LAB_PROJECT" --file lab/replication/compose.yml)
export PARROTDB_LAB_PROJECT
export PARROTDB_LAB_ROOT
PARROTDB_LAB_ROOT=$(pwd -P)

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
export PARROTDB_LAB_PRIMARY
PARROTDB_LAB_PRIMARY=$(postgres_url primary)
go test -buildvcs=false -count=1 -timeout=90s -v ./lab/replication
PARROTDB_LAB_PRIMARY=$(postgres_url primary)
go test -buildvcs=false -run '^$' -bench=BenchmarkWritePolicies -benchtime=2s -count=1 -timeout=90s -v ./lab/replication
