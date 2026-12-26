-- PostgreSQL 15
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL, COALESCE(p.phase, ''),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.heap_blks_vacuumed, 0),
	COALESCE(p.index_vacuum_count, 0),
	COALESCE(p.num_dead_tuples, 0),
	COALESCE(p.max_dead_tuples, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::double precision, 0)
FROM pg_catalog.pg_stat_progress_vacuum p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 16
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL, COALESCE(p.phase, ''),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.heap_blks_vacuumed, 0),
	COALESCE(p.index_vacuum_count, 0),
	COALESCE(p.num_dead_tuples, 0),
	COALESCE(p.max_dead_tuples, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::double precision, 0)
FROM pg_catalog.pg_stat_progress_vacuum p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 17
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL, COALESCE(p.phase, ''),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.heap_blks_vacuumed, 0),
	COALESCE(p.index_vacuum_count, 0),
	COALESCE(p.num_dead_item_ids, 0),
	COALESCE(0::bigint, 0),
	COALESCE(p.max_dead_tuple_bytes, 0),
	COALESCE(p.dead_tuple_bytes, 0),
	COALESCE(p.indexes_total, 0),
	COALESCE(p.indexes_processed, 0),
	COALESCE(0::double precision, 0)
FROM pg_catalog.pg_stat_progress_vacuum p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 18
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL, COALESCE(p.phase, ''),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.heap_blks_vacuumed, 0),
	COALESCE(p.index_vacuum_count, 0),
	COALESCE(p.num_dead_item_ids, 0),
	COALESCE(0::bigint, 0),
	COALESCE(p.max_dead_tuple_bytes, 0),
	COALESCE(p.dead_tuple_bytes, 0),
	COALESCE(p.indexes_total, 0),
	COALESCE(p.indexes_processed, 0),
	COALESCE(p.delay_time, 0)
FROM pg_catalog.pg_stat_progress_vacuum p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 19
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL, COALESCE(p.phase, ''),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.heap_blks_vacuumed, 0),
	COALESCE(p.index_vacuum_count, 0),
	COALESCE(p.num_dead_item_ids, 0),
	COALESCE(0::bigint, 0),
	COALESCE(p.max_dead_tuple_bytes, 0),
	COALESCE(p.dead_tuple_bytes, 0),
	COALESCE(p.indexes_total, 0),
	COALESCE(p.indexes_processed, 0),
	COALESCE(p.delay_time, 0)
FROM pg_catalog.pg_stat_progress_vacuum p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
