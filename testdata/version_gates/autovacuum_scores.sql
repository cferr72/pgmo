-- PostgreSQL 15

-- PostgreSQL 16

-- PostgreSQL 17

-- PostgreSQL 18

-- PostgreSQL 19
SELECT s.relid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	s.score, s.xid_score, s.mxid_score, s.vacuum_score, s.vacuum_insert_score, s.analyze_score,
	s.do_vacuum, s.do_analyze, s.for_wraparound, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_autovacuum_scores s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE true
