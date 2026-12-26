-- PostgreSQL 15
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL,
	COALESCE(p.command, ''), COALESCE(p.phase, ''), COALESCE(p.cluster_index_relid, 0),
	COALESCE(p.heap_tuples_scanned, 0), COALESCE(p.heap_tuples_written, 0), COALESCE(0::bigint, 0),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.index_rebuild_count, 0)
FROM pg_catalog.pg_stat_progress_cluster p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 16
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL,
	COALESCE(p.command, ''), COALESCE(p.phase, ''), COALESCE(p.cluster_index_relid, 0),
	COALESCE(p.heap_tuples_scanned, 0), COALESCE(p.heap_tuples_written, 0), COALESCE(0::bigint, 0),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.index_rebuild_count, 0)
FROM pg_catalog.pg_stat_progress_cluster p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 17
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL,
	COALESCE(p.command, ''), COALESCE(p.phase, ''), COALESCE(p.cluster_index_relid, 0),
	COALESCE(p.heap_tuples_scanned, 0), COALESCE(p.heap_tuples_written, 0), COALESCE(0::bigint, 0),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.index_rebuild_count, 0)
FROM pg_catalog.pg_stat_progress_cluster p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 18
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL,
	COALESCE(p.command, ''), COALESCE(p.phase, ''), COALESCE(p.cluster_index_relid, 0),
	COALESCE(p.heap_tuples_scanned, 0), COALESCE(p.heap_tuples_written, 0), COALESCE(0::bigint, 0),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.index_rebuild_count, 0)
FROM pg_catalog.pg_stat_progress_cluster p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 19
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL,
	COALESCE(p.command, ''), COALESCE(p.phase, ''), COALESCE(p.repack_index_relid, 0),
	COALESCE(p.heap_tuples_scanned, 0), COALESCE(p.heap_tuples_inserted + p.heap_tuples_updated, 0), COALESCE(p.heap_tuples_deleted, 0),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.index_rebuild_count, 0)
FROM pg_catalog.pg_stat_progress_repack p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
