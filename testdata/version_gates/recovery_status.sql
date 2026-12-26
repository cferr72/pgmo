-- PostgreSQL 15
SELECT r.rec, r.cur,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_insert_lsn()::pg_catalog.text END,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_flush_lsn()::pg_catalog.text END,
	pg_catalog.pg_last_wal_receive_lsn()::pg_catalog.text, pg_catalog.pg_last_wal_replay_lsn()::pg_catalog.text,
	pg_catalog.pg_last_xact_replay_timestamp(),
	CASE WHEN r.rec THEN pg_catalog.pg_get_wal_replay_pause_state() ELSE '' END,
	COALESCE(false, false),
	NULL::pg_catalog.pg_lsn::pg_catalog.text,
	COALESCE(0, 0),
	NULL::pg_catalog.pg_lsn::pg_catalog.text,
	COALESCE(0, 0),
	NULL::pg_catalog.timestamptz,
	pg_catalog.statement_timestamp()
FROM (SELECT pg_catalog.pg_is_in_recovery() AS rec, (CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text AS cur) r
-- PostgreSQL 16
SELECT r.rec, r.cur,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_insert_lsn()::pg_catalog.text END,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_flush_lsn()::pg_catalog.text END,
	pg_catalog.pg_last_wal_receive_lsn()::pg_catalog.text, pg_catalog.pg_last_wal_replay_lsn()::pg_catalog.text,
	pg_catalog.pg_last_xact_replay_timestamp(),
	CASE WHEN r.rec THEN pg_catalog.pg_get_wal_replay_pause_state() ELSE '' END,
	COALESCE(false, false),
	NULL::pg_catalog.pg_lsn::pg_catalog.text,
	COALESCE(0, 0),
	NULL::pg_catalog.pg_lsn::pg_catalog.text,
	COALESCE(0, 0),
	NULL::pg_catalog.timestamptz,
	pg_catalog.statement_timestamp()
FROM (SELECT pg_catalog.pg_is_in_recovery() AS rec, (CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text AS cur) r
-- PostgreSQL 17
SELECT r.rec, r.cur,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_insert_lsn()::pg_catalog.text END,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_flush_lsn()::pg_catalog.text END,
	pg_catalog.pg_last_wal_receive_lsn()::pg_catalog.text, pg_catalog.pg_last_wal_replay_lsn()::pg_catalog.text,
	pg_catalog.pg_last_xact_replay_timestamp(),
	CASE WHEN r.rec THEN pg_catalog.pg_get_wal_replay_pause_state() ELSE '' END,
	COALESCE(false, false),
	NULL::pg_catalog.pg_lsn::pg_catalog.text,
	COALESCE(0, 0),
	NULL::pg_catalog.pg_lsn::pg_catalog.text,
	COALESCE(0, 0),
	NULL::pg_catalog.timestamptz,
	pg_catalog.statement_timestamp()
FROM (SELECT pg_catalog.pg_is_in_recovery() AS rec, (CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text AS cur) r
-- PostgreSQL 18
SELECT r.rec, r.cur,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_insert_lsn()::pg_catalog.text END,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_flush_lsn()::pg_catalog.text END,
	pg_catalog.pg_last_wal_receive_lsn()::pg_catalog.text, pg_catalog.pg_last_wal_replay_lsn()::pg_catalog.text,
	pg_catalog.pg_last_xact_replay_timestamp(),
	CASE WHEN r.rec THEN pg_catalog.pg_get_wal_replay_pause_state() ELSE '' END,
	COALESCE(false, false),
	NULL::pg_catalog.pg_lsn::pg_catalog.text,
	COALESCE(0, 0),
	NULL::pg_catalog.pg_lsn::pg_catalog.text,
	COALESCE(0, 0),
	NULL::pg_catalog.timestamptz,
	pg_catalog.statement_timestamp()
FROM (SELECT pg_catalog.pg_is_in_recovery() AS rec, (CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text AS cur) r
-- PostgreSQL 19
SELECT r.rec, r.cur,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_insert_lsn()::pg_catalog.text END,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_flush_lsn()::pg_catalog.text END,
	pg_catalog.pg_last_wal_receive_lsn()::pg_catalog.text, pg_catalog.pg_last_wal_replay_lsn()::pg_catalog.text,
	pg_catalog.pg_last_xact_replay_timestamp(),
	CASE WHEN r.rec THEN pg_catalog.pg_get_wal_replay_pause_state() ELSE '' END,
	COALESCE(v.promote_triggered, false),
	v.last_replayed_read_lsn::pg_catalog.text,
	COALESCE(v.last_replayed_tli, 0),
	v.replay_end_lsn::pg_catalog.text,
	COALESCE(v.replay_end_tli, 0),
	v.current_chunk_start_time,
	pg_catalog.statement_timestamp()
FROM (SELECT pg_catalog.pg_is_in_recovery() AS rec, (CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text AS cur) r
LEFT JOIN pg_catalog.pg_stat_recovery v ON true
