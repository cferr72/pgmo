-- PostgreSQL 15
SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	COALESCE(NULL::pg_catalog.text, ''),
	COALESCE(st.pid, 0), COALESCE(NULL::integer, 0),
	COALESCE(st.relid, 0), st.received_lsn::pg_catalog.text, st.latest_end_lsn::pg_catalog.text, st.latest_end_time,
	st.last_msg_send_time, st.last_msg_receipt_time, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_subscription st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname, st.pid NULLS FIRST
-- PostgreSQL 16
SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	COALESCE(NULL::pg_catalog.text, ''),
	COALESCE(st.pid, 0), COALESCE(st.leader_pid, 0),
	COALESCE(st.relid, 0), st.received_lsn::pg_catalog.text, st.latest_end_lsn::pg_catalog.text, st.latest_end_time,
	st.last_msg_send_time, st.last_msg_receipt_time, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_subscription st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname, st.pid NULLS FIRST
-- PostgreSQL 17
SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	COALESCE(st.worker_type, ''),
	COALESCE(st.pid, 0), COALESCE(st.leader_pid, 0),
	COALESCE(st.relid, 0), st.received_lsn::pg_catalog.text, st.latest_end_lsn::pg_catalog.text, st.latest_end_time,
	st.last_msg_send_time, st.last_msg_receipt_time, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_subscription st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname, st.pid NULLS FIRST
-- PostgreSQL 18
SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	COALESCE(st.worker_type, ''),
	COALESCE(st.pid, 0), COALESCE(st.leader_pid, 0),
	COALESCE(st.relid, 0), st.received_lsn::pg_catalog.text, st.latest_end_lsn::pg_catalog.text, st.latest_end_time,
	st.last_msg_send_time, st.last_msg_receipt_time, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_subscription st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname, st.pid NULLS FIRST
-- PostgreSQL 19
SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	COALESCE(st.worker_type, ''),
	COALESCE(st.pid, 0), COALESCE(st.leader_pid, 0),
	COALESCE(st.relid, 0), st.received_lsn::pg_catalog.text, st.latest_end_lsn::pg_catalog.text, st.latest_end_time,
	st.last_msg_send_time, st.last_msg_receipt_time, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_subscription st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname, st.pid NULLS FIRST
