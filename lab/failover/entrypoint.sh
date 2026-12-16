#!/usr/bin/env bash
set -euo pipefail

data_dir="${PATRONI_POSTGRESQL_DATA_DIR:-/var/lib/postgresql/data}"
install -d -m 0700 -o postgres -g postgres "$data_dir"

exec gosu postgres patroni "$@"
