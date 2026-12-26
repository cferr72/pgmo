-- PostgreSQL 15
SELECT w.wal_records, w.wal_fpi, w.wal_bytes::bigint, w.wal_buffers_full,
	w.wal_write, w.wal_sync,
	w.wal_write_time, w.wal_sync_time,
	w.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_wal w
-- PostgreSQL 16
SELECT w.wal_records, w.wal_fpi, w.wal_bytes::bigint, w.wal_buffers_full,
	w.wal_write, w.wal_sync,
	w.wal_write_time, w.wal_sync_time,
	w.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_wal w
-- PostgreSQL 17
SELECT w.wal_records, w.wal_fpi, w.wal_bytes::bigint, w.wal_buffers_full,
	w.wal_write, w.wal_sync,
	w.wal_write_time, w.wal_sync_time,
	w.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_wal w
-- PostgreSQL 18
SELECT w.wal_records, w.wal_fpi, w.wal_bytes::bigint, w.wal_buffers_full,
	0::bigint, 0::bigint,
	0::double precision, 0::double precision,
	w.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_wal w
-- PostgreSQL 19
SELECT w.wal_records, w.wal_fpi, w.wal_bytes::bigint, w.wal_buffers_full,
	0::bigint, 0::bigint,
	0::double precision, 0::double precision,
	w.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_wal w
