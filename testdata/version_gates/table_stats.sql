-- PostgreSQL 15
SELECT s.relid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	COALESCE(s.seq_scan, 0), NULL::pg_catalog.timestamptz, COALESCE(s.seq_tup_read, 0),
	COALESCE(s.idx_scan, 0), NULL::pg_catalog.timestamptz, COALESCE(s.idx_tup_fetch, 0),
	COALESCE(s.n_tup_ins, 0), COALESCE(s.n_tup_upd, 0), COALESCE(s.n_tup_del, 0),
	COALESCE(s.n_tup_hot_upd, 0), COALESCE(0::bigint, 0),
	COALESCE(s.n_live_tup, 0), COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	s.last_vacuum, s.last_autovacuum, s.last_analyze, s.last_autoanalyze,
	COALESCE(s.vacuum_count, 0), COALESCE(s.autovacuum_count, 0), COALESCE(s.analyze_count, 0), COALESCE(s.autoanalyze_count, 0),
	COALESCE(0::double precision, 0),
	COALESCE(0::double precision, 0),
	COALESCE(0::double precision, 0),
	COALESCE(0::double precision, 0),
	COALESCE(io.heap_blks_read, 0), COALESCE(io.heap_blks_hit, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	COALESCE(io.toast_blks_read, 0), COALESCE(io.toast_blks_hit, 0),
	COALESCE(io.tidx_blks_read, 0), COALESCE(io.tidx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_tables s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_tables io ON io.relid = s.relid
WHERE true
-- PostgreSQL 16
SELECT s.relid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	COALESCE(s.seq_scan, 0), s.last_seq_scan, COALESCE(s.seq_tup_read, 0),
	COALESCE(s.idx_scan, 0), s.last_idx_scan, COALESCE(s.idx_tup_fetch, 0),
	COALESCE(s.n_tup_ins, 0), COALESCE(s.n_tup_upd, 0), COALESCE(s.n_tup_del, 0),
	COALESCE(s.n_tup_hot_upd, 0), COALESCE(s.n_tup_newpage_upd, 0),
	COALESCE(s.n_live_tup, 0), COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	s.last_vacuum, s.last_autovacuum, s.last_analyze, s.last_autoanalyze,
	COALESCE(s.vacuum_count, 0), COALESCE(s.autovacuum_count, 0), COALESCE(s.analyze_count, 0), COALESCE(s.autoanalyze_count, 0),
	COALESCE(0::double precision, 0),
	COALESCE(0::double precision, 0),
	COALESCE(0::double precision, 0),
	COALESCE(0::double precision, 0),
	COALESCE(io.heap_blks_read, 0), COALESCE(io.heap_blks_hit, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	COALESCE(io.toast_blks_read, 0), COALESCE(io.toast_blks_hit, 0),
	COALESCE(io.tidx_blks_read, 0), COALESCE(io.tidx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_tables s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_tables io ON io.relid = s.relid
WHERE true
-- PostgreSQL 17
SELECT s.relid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	COALESCE(s.seq_scan, 0), s.last_seq_scan, COALESCE(s.seq_tup_read, 0),
	COALESCE(s.idx_scan, 0), s.last_idx_scan, COALESCE(s.idx_tup_fetch, 0),
	COALESCE(s.n_tup_ins, 0), COALESCE(s.n_tup_upd, 0), COALESCE(s.n_tup_del, 0),
	COALESCE(s.n_tup_hot_upd, 0), COALESCE(s.n_tup_newpage_upd, 0),
	COALESCE(s.n_live_tup, 0), COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	s.last_vacuum, s.last_autovacuum, s.last_analyze, s.last_autoanalyze,
	COALESCE(s.vacuum_count, 0), COALESCE(s.autovacuum_count, 0), COALESCE(s.analyze_count, 0), COALESCE(s.autoanalyze_count, 0),
	COALESCE(0::double precision, 0),
	COALESCE(0::double precision, 0),
	COALESCE(0::double precision, 0),
	COALESCE(0::double precision, 0),
	COALESCE(io.heap_blks_read, 0), COALESCE(io.heap_blks_hit, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	COALESCE(io.toast_blks_read, 0), COALESCE(io.toast_blks_hit, 0),
	COALESCE(io.tidx_blks_read, 0), COALESCE(io.tidx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_tables s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_tables io ON io.relid = s.relid
WHERE true
-- PostgreSQL 18
SELECT s.relid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	COALESCE(s.seq_scan, 0), s.last_seq_scan, COALESCE(s.seq_tup_read, 0),
	COALESCE(s.idx_scan, 0), s.last_idx_scan, COALESCE(s.idx_tup_fetch, 0),
	COALESCE(s.n_tup_ins, 0), COALESCE(s.n_tup_upd, 0), COALESCE(s.n_tup_del, 0),
	COALESCE(s.n_tup_hot_upd, 0), COALESCE(s.n_tup_newpage_upd, 0),
	COALESCE(s.n_live_tup, 0), COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	s.last_vacuum, s.last_autovacuum, s.last_analyze, s.last_autoanalyze,
	COALESCE(s.vacuum_count, 0), COALESCE(s.autovacuum_count, 0), COALESCE(s.analyze_count, 0), COALESCE(s.autoanalyze_count, 0),
	COALESCE(s.total_vacuum_time, 0),
	COALESCE(s.total_autovacuum_time, 0),
	COALESCE(s.total_analyze_time, 0),
	COALESCE(s.total_autoanalyze_time, 0),
	COALESCE(io.heap_blks_read, 0), COALESCE(io.heap_blks_hit, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	COALESCE(io.toast_blks_read, 0), COALESCE(io.toast_blks_hit, 0),
	COALESCE(io.tidx_blks_read, 0), COALESCE(io.tidx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_tables s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_tables io ON io.relid = s.relid
WHERE true
-- PostgreSQL 19
SELECT s.relid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	COALESCE(s.seq_scan, 0), s.last_seq_scan, COALESCE(s.seq_tup_read, 0),
	COALESCE(s.idx_scan, 0), s.last_idx_scan, COALESCE(s.idx_tup_fetch, 0),
	COALESCE(s.n_tup_ins, 0), COALESCE(s.n_tup_upd, 0), COALESCE(s.n_tup_del, 0),
	COALESCE(s.n_tup_hot_upd, 0), COALESCE(s.n_tup_newpage_upd, 0),
	COALESCE(s.n_live_tup, 0), COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	s.last_vacuum, s.last_autovacuum, s.last_analyze, s.last_autoanalyze,
	COALESCE(s.vacuum_count, 0), COALESCE(s.autovacuum_count, 0), COALESCE(s.analyze_count, 0), COALESCE(s.autoanalyze_count, 0),
	COALESCE(s.total_vacuum_time, 0),
	COALESCE(s.total_autovacuum_time, 0),
	COALESCE(s.total_analyze_time, 0),
	COALESCE(s.total_autoanalyze_time, 0),
	COALESCE(io.heap_blks_read, 0), COALESCE(io.heap_blks_hit, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	COALESCE(io.toast_blks_read, 0), COALESCE(io.toast_blks_hit, 0),
	COALESCE(io.tidx_blks_read, 0), COALESCE(io.tidx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_tables s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_tables io ON io.relid = s.relid
WHERE true
