-- PostgreSQL 15
SELECT b.checkpoints_timed, b.checkpoints_req, 0::bigint,
	0::bigint, 0::bigint, 0::bigint,
	b.checkpoint_write_time, b.checkpoint_sync_time, b.buffers_checkpoint, 0::bigint,
	b.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_bgwriter b
-- PostgreSQL 16
SELECT b.checkpoints_timed, b.checkpoints_req, 0::bigint,
	0::bigint, 0::bigint, 0::bigint,
	b.checkpoint_write_time, b.checkpoint_sync_time, b.buffers_checkpoint, 0::bigint,
	b.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_bgwriter b
-- PostgreSQL 17
SELECT c.num_timed, c.num_requested, 0::bigint,
	c.restartpoints_timed, c.restartpoints_req, c.restartpoints_done,
	c.write_time, c.sync_time, c.buffers_written, 0::bigint,
	c.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_checkpointer c
-- PostgreSQL 18
SELECT c.num_timed, c.num_requested, c.num_done,
	c.restartpoints_timed, c.restartpoints_req, c.restartpoints_done,
	c.write_time, c.sync_time, c.buffers_written, c.slru_written,
	c.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_checkpointer c
-- PostgreSQL 19
SELECT c.num_timed, c.num_requested, c.num_done,
	c.restartpoints_timed, c.restartpoints_req, c.restartpoints_done,
	c.write_time, c.sync_time, c.buffers_written, c.slru_written,
	c.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_checkpointer c
