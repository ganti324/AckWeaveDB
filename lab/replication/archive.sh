#!/usr/bin/env bash
set -euo pipefail

case "$1" in
  backup)
    tar -C "$2" -cf - . |
      openssl cms -encrypt -binary -stream -aes-256-gcm -outform DER -out /archive/basebackup.der.tmp /tmp/parrotdb-tls/backup.crt
    mv /archive/basebackup.der.tmp /archive/basebackup.der
    ;;
  push)
    openssl cms -encrypt -binary -stream -aes-256-gcm -outform DER -in "$2" -out "/archive/wal/$3.der.tmp" /tmp/parrotdb-tls/backup.crt
    mv "/archive/wal/$3.der.tmp" "/archive/wal/$3.der"
    ;;
  restore)
    openssl cms -decrypt -binary -inform DER -in /archive/basebackup.der -inkey /restore-key/backup.key |
      tar -xf - -C "$2"
    ;;
  get)
    [ -f "/archive/wal/$2.der" ] || exit 1
    trap 'rm -f -- "$3.tmp"' EXIT
    openssl cms -decrypt -binary -inform DER -in "/archive/wal/$2.der" -inkey /restore-key/backup.key -out "$3.tmp"
    mv "$3.tmp" "$3"
    ;;
  *)
    echo "Unsupported archive operation: $1" >&2
    exit 2
    ;;
esac
