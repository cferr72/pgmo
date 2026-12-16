#!/usr/bin/env bash
set -Eeuo pipefail
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
  --set=replication_password="$LAB_REPLICATION_PASSWORD" \
  --set=monitor_password="$LAB_MONITOR_PASSWORD" \
  --set=observer_password="$LAB_OBSERVER_PASSWORD" <<'SQL'
CREATE ROLE replicator WITH LOGIN REPLICATION PASSWORD :'replication_password';
CREATE ROLE lab_monitor WITH LOGIN PASSWORD :'monitor_password';
GRANT pg_monitor TO lab_monitor;
CREATE ROLE lab_observer WITH LOGIN PASSWORD :'observer_password';

CREATE TABLE public.replication_probe (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    written_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    payload text NOT NULL
);
INSERT INTO public.replication_probe(payload)
SELECT 'seed-' || g FROM generate_series(1, 100) AS g;

SELECT pg_create_physical_replication_slot('standby1');
SELECT pg_create_logical_replication_slot('logical_probe', 'pgoutput');
CREATE PUBLICATION lab_pub FOR TABLE public.replication_probe;
SQL
printf '%s\n' 'host replication replicator all scram-sha-256' >> "$PGDATA/pg_hba.conf"
