#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/../.."
export PARROTDB_LAB_PASSWORD
PARROTDB_LAB_PASSWORD=$(openssl rand -hex 24)
project_id=$(openssl rand -hex 6)
PARROTDB_LAB_PROJECT="parrotdb-lab-$project_id"
PARROTDB_LAB_CERT_DIR=$(mktemp -d)
export PARROTDB_LAB_CERT_DIR
compose=(docker compose --project-name "$PARROTDB_LAB_PROJECT" --file lab/replication/compose.yml)
export PARROTDB_LAB_PROJECT
export PARROTDB_LAB_ROOT
PARROTDB_LAB_ROOT=$(pwd -P)

cleanup() {
  result=$?
  if [ "$result" -ne 0 ]; then
    "${compose[@]}" --profile backup-restore ps --all >&2 || true
    "${compose[@]}" --profile backup-restore logs --tail 30 >&2 || true
  fi
  "${compose[@]}" --profile backup-restore down --volumes || result=1
  rm -rf "$PARROTDB_LAB_CERT_DIR" || result=1
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

openssl req -x509 -newkey rsa:2048 -nodes -days 1 \
  -keyout "$PARROTDB_LAB_CERT_DIR/ca.key" -out "$PARROTDB_LAB_CERT_DIR/ca.crt" \
  -subj '/CN=ParrotDB replication lab CA'
openssl req -newkey rsa:2048 -nodes \
  -keyout "$PARROTDB_LAB_CERT_DIR/server.key" -out "$PARROTDB_LAB_CERT_DIR/server.csr" \
  -subj '/CN=127.0.0.1'
printf '%s\n' 'subjectAltName=IP:127.0.0.1' 'extendedKeyUsage=serverAuth' \
  > "$PARROTDB_LAB_CERT_DIR/server.ext"
openssl x509 -req -days 1 -in "$PARROTDB_LAB_CERT_DIR/server.csr" \
  -CA "$PARROTDB_LAB_CERT_DIR/ca.crt" -CAkey "$PARROTDB_LAB_CERT_DIR/ca.key" \
  -CAcreateserial -extfile "$PARROTDB_LAB_CERT_DIR/server.ext" \
  -out "$PARROTDB_LAB_CERT_DIR/server.crt"

"${compose[@]}" up --wait --wait-timeout 90

postgres_url() {
  local addr
  addr=$("${compose[@]}" port "$1" 5432) || return
  printf 'postgres://lab:%s@%s/postgres?sslmode=verify-full&sslrootcert=%s/ca.crt' \
    "$PARROTDB_LAB_PASSWORD" "$addr" "$PARROTDB_LAB_CERT_DIR"
}
export PARROTDB_LAB_PRIMARY
PARROTDB_LAB_PRIMARY=$(postgres_url primary)
go test -buildvcs=false -run '^TestWriteAcknowledgments$' -count=1 -timeout=90s -v ./lab/replication
PARROTDB_LAB_PRIMARY=$(postgres_url primary)
if [ -n "${PARROTDB_LAB_BASELINE:-}${PARROTDB_LAB_CANDIDATE:-}" ]; then
  go test -buildvcs=false -run '^TestBinaryUpgradeRollback$' -count=1 -timeout=60s -v ./lab/replication
fi
go test -buildvcs=false -run '^$' -bench=BenchmarkWritePolicies -benchtime=2s -count=1 -timeout=90s -v ./lab/replication
