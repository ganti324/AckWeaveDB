#!/usr/bin/env bash
set -euo pipefail

psql --username postgres --dbname postgres --set ON_ERROR_STOP=1 --set "lab_password=$PARROTDB_LAB_PASSWORD" <<'SQL'
CREATE ROLE lab WITH LOGIN SUPERUSER PASSWORD :'lab_password';
CREATE EXTENSION documentdb CASCADE;
SQL
