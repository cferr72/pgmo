-- PostgreSQL 15
SELECT s.indexrelid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, s.relid, s.relname::pg_catalog.text,
	COALESCE(s.idx_scan, 0), NULL::pg_catalog.timestamptz,
	COALESCE(s.idx_tup_read, 0), COALESCE(s.idx_tup_fetch, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_indexes s
JOIN pg_catalog.pg_class c ON c.oid = s.indexrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_indexes io ON io.indexrelid = s.indexrelid
WHERE true
-- PostgreSQL 16
SELECT s.indexrelid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, s.relid, s.relname::pg_catalog.text,
	COALESCE(s.idx_scan, 0), s.last_idx_scan,
	COALESCE(s.idx_tup_read, 0), COALESCE(s.idx_tup_fetch, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_indexes s
JOIN pg_catalog.pg_class c ON c.oid = s.indexrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_indexes io ON io.indexrelid = s.indexrelid
WHERE true
-- PostgreSQL 17
SELECT s.indexrelid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, s.relid, s.relname::pg_catalog.text,
	COALESCE(s.idx_scan, 0), s.last_idx_scan,
	COALESCE(s.idx_tup_read, 0), COALESCE(s.idx_tup_fetch, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_indexes s
JOIN pg_catalog.pg_class c ON c.oid = s.indexrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_indexes io ON io.indexrelid = s.indexrelid
WHERE true
-- PostgreSQL 18
SELECT s.indexrelid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, s.relid, s.relname::pg_catalog.text,
	COALESCE(s.idx_scan, 0), s.last_idx_scan,
	COALESCE(s.idx_tup_read, 0), COALESCE(s.idx_tup_fetch, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_indexes s
JOIN pg_catalog.pg_class c ON c.oid = s.indexrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_indexes io ON io.indexrelid = s.indexrelid
WHERE true
-- PostgreSQL 19
SELECT s.indexrelid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, s.relid, s.relname::pg_catalog.text,
	COALESCE(s.idx_scan, 0), s.last_idx_scan,
	COALESCE(s.idx_tup_read, 0), COALESCE(s.idx_tup_fetch, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_indexes s
JOIN pg_catalog.pg_class c ON c.oid = s.indexrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_indexes io ON io.indexrelid = s.indexrelid
WHERE true
