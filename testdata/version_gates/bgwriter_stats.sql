-- PostgreSQL 15
SELECT b.buffers_clean, b.maxwritten_clean, b.buffers_alloc,
	b.buffers_backend,
	b.buffers_backend_fsync,
	b.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_bgwriter b
-- PostgreSQL 16
SELECT b.buffers_clean, b.maxwritten_clean, b.buffers_alloc,
	b.buffers_backend,
	b.buffers_backend_fsync,
	b.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_bgwriter b
-- PostgreSQL 17
SELECT b.buffers_clean, b.maxwritten_clean, b.buffers_alloc,
	0::bigint,
	0::bigint,
	b.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_bgwriter b
-- PostgreSQL 18
SELECT b.buffers_clean, b.maxwritten_clean, b.buffers_alloc,
	0::bigint,
	0::bigint,
	b.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_bgwriter b
-- PostgreSQL 19
SELECT b.buffers_clean, b.maxwritten_clean, b.buffers_alloc,
	0::bigint,
	0::bigint,
	b.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_bgwriter b
