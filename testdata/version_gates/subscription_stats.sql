-- PostgreSQL 15
SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	st.apply_error_count, st.sync_error_count,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	st.stats_reset
FROM pg_catalog.pg_stat_subscription_stats st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname
-- PostgreSQL 16
SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	st.apply_error_count, st.sync_error_count,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	st.stats_reset
FROM pg_catalog.pg_stat_subscription_stats st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname
-- PostgreSQL 17
SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	st.apply_error_count, st.sync_error_count,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	0::bigint,
	st.stats_reset
FROM pg_catalog.pg_stat_subscription_stats st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname
-- PostgreSQL 18
SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	st.apply_error_count, st.sync_error_count,
	st.confl_insert_exists,
	st.confl_update_origin_differs,
	st.confl_update_exists,
	st.confl_update_missing,
	st.confl_delete_origin_differs,
	st.confl_delete_missing,
	st.confl_multiple_unique_conflicts,
	st.stats_reset
FROM pg_catalog.pg_stat_subscription_stats st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname
