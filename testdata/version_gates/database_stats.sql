-- PostgreSQL 15
SELECT COALESCE(s.datid, 0), COALESCE(s.datname::pg_catalog.text, ''), COALESCE(s.numbackends, 0),
	COALESCE(s.xact_commit, 0), COALESCE(s.xact_rollback, 0), COALESCE(s.blks_read, 0), COALESCE(s.blks_hit, 0),
	COALESCE(s.tup_returned, 0), COALESCE(s.tup_fetched, 0),
	COALESCE(s.tup_inserted, 0), COALESCE(s.tup_updated, 0), COALESCE(s.tup_deleted, 0),
	COALESCE(s.conflicts, 0), COALESCE(s.deadlocks, 0), COALESCE(s.temp_files, 0), COALESCE(s.temp_bytes, 0),
	COALESCE(s.checksum_failures, 0), s.checksum_last_failure,
	COALESCE(s.blk_read_time, 0), COALESCE(s.blk_write_time, 0),
	COALESCE(s.session_time, 0), COALESCE(s.active_time, 0), COALESCE(s.idle_in_transaction_time, 0),
	COALESCE(s.sessions, 0), COALESCE(s.sessions_abandoned, 0), COALESCE(s.sessions_fatal, 0), COALESCE(s.sessions_killed, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::bigint, 0),
	s.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_database s
ORDER BY s.datid
-- PostgreSQL 16
SELECT COALESCE(s.datid, 0), COALESCE(s.datname::pg_catalog.text, ''), COALESCE(s.numbackends, 0),
	COALESCE(s.xact_commit, 0), COALESCE(s.xact_rollback, 0), COALESCE(s.blks_read, 0), COALESCE(s.blks_hit, 0),
	COALESCE(s.tup_returned, 0), COALESCE(s.tup_fetched, 0),
	COALESCE(s.tup_inserted, 0), COALESCE(s.tup_updated, 0), COALESCE(s.tup_deleted, 0),
	COALESCE(s.conflicts, 0), COALESCE(s.deadlocks, 0), COALESCE(s.temp_files, 0), COALESCE(s.temp_bytes, 0),
	COALESCE(s.checksum_failures, 0), s.checksum_last_failure,
	COALESCE(s.blk_read_time, 0), COALESCE(s.blk_write_time, 0),
	COALESCE(s.session_time, 0), COALESCE(s.active_time, 0), COALESCE(s.idle_in_transaction_time, 0),
	COALESCE(s.sessions, 0), COALESCE(s.sessions_abandoned, 0), COALESCE(s.sessions_fatal, 0), COALESCE(s.sessions_killed, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::bigint, 0),
	s.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_database s
ORDER BY s.datid
-- PostgreSQL 17
SELECT COALESCE(s.datid, 0), COALESCE(s.datname::pg_catalog.text, ''), COALESCE(s.numbackends, 0),
	COALESCE(s.xact_commit, 0), COALESCE(s.xact_rollback, 0), COALESCE(s.blks_read, 0), COALESCE(s.blks_hit, 0),
	COALESCE(s.tup_returned, 0), COALESCE(s.tup_fetched, 0),
	COALESCE(s.tup_inserted, 0), COALESCE(s.tup_updated, 0), COALESCE(s.tup_deleted, 0),
	COALESCE(s.conflicts, 0), COALESCE(s.deadlocks, 0), COALESCE(s.temp_files, 0), COALESCE(s.temp_bytes, 0),
	COALESCE(s.checksum_failures, 0), s.checksum_last_failure,
	COALESCE(s.blk_read_time, 0), COALESCE(s.blk_write_time, 0),
	COALESCE(s.session_time, 0), COALESCE(s.active_time, 0), COALESCE(s.idle_in_transaction_time, 0),
	COALESCE(s.sessions, 0), COALESCE(s.sessions_abandoned, 0), COALESCE(s.sessions_fatal, 0), COALESCE(s.sessions_killed, 0),
	COALESCE(0::bigint, 0),
	COALESCE(0::bigint, 0),
	s.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_database s
ORDER BY s.datid
-- PostgreSQL 18
SELECT COALESCE(s.datid, 0), COALESCE(s.datname::pg_catalog.text, ''), COALESCE(s.numbackends, 0),
	COALESCE(s.xact_commit, 0), COALESCE(s.xact_rollback, 0), COALESCE(s.blks_read, 0), COALESCE(s.blks_hit, 0),
	COALESCE(s.tup_returned, 0), COALESCE(s.tup_fetched, 0),
	COALESCE(s.tup_inserted, 0), COALESCE(s.tup_updated, 0), COALESCE(s.tup_deleted, 0),
	COALESCE(s.conflicts, 0), COALESCE(s.deadlocks, 0), COALESCE(s.temp_files, 0), COALESCE(s.temp_bytes, 0),
	COALESCE(s.checksum_failures, 0), s.checksum_last_failure,
	COALESCE(s.blk_read_time, 0), COALESCE(s.blk_write_time, 0),
	COALESCE(s.session_time, 0), COALESCE(s.active_time, 0), COALESCE(s.idle_in_transaction_time, 0),
	COALESCE(s.sessions, 0), COALESCE(s.sessions_abandoned, 0), COALESCE(s.sessions_fatal, 0), COALESCE(s.sessions_killed, 0),
	COALESCE(s.parallel_workers_to_launch, 0),
	COALESCE(s.parallel_workers_launched, 0),
	s.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_database s
ORDER BY s.datid
-- PostgreSQL 19
SELECT COALESCE(s.datid, 0), COALESCE(s.datname::pg_catalog.text, ''), COALESCE(s.numbackends, 0),
	COALESCE(s.xact_commit, 0), COALESCE(s.xact_rollback, 0), COALESCE(s.blks_read, 0), COALESCE(s.blks_hit, 0),
	COALESCE(s.tup_returned, 0), COALESCE(s.tup_fetched, 0),
	COALESCE(s.tup_inserted, 0), COALESCE(s.tup_updated, 0), COALESCE(s.tup_deleted, 0),
	COALESCE(s.conflicts, 0), COALESCE(s.deadlocks, 0), COALESCE(s.temp_files, 0), COALESCE(s.temp_bytes, 0),
	COALESCE(s.checksum_failures, 0), s.checksum_last_failure,
	COALESCE(s.blk_read_time, 0), COALESCE(s.blk_write_time, 0),
	COALESCE(s.session_time, 0), COALESCE(s.active_time, 0), COALESCE(s.idle_in_transaction_time, 0),
	COALESCE(s.sessions, 0), COALESCE(s.sessions_abandoned, 0), COALESCE(s.sessions_fatal, 0), COALESCE(s.sessions_killed, 0),
	COALESCE(s.parallel_workers_to_launch, 0),
	COALESCE(s.parallel_workers_launched, 0),
	s.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_database s
ORDER BY s.datid
