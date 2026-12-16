#!/usr/bin/env bash
set -Eeuo pipefail

data_dir="${PGDATA:-/var/lib/postgresql/data}"
deadline=$((SECONDS + ${BOOTSTRAP_TIMEOUT_SECONDS:-60}))
until pg_isready -h primary -p 5432 -U postgres -d replication_lab; do
  if (( SECONDS >= deadline )); then
    echo "primary was not ready within ${BOOTSTRAP_TIMEOUT_SECONDS:-60}s" >&2
    exit 1
  fi
  sleep 1
done

if [[ -s "$data_dir/PG_VERSION" ]]; then
  echo "standby data directory already initialized: $data_dir"
  exit 0
fi
mkdir -p "$data_dir"
chmod 0700 "$data_dir"
pg_basebackup -h primary -p 5432 -U replicator -D "$data_dir" \
  -R -X stream -S standby1 --checkpoint=fast --no-password
test -s "$data_dir/PG_VERSION"
