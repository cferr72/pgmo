-- PostgreSQL 15
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL, COALESCE(p.phase, ''),
	COALESCE(p.sample_blks_total, 0), COALESCE(p.sample_blks_scanned, 0),
	COALESCE(p.ext_stats_total, 0), COALESCE(p.ext_stats_computed, 0),
	COALESCE(p.child_tables_total, 0), COALESCE(p.child_tables_done, 0), COALESCE(p.current_child_table_relid, 0),
	COALESCE(0::double precision, 0)
FROM pg_catalog.pg_stat_progress_analyze p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 16
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL, COALESCE(p.phase, ''),
	COALESCE(p.sample_blks_total, 0), COALESCE(p.sample_blks_scanned, 0),
	COALESCE(p.ext_stats_total, 0), COALESCE(p.ext_stats_computed, 0),
	COALESCE(p.child_tables_total, 0), COALESCE(p.child_tables_done, 0), COALESCE(p.current_child_table_relid, 0),
	COALESCE(0::double precision, 0)
FROM pg_catalog.pg_stat_progress_analyze p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 17
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL, COALESCE(p.phase, ''),
	COALESCE(p.sample_blks_total, 0), COALESCE(p.sample_blks_scanned, 0),
	COALESCE(p.ext_stats_total, 0), COALESCE(p.ext_stats_computed, 0),
	COALESCE(p.child_tables_total, 0), COALESCE(p.child_tables_done, 0), COALESCE(p.current_child_table_relid, 0),
	COALESCE(0::double precision, 0)
FROM pg_catalog.pg_stat_progress_analyze p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 18
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL, COALESCE(p.phase, ''),
	COALESCE(p.sample_blks_total, 0), COALESCE(p.sample_blks_scanned, 0),
	COALESCE(p.ext_stats_total, 0), COALESCE(p.ext_stats_computed, 0),
	COALESCE(p.child_tables_total, 0), COALESCE(p.child_tables_done, 0), COALESCE(p.current_child_table_relid, 0),
	COALESCE(p.delay_time, 0)
FROM pg_catalog.pg_stat_progress_analyze p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
-- PostgreSQL 19
SELECT p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL, COALESCE(p.phase, ''),
	COALESCE(p.sample_blks_total, 0), COALESCE(p.sample_blks_scanned, 0),
	COALESCE(p.ext_stats_total, 0), COALESCE(p.ext_stats_computed, 0),
	COALESCE(p.child_tables_total, 0), COALESCE(p.child_tables_done, 0), COALESCE(p.current_child_table_relid, 0),
	COALESCE(p.delay_time, 0)
FROM pg_catalog.pg_stat_progress_analyze p
LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY p.pid
