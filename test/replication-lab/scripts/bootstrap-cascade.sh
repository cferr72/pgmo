#!/usr/bin/env bash
set -Eeuo pipefail
data_dir="${PGDATA:-/var/lib/postgresql/data}"
if [[ ! -s "$data_dir/PG_VERSION" ]]; then
  mkdir -p "$(dirname "$data_dir")"
  pg_basebackup -h standby -p 5432 -U replicator -D "$data_dir" \
    -R -X stream -S cascade1 -C --checkpoint=fast --no-password
fi
chmod 0700 "$data_dir"
chown -R postgres:postgres /var/lib/postgresql
exec gosu postgres postgres -D "$data_dir" -c hot_standby=on -c primary_slot_name=cascade1
