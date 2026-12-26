-- PostgreSQL 15
SELECT r.slot_name::pg_catalog.text, r.slot_type, COALESCE(r.plugin::pg_catalog.text, ''),
	COALESCE(r.datoid, 0), COALESCE(r.database::pg_catalog.text, ''), r.temporary, r.active, COALESCE(r.active_pid, 0),
	COALESCE(r.xmin::pg_catalog.text::bigint, 0), COALESCE(r.catalog_xmin::pg_catalog.text::bigint, 0),
	r.restart_lsn::pg_catalog.text, r.confirmed_flush_lsn::pg_catalog.text,
	COALESCE(r.wal_status, ''), r.safe_wal_size, r.two_phase,
	(NULL::pg_catalog.pg_lsn)::pg_catalog.text,
	NULL::timestamp with time zone,
	COALESCE(false, false),
	COALESCE(NULL::pg_catalog.text, ''),
	false, false,
	(CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_replication_slots r
WHERE 
-- PostgreSQL 16
SELECT r.slot_name::pg_catalog.text, r.slot_type, COALESCE(r.plugin::pg_catalog.text, ''),
	COALESCE(r.datoid, 0), COALESCE(r.database::pg_catalog.text, ''), r.temporary, r.active, COALESCE(r.active_pid, 0),
	COALESCE(r.xmin::pg_catalog.text::bigint, 0), COALESCE(r.catalog_xmin::pg_catalog.text::bigint, 0),
	r.restart_lsn::pg_catalog.text, r.confirmed_flush_lsn::pg_catalog.text,
	COALESCE(r.wal_status, ''), r.safe_wal_size, r.two_phase,
	(NULL::pg_catalog.pg_lsn)::pg_catalog.text,
	NULL::timestamp with time zone,
	COALESCE(r.conflicting, false),
	COALESCE(NULL::pg_catalog.text, ''),
	false, false,
	(CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_replication_slots r
WHERE 
-- PostgreSQL 17
SELECT r.slot_name::pg_catalog.text, r.slot_type, COALESCE(r.plugin::pg_catalog.text, ''),
	COALESCE(r.datoid, 0), COALESCE(r.database::pg_catalog.text, ''), r.temporary, r.active, COALESCE(r.active_pid, 0),
	COALESCE(r.xmin::pg_catalog.text::bigint, 0), COALESCE(r.catalog_xmin::pg_catalog.text::bigint, 0),
	r.restart_lsn::pg_catalog.text, r.confirmed_flush_lsn::pg_catalog.text,
	COALESCE(r.wal_status, ''), r.safe_wal_size, r.two_phase,
	(NULL::pg_catalog.pg_lsn)::pg_catalog.text,
	r.inactive_since,
	COALESCE(r.conflicting, false),
	COALESCE(r.invalidation_reason, ''),
	r.failover, r.synced,
	(CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_replication_slots r
WHERE 
-- PostgreSQL 18
SELECT r.slot_name::pg_catalog.text, r.slot_type, COALESCE(r.plugin::pg_catalog.text, ''),
	COALESCE(r.datoid, 0), COALESCE(r.database::pg_catalog.text, ''), r.temporary, r.active, COALESCE(r.active_pid, 0),
	COALESCE(r.xmin::pg_catalog.text::bigint, 0), COALESCE(r.catalog_xmin::pg_catalog.text::bigint, 0),
	r.restart_lsn::pg_catalog.text, r.confirmed_flush_lsn::pg_catalog.text,
	COALESCE(r.wal_status, ''), r.safe_wal_size, r.two_phase,
	(r.two_phase_at)::pg_catalog.text,
	r.inactive_since,
	COALESCE(r.conflicting, false),
	COALESCE(r.invalidation_reason, ''),
	r.failover, r.synced,
	(CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_replication_slots r
WHERE 
-- PostgreSQL 19
SELECT r.slot_name::pg_catalog.text, r.slot_type, COALESCE(r.plugin::pg_catalog.text, ''),
	COALESCE(r.datoid, 0), COALESCE(r.database::pg_catalog.text, ''), r.temporary, r.active, COALESCE(r.active_pid, 0),
	COALESCE(r.xmin::pg_catalog.text::bigint, 0), COALESCE(r.catalog_xmin::pg_catalog.text::bigint, 0),
	r.restart_lsn::pg_catalog.text, r.confirmed_flush_lsn::pg_catalog.text,
	COALESCE(r.wal_status, ''), r.safe_wal_size, r.two_phase,
	(r.two_phase_at)::pg_catalog.text,
	r.inactive_since,
	COALESCE(r.conflicting, false),
	COALESCE(r.invalidation_reason, ''),
	r.failover, r.synced,
	(CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_replication_slots r
WHERE 
