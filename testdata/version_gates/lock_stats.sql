-- PostgreSQL 15

-- PostgreSQL 16

-- PostgreSQL 17

-- PostgreSQL 18

-- PostgreSQL 19
SELECT l.locktype, l.waits, l.wait_time, l.fastpath_exceeded,
	l.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_lock l
ORDER BY l.locktype
