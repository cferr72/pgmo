-- PostgreSQL 15

-- PostgreSQL 16
SELECT i.backend_type, i.object, i.context,
	COALESCE(i.reads, 0), COALESCE((i.reads * i.op_bytes)::bigint, 0),
	COALESCE(i.writes, 0), COALESCE((i.writes * i.op_bytes)::bigint, 0),
	COALESCE(i.extends, 0), COALESCE((i.extends * i.op_bytes)::bigint, 0),
	COALESCE(i.writebacks, 0), COALESCE(i.fsyncs, 0),
	COALESCE(i.hits, 0), COALESCE(i.evictions, 0), COALESCE(i.reuses, 0),
	COALESCE(i.read_time, 0), COALESCE(i.write_time, 0), COALESCE(i.writeback_time, 0),
	COALESCE(i.extend_time, 0), COALESCE(i.fsync_time, 0),
	i.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_io i
ORDER BY i.backend_type, i.object, i.context
-- PostgreSQL 17
SELECT i.backend_type, i.object, i.context,
	COALESCE(i.reads, 0), COALESCE((i.reads * i.op_bytes)::bigint, 0),
	COALESCE(i.writes, 0), COALESCE((i.writes * i.op_bytes)::bigint, 0),
	COALESCE(i.extends, 0), COALESCE((i.extends * i.op_bytes)::bigint, 0),
	COALESCE(i.writebacks, 0), COALESCE(i.fsyncs, 0),
	COALESCE(i.hits, 0), COALESCE(i.evictions, 0), COALESCE(i.reuses, 0),
	COALESCE(i.read_time, 0), COALESCE(i.write_time, 0), COALESCE(i.writeback_time, 0),
	COALESCE(i.extend_time, 0), COALESCE(i.fsync_time, 0),
	i.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_io i
ORDER BY i.backend_type, i.object, i.context
-- PostgreSQL 18
SELECT i.backend_type, i.object, i.context,
	COALESCE(i.reads, 0), COALESCE((i.read_bytes)::bigint, 0),
	COALESCE(i.writes, 0), COALESCE((i.write_bytes)::bigint, 0),
	COALESCE(i.extends, 0), COALESCE((i.extend_bytes)::bigint, 0),
	COALESCE(i.writebacks, 0), COALESCE(i.fsyncs, 0),
	COALESCE(i.hits, 0), COALESCE(i.evictions, 0), COALESCE(i.reuses, 0),
	COALESCE(i.read_time, 0), COALESCE(i.write_time, 0), COALESCE(i.writeback_time, 0),
	COALESCE(i.extend_time, 0), COALESCE(i.fsync_time, 0),
	i.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_io i
ORDER BY i.backend_type, i.object, i.context
-- PostgreSQL 19
SELECT i.backend_type, i.object, i.context,
	COALESCE(i.reads, 0), COALESCE((i.read_bytes)::bigint, 0),
	COALESCE(i.writes, 0), COALESCE((i.write_bytes)::bigint, 0),
	COALESCE(i.extends, 0), COALESCE((i.extend_bytes)::bigint, 0),
	COALESCE(i.writebacks, 0), COALESCE(i.fsyncs, 0),
	COALESCE(i.hits, 0), COALESCE(i.evictions, 0), COALESCE(i.reuses, 0),
	COALESCE(i.read_time, 0), COALESCE(i.write_time, 0), COALESCE(i.writeback_time, 0),
	COALESCE(i.extend_time, 0), COALESCE(i.fsync_time, 0),
	i.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_io i
ORDER BY i.backend_type, i.object, i.context
