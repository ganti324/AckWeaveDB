#!/usr/bin/env bash
set -euo pipefail

usage() {
  printf 'Usage: %s [--backend-upgrade | --export-recovery /cert.pem /archive.tar | --restore-recovery /key.pem /archive.tar]\n' "$0" >&2
  exit 2
}

mode=${1:-}
case "$mode" in
  ""|--backend-upgrade) [ "$#" -le 1 ] || usage ;;
  --export-recovery|--restore-recovery)
    [ "$#" -eq 3 ] || usage
    [[ "$2" = /* && "$3" = /* ]] || usage
    ;;
  *) usage ;;
esac

cd "$(dirname "$0")/../.."
export PARROTDB_LAB_PASSWORD
PARROTDB_LAB_PASSWORD=$(openssl rand -hex 24)
project_id=$(openssl rand -hex 6)
PARROTDB_LAB_PROJECT="parrotdb-lab-$project_id"
work_dir=$(mktemp -d)
upgrade_image=
export PARROTDB_LAB_CERT_DIR="$work_dir/tls"
export PARROTDB_LAB_RESTORE_KEY_DIR="$work_dir/restore-key"
compose=(docker compose --project-name "$PARROTDB_LAB_PROJECT" --file lab/replication/compose.yml)
rollback=(docker compose --project-name "$PARROTDB_LAB_PROJECT-rollback" --file lab/replication/compose.yml)
export PARROTDB_LAB_PROJECT
export PARROTDB_LAB_ROOT
PARROTDB_LAB_ROOT=$(pwd -P)

cleanup() {
  result=$?
  if [ "$result" -ne 0 ]; then
    "${compose[@]}" --profile backup-restore ps --all >&2 || true
    "${compose[@]}" --profile backup-restore logs --tail 100 >&2 || true
  fi
  if [ "$mode" = --backend-upgrade ]; then
    if [ "$result" -ne 0 ]; then
      "${rollback[@]}" logs --tail 100 >&2 || true
    fi
    "${rollback[@]}" down --volumes || result=1
  fi
  "${compose[@]}" --profile backup-restore down --volumes || result=1
  if [ -n "$upgrade_image" ]; then
    docker image rm "$upgrade_image" || result=1
  fi
  rm -rf "$work_dir" || result=1
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

mkdir -m 700 "$PARROTDB_LAB_CERT_DIR" "$PARROTDB_LAB_RESTORE_KEY_DIR"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 \
  -keyout "$work_dir/ca.key" -out "$PARROTDB_LAB_CERT_DIR/ca.crt" \
  -subj '/CN=AckWeaveDB replication lab CA'
openssl req -newkey rsa:2048 -nodes \
  -keyout "$PARROTDB_LAB_CERT_DIR/server.key" -out "$work_dir/server.csr" \
  -subj '/CN=127.0.0.1'
printf '%s\n' 'subjectAltName=IP:127.0.0.1' 'extendedKeyUsage=serverAuth' \
  > "$work_dir/server.ext"
openssl x509 -req -days 1 -in "$work_dir/server.csr" \
  -CA "$PARROTDB_LAB_CERT_DIR/ca.crt" -CAkey "$work_dir/ca.key" \
  -CAserial "$work_dir/ca.srl" -CAcreateserial -extfile "$work_dir/server.ext" \
  -out "$PARROTDB_LAB_CERT_DIR/server.crt"
case "$mode" in
  --export-recovery)
    cp "$2" "$PARROTDB_LAB_CERT_DIR/backup.crt"
    ;;
  --restore-recovery)
    install -m 600 "$2" "$PARROTDB_LAB_RESTORE_KEY_DIR/backup.key"
    ;;
  ""|--backend-upgrade)
    openssl req -x509 -newkey rsa:2048 -nodes -days 1 \
      -keyout "$PARROTDB_LAB_RESTORE_KEY_DIR/backup.key" -out "$PARROTDB_LAB_CERT_DIR/backup.crt" \
      -subj '/CN=AckWeaveDB replication lab backup recipient'
    ;;
esac

postgres_url() {
  local addr service=$1
  shift
  addr=$("$@" port "$service" 5432) || return
  printf 'postgres://lab:%s@%s/postgres?sslmode=verify-full&sslrootcert=%s/ca.crt' \
    "$PARROTDB_LAB_PASSWORD" "$addr" "$PARROTDB_LAB_CERT_DIR"
}

test_backend_stage() {
  local stage=$1
  shift
  PARROTDB_LAB_PRIMARY=$(postgres_url primary "$@")
  PARROTDB_LAB_BACKEND_STAGE=$stage \
    go test -buildvcs=false -run '^TestBackendUpgradeRollback$' -count=1 -timeout=40s -v ./lab/replication
}

if [ "$mode" = --backend-upgrade ]; then
  previous_image=ghcr.io/ferretdb/postgres-documentdb:17-0.106.0-ferretdb-2.5.0@sha256:4a2364db8c91fd82855a4eab326202e247aa9ed6a6e8a85c76c1693a5a9ab408
  candidate_image="$PARROTDB_LAB_PROJECT-backend:17"
  docker build --tag "$candidate_image" - < lab/replication/backend-upgrade.Dockerfile
  upgrade_image=$candidate_image
  export PARROTDB_LAB_POSTGRES_IMAGE=$previous_image
  "${compose[@]}" up --wait --wait-timeout 90 primary
  export PARROTDB_LAB_PRIMARY
  test_backend_stage before "${compose[@]}"
  "${compose[@]}" stop primary

  "${compose[@]}" run --rm --no-deps -T --entrypoint bash primary -euo pipefail -c '
    LC_ALL=C pg_controldata "$PGDATA" | grep -Eq "^Database cluster state:[[:space:]]+shut down$"
    tar -C "$PGDATA" -cf - .
  ' > "$work_dir/pre-upgrade.tar"

  export PARROTDB_LAB_POSTGRES_IMAGE=$upgrade_image
  "${compose[@]}" up --force-recreate --wait --wait-timeout 90 primary
  test_backend_stage upgraded "${compose[@]}"
  "${compose[@]}" stop primary

  export PARROTDB_LAB_POSTGRES_IMAGE=$previous_image
  "${rollback[@]}" run --rm --no-deps -T --entrypoint bash primary -euc '
    test -z "$(ls -A "$PGDATA")"
    tar -C "$PGDATA" -xf -
  ' < "$work_dir/pre-upgrade.tar"
  "${rollback[@]}" up --wait --wait-timeout 90 primary
  test_backend_stage restored "${rollback[@]}"
  exit
fi

export PARROTDB_LAB_PRIMARY
if [ "$mode" = --export-recovery ]; then
  "${compose[@]}" up --wait --wait-timeout 90 primary
  PARROTDB_LAB_PRIMARY=$(postgres_url primary "${compose[@]}")
  PARROTDB_LAB_RECOVERY_STAGE=export \
    go test -buildvcs=false -run '^TestRecoveryArchiveHandoff$' -count=1 -timeout=60s -v ./lab/replication
  "${compose[@]}" stop primary
  (
    set -o noclobber
    "${compose[@]}" run --rm --no-deps -T --entrypoint bash primary -euc '
      cd /archive
      exec tar -cf - basebackup.der wal/*.der
    ' > "$3"
  )
  exit
fi

if [ "$mode" = --restore-recovery ]; then
  restore_start=$SECONDS
  "${compose[@]}" run --rm --no-deps -T --entrypoint tar primary -C /archive -xf - < "$3"
  "${compose[@]}" up --wait --wait-timeout 90 restored
  "${compose[@]}" exec -T restored timeout 60s bash -euc '
    until [ "$(psql -XAt -U lab -d postgres -c "SELECT pg_is_in_recovery()")" = f ]; do sleep 1; done
  '
  "${compose[@]}" exec -T restored psql -X -v ON_ERROR_STOP=1 -U lab -d postgres <<'SQL'
\getenv lab_password POSTGRES_PASSWORD
ALTER ROLE lab PASSWORD :'lab_password';
SQL
  PARROTDB_LAB_PRIMARY=$(postgres_url restored "${compose[@]}")
  PARROTDB_LAB_RECOVERY_STAGE=restore \
    go test -buildvcs=false -run '^TestRecoveryArchiveHandoff$' -count=1 -timeout=60s -v ./lab/replication
  printf 'Restore completed in %ss (archive import through verified reads)\n' "$((SECONDS - restore_start))"
  exit
fi

"${compose[@]}" up --wait --wait-timeout 90
PARROTDB_LAB_PRIMARY=$(postgres_url primary "${compose[@]}")
go test -buildvcs=false -run '^TestWriteAcknowledgments$' -count=1 -timeout=90s -v ./lab/replication
PARROTDB_LAB_PRIMARY=$(postgres_url primary "${compose[@]}")
if [ -n "${PARROTDB_LAB_BASELINE:-}${PARROTDB_LAB_CANDIDATE:-}" ]; then
  go test -buildvcs=false -run '^TestBinaryUpgradeRollback$' -count=1 -timeout=60s -v ./lab/replication
fi
go test -buildvcs=false -run '^$' -bench=BenchmarkWritePolicies -benchtime=2s -count=1 -timeout=90s -v ./lab/replication
