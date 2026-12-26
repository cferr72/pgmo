package pgmo

// cumulative_stats.go is the cluster-wide half of PostgreSQL's cumulative
// statistics system: per-database counters (pg_stat_database), I/O by
// process kind, object and context (pg_stat_io, 16+), the background writer
// (pg_stat_bgwriter), the checkpointer (pg_stat_checkpointer, 17+; its
// counters were pg_stat_bgwriter's before), WAL generation (pg_stat_wal) and
// archiving (pg_stat_archiver). The per-database relation counters are
// relation_stats.go's; the progress of running commands is progress.go's.
// P6.2.
//
// What these are, and what they are not:
//
//   - Counters, not rates. Every count and time only grows from StatsReset
//     on (a reset, or a crash, sets it back), so a rate is the difference of
//     two reads over the time between them — SampledAt, the server's clock
//     at the statement — which is the caller's (pgMS internal/activity). A
//     counter smaller than the previous read's means a reset in between.
//   - Not exact to the moment. A backend flushes its counts to shared
//     memory when idle and at most once a second while busy
//     (PGSTAT_MIN_INTERVAL), so a busy session's work arrives late and in
//     steps; a read more often than every second or two shows the steps.
//   - Frozen inside a transaction. With stats_fetch_consistency at its
//     default (cache), the first read of an object's statistics in a
//     transaction is kept for the rest of it, so the same read repeated
//     under InTransaction answers the same values. Outside one — the
//     normal case — each read is its own transaction and is fresh.
//
// Times are the server's milliseconds as a time.Duration; they stay zero
// unless track_io_timing (I/O times) or track_wal_io_timing (WAL times) is
// on. Every view here is readable by any role, so nothing is hidden.
//
// The views differ across 15–18 (version_gate_inventory_test.go): a field
// a release lacks is zero there, and each says which release it needs.

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// msDuration is a server time in milliseconds (a double precision column)
// as a time.Duration.
func msDuration(ms float64) time.Duration {
	return time.Duration(ms * float64(time.Millisecond))
}

// DatabaseStats is one row of pg_stat_database: one database's counters
// since StatsReset, or (DatabaseOID 0, Database empty) the row for the
// shared catalogs, which has I/O and tuple counts but no sessions or
// transactions.
type DatabaseStats struct {
	DatabaseOID OID
	Database    string

	// Backends is the number of processes connected to the database now —
	// a gauge, the one field here that is not a counter.
	Backends int

	// XactCommit and XactRollback are the transactions committed and rolled
	// back.
	XactCommit, XactRollback int64

	// BlocksRead are the blocks read from outside shared buffers (the OS
	// cache or disk), BlocksHit those found in shared buffers: the cache
	// hit ratio is BlocksHit / (BlocksHit + BlocksRead).
	BlocksRead, BlocksHit int64

	// TuplesReturned are the rows sequential scans and index scans returned
	// (index entries, for an index scan), TuplesFetched the live rows index
	// scans fetched; TuplesInserted, TuplesUpdated and TuplesDeleted the rows
	// queries wrote.
	TuplesReturned, TuplesFetched                int64
	TuplesInserted, TuplesUpdated, TuplesDeleted int64

	// Conflicts are the queries a standby cancelled for conflicting with
	// recovery (0 on a primary); Deadlocks the deadlocks detected.
	Conflicts, Deadlocks int64

	// TempFiles and TempBytes are the temporary files queries wrote and
	// their size, whatever log_temp_files says.
	TempFiles, TempBytes int64

	// ChecksumFailures are the data page checksum failures found, and
	// ChecksumLastFailure when the last one was; zero both when data
	// checksums are off.
	ChecksumFailures    int64
	ChecksumLastFailure time.Time

	// BlockReadTime and BlockWriteTime are the time spent reading and
	// writing data file blocks (track_io_timing).
	BlockReadTime, BlockWriteTime time.Duration

	// SessionTime is the time sessions spent connected, ActiveTime the part
	// spent running statements, IdleInTransactionTime the part spent idle
	// inside a transaction. Zero for the shared row.
	SessionTime, ActiveTime, IdleInTransactionTime time.Duration

	// Sessions are the sessions established; SessionsAbandoned those that
	// ended because the client went away, SessionsFatal by a fatal error,
	// SessionsKilled by an operator (pg_terminate_backend, …).
	Sessions, SessionsAbandoned, SessionsFatal, SessionsKilled int64

	// ParallelWorkersToLaunch are the parallel workers queries planned to
	// launch, ParallelWorkersLaunched those they got. PostgreSQL 18; zero
	// before.
	ParallelWorkersToLaunch, ParallelWorkersLaunched int64

	// StatsReset is when these counters were last reset; zero for never.
	// SampledAt is the server's time of the read.
	StatsReset, SampledAt time.Time
}

// databaseStatsSelect is DatabaseStats' read on server num.
func databaseStatsSelect(num int) string {
	return `SELECT COALESCE(s.datid, 0), COALESCE(s.datname::pg_catalog.text, ''), COALESCE(s.numbackends, 0),
	COALESCE(s.xact_commit, 0), COALESCE(s.xact_rollback, 0), COALESCE(s.blks_read, 0), COALESCE(s.blks_hit, 0),
	COALESCE(s.tup_returned, 0), COALESCE(s.tup_fetched, 0),
	COALESCE(s.tup_inserted, 0), COALESCE(s.tup_updated, 0), COALESCE(s.tup_deleted, 0),
	COALESCE(s.conflicts, 0), COALESCE(s.deadlocks, 0), COALESCE(s.temp_files, 0), COALESCE(s.temp_bytes, 0),
	COALESCE(s.checksum_failures, 0), s.checksum_last_failure,
	COALESCE(s.blk_read_time, 0), COALESCE(s.blk_write_time, 0),
	COALESCE(s.session_time, 0), COALESCE(s.active_time, 0), COALESCE(s.idle_in_transaction_time, 0),
	COALESCE(s.sessions, 0), COALESCE(s.sessions_abandoned, 0), COALESCE(s.sessions_fatal, 0), COALESCE(s.sessions_killed, 0),
	COALESCE(` + colSince(num, PostgreSQL18, "s.parallel_workers_to_launch", "0::bigint") + `, 0),
	COALESCE(` + colSince(num, PostgreSQL18, "s.parallel_workers_launched", "0::bigint") + `, 0),
	s.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_database s
ORDER BY s.datid`
}

// DatabaseStats returns every database's counters, the shared catalogs' row
// (DatabaseOID 0) first and the rest in OID order. pg_stat_database is
// cluster-wide, so it lists every database whichever the Server is
// connected to.
func (s *Server) DatabaseStats(ctx context.Context) ([]*DatabaseStats, error) {
	return scanRows(ctx, s.on(ctx), "read database statistics", func(scan func(...any) error) (*DatabaseStats, error) {
		var (
			d                                          DatabaseStats
			lastFailure, reset, sampled                pgtype.Timestamptz
			readTime, writeTime, session, active, idle float64
		)
		if err := scan(&d.DatabaseOID, &d.Database, &d.Backends,
			&d.XactCommit, &d.XactRollback, &d.BlocksRead, &d.BlocksHit,
			&d.TuplesReturned, &d.TuplesFetched,
			&d.TuplesInserted, &d.TuplesUpdated, &d.TuplesDeleted,
			&d.Conflicts, &d.Deadlocks, &d.TempFiles, &d.TempBytes,
			&d.ChecksumFailures, &lastFailure,
			&readTime, &writeTime, &session, &active, &idle,
			&d.Sessions, &d.SessionsAbandoned, &d.SessionsFatal, &d.SessionsKilled,
			&d.ParallelWorkersToLaunch, &d.ParallelWorkersLaunched,
			&reset, &sampled); err != nil {
			return nil, err
		}
		d.ChecksumLastFailure, d.StatsReset, d.SampledAt = lastFailure.Time, reset.Time, sampled.Time
		d.BlockReadTime, d.BlockWriteTime = msDuration(readTime), msDuration(writeTime)
		d.SessionTime, d.ActiveTime, d.IdleInTransactionTime = msDuration(session), msDuration(active), msDuration(idle)
		return &d, nil
	}, databaseStatsSelect(int(s.version)))
}

// IOStats is one row of pg_stat_io (PostgreSQL 16 and later): the I/O one
// kind of process did on one kind of object in one context. A count is 0
// where the operation does not apply to the row — the view's NULL — as
// well as where none happened.
type IOStats struct {
	// BackendType is the kind of process ("client backend", "checkpointer",
	// "autovacuum worker", …), Object what the I/O was on ("relation",
	// "temp relation"; "wal" from 18), Context the buffer strategy
	// ("normal", "vacuum", "bulkread", "bulkwrite"; "init" for WAL from 18).
	BackendType, Object, Context string

	// Reads, Writes and Extends are the read, write and relation-extend
	// operations; ReadBytes, WriteBytes and ExtendBytes their sizes. 18
	// counts the bytes, and one operation may cover several blocks (read
	// combining, io_combine_limit) or a WAL write of any size; on 16 and 17,
	// where every operation of a row has the same size (op_bytes, the block
	// size), they are the count times it.
	Reads, ReadBytes, Writes, WriteBytes, Extends, ExtendBytes int64

	// Writebacks are the requests to the kernel to write data out, Fsyncs
	// the fsync calls the process made itself.
	Writebacks, Fsyncs int64

	// Hits are the blocks found in shared buffers; Evictions the buffers
	// evicted to make room, Reuses the ring buffers reused (a bulk
	// strategy's).
	Hits, Evictions, Reuses int64

	// The operations' times (track_io_timing; track_wal_io_timing for WAL).
	ReadTime, WriteTime, WritebackTime, ExtendTime, FsyncTime time.Duration

	// StatsReset is when this row was last reset (pg_stat_reset_shared('io')
	// resets them all); SampledAt is the server's time of the read.
	StatsReset, SampledAt time.Time
}

// ioStatsSelect is IOStats' read on server num, "" before 16, which has no
// pg_stat_io.
func ioStatsSelect(num int) string {
	if !hasColumnSince(num, PostgreSQL16) {
		return ""
	}
	return `SELECT i.backend_type, i.object, i.context,
	COALESCE(i.reads, 0), COALESCE((` + colSince(num, PostgreSQL18, "i.read_bytes", "i.reads * i.op_bytes") + `)::bigint, 0),
	COALESCE(i.writes, 0), COALESCE((` + colSince(num, PostgreSQL18, "i.write_bytes", "i.writes * i.op_bytes") + `)::bigint, 0),
	COALESCE(i.extends, 0), COALESCE((` + colSince(num, PostgreSQL18, "i.extend_bytes", "i.extends * i.op_bytes") + `)::bigint, 0),
	COALESCE(i.writebacks, 0), COALESCE(i.fsyncs, 0),
	COALESCE(i.hits, 0), COALESCE(i.evictions, 0), COALESCE(i.reuses, 0),
	COALESCE(i.read_time, 0), COALESCE(i.write_time, 0), COALESCE(i.writeback_time, 0),
	COALESCE(i.extend_time, 0), COALESCE(i.fsync_time, 0),
	i.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_io i
ORDER BY i.backend_type, i.object, i.context`
}

// IOStats returns pg_stat_io, ordered by process kind, object and context.
// PostgreSQL 15 has no such view: it is refused there with
// ErrUnsupportedVersion before anything is sent, and the relation-level
// pg_statio_* counters (Database.TableStats, IndexStats, SequenceStats) are
// what that release has.
func (s *Server) IOStats(ctx context.Context) ([]*IOStats, error) {
	sql := ioStatsSelect(int(s.version))
	if sql == "" {
		return nil, refusalf(ErrUnsupportedVersion, "pgmo: read I/O statistics: pg_stat_io needs %s or later; the server is %s", PostgreSQL16, s.version)
	}
	return scanRows(ctx, s.on(ctx), "read I/O statistics", func(scan func(...any) error) (*IOStats, error) {
		var (
			io                                    IOStats
			read, write, writeback, extend, fsync float64
			reset, sampled                        pgtype.Timestamptz
		)
		if err := scan(&io.BackendType, &io.Object, &io.Context,
			&io.Reads, &io.ReadBytes, &io.Writes, &io.WriteBytes, &io.Extends, &io.ExtendBytes,
			&io.Writebacks, &io.Fsyncs, &io.Hits, &io.Evictions, &io.Reuses,
			&read, &write, &writeback, &extend, &fsync,
			&reset, &sampled); err != nil {
			return nil, err
		}
		io.ReadTime, io.WriteTime, io.WritebackTime = msDuration(read), msDuration(write), msDuration(writeback)
		io.ExtendTime, io.FsyncTime = msDuration(extend), msDuration(fsync)
		io.StatsReset, io.SampledAt = reset.Time, sampled.Time
		return &io, nil
	}, sql)
}

// LockStats is one row of pg_stat_lock (PostgreSQL 19 and later): the waits
// for one type of heavyweight lock, in every database.
type LockStats struct {
	// LockType is Lock.Type's: "relation", "extend", "tuple",
	// "transactionid", "advisory", ….
	LockType string

	// Waits are the locks taken after waiting longer than deadlock_timeout,
	// WaitTime those waits' time: neither a shorter wait nor one given up is
	// counted.
	Waits    int64
	WaitTime time.Duration

	// FastPathExceeded are the locks that could not be taken by the fast
	// path for want of a slot (max_locks_per_transaction).
	FastPathExceeded int64

	// StatsReset is when this row was last reset; SampledAt is the server's
	// time of the read.
	StatsReset, SampledAt time.Time
}

// lockStatsSelect is LockStats' read on server num, "" before 19, which has
// no pg_stat_lock.
func lockStatsSelect(num int) string {
	if !hasColumnSince(num, PostgreSQL19) {
		return ""
	}
	return `SELECT l.locktype, l.waits, l.wait_time, l.fastpath_exceeded,
	l.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_lock l
ORDER BY l.locktype`
}

// LockStats returns pg_stat_lock, by lock type. A server before 19 has no such
// view: it is refused there with ErrUnsupportedVersion before anything is
// sent. Any role may read it.
func (s *Server) LockStats(ctx context.Context) ([]*LockStats, error) {
	sql := lockStatsSelect(int(s.version))
	if sql == "" {
		return nil, refusalf(ErrUnsupportedVersion, "pgmo: read lock statistics: pg_stat_lock needs %s or later; the server is %s", PostgreSQL19, s.version)
	}
	return scanRows(ctx, s.on(ctx), "read lock statistics", func(scan func(...any) error) (*LockStats, error) {
		var (
			l              LockStats
			wait           float64
			reset, sampled pgtype.Timestamptz
		)
		if err := scan(&l.LockType, &l.Waits, &wait, &l.FastPathExceeded, &reset, &sampled); err != nil {
			return nil, err
		}
		l.WaitTime, l.StatsReset, l.SampledAt = msDuration(wait), reset.Time, sampled.Time
		return &l, nil
	}, sql)
}

// BgWriterStats is pg_stat_bgwriter: the background writer's work. The
// checkpoint counters that view held before 17 are CheckpointerStats', on
// every release.
type BgWriterStats struct {
	// BuffersClean are the buffers the background writer wrote;
	// MaxWrittenClean the times it stopped a round for having written
	// bgwriter_lru_maxpages; BuffersAlloc the buffers allocated, by anyone.
	BuffersClean, MaxWrittenClean, BuffersAlloc int64

	// BuffersBackend are the buffers backends wrote themselves, and
	// BuffersBackendFsync the fsync calls they had to make themselves.
	// Before 17 only; zero from 17, where pg_stat_io (IOStats) has them.
	BuffersBackend, BuffersBackendFsync int64

	// StatsReset is when these counters were last reset; SampledAt is the
	// server's time of the read.
	StatsReset, SampledAt time.Time
}

// bgWriterStatsSelect is BgWriterStats' read on server num.
func bgWriterStatsSelect(num int) string {
	return `SELECT b.buffers_clean, b.maxwritten_clean, b.buffers_alloc,
	` + colUntil(num, PostgreSQL17, "b.buffers_backend", "0::bigint") + `,
	` + colUntil(num, PostgreSQL17, "b.buffers_backend_fsync", "0::bigint") + `,
	b.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_bgwriter b`
}

// BgWriterStats reads pg_stat_bgwriter.
func (s *Server) BgWriterStats(ctx context.Context) (*BgWriterStats, error) {
	var (
		b              BgWriterStats
		reset, sampled pgtype.Timestamptz
	)
	err := queryRowScan(ctx, s.on(ctx), bgWriterStatsSelect(int(s.version)), nil,
		&b.BuffersClean, &b.MaxWrittenClean, &b.BuffersAlloc, &b.BuffersBackend, &b.BuffersBackendFsync,
		&reset, &sampled)
	if err != nil {
		return nil, wrapRead("read background writer statistics", err)
	}
	b.StatsReset, b.SampledAt = reset.Time, sampled.Time
	return &b, nil
}

// CheckpointerStats is the checkpointer's work: pg_stat_checkpointer from
// 17, and before it the checkpoint counters of pg_stat_bgwriter, which 17
// moved there (renamed). The fields mean the same on every release.
type CheckpointerStats struct {
	// Timed are the checkpoints due to checkpoint_timeout, Requested those
	// requested (by max_wal_size, CHECKPOINT, a backup, …) — both counted
	// whether or not the checkpoint was then skipped for having nothing to
	// do — and Done those performed. Done is 18's; zero before.
	Timed, Requested, Done int64

	// RestartpointsTimed, RestartpointsRequested and RestartpointsDone are
	// a standby's restartpoints, the same way. 17 and later; zero before.
	RestartpointsTimed, RestartpointsRequested, RestartpointsDone int64

	// WriteTime is the time spent writing files during checkpoints and
	// restartpoints, SyncTime the time spent syncing them to disk.
	WriteTime, SyncTime time.Duration

	// BuffersWritten are the shared buffers written by checkpoints and
	// restartpoints; SLRUWritten the SLRU buffers (18; zero before).
	BuffersWritten, SLRUWritten int64

	// StatsReset is when these counters were last reset — before 17, when
	// pg_stat_bgwriter's were; SampledAt is the server's time of the read.
	StatsReset, SampledAt time.Time
}

// checkpointerStatsSelect is CheckpointerStats' read on server num: 17's
// view, or pg_stat_bgwriter's columns before it.
func checkpointerStatsSelect(num int) string {
	if !hasColumnSince(num, PostgreSQL17) {
		return `SELECT b.checkpoints_timed, b.checkpoints_req, 0::bigint,
	0::bigint, 0::bigint, 0::bigint,
	b.checkpoint_write_time, b.checkpoint_sync_time, b.buffers_checkpoint, 0::bigint,
	b.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_bgwriter b`
	}
	return `SELECT c.num_timed, c.num_requested, ` + colSince(num, PostgreSQL18, "c.num_done", "0::bigint") + `,
	c.restartpoints_timed, c.restartpoints_req, c.restartpoints_done,
	c.write_time, c.sync_time, c.buffers_written, ` + colSince(num, PostgreSQL18, "c.slru_written", "0::bigint") + `,
	c.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_checkpointer c`
}

// CheckpointerStats reads the checkpointer's counters.
func (s *Server) CheckpointerStats(ctx context.Context) (*CheckpointerStats, error) {
	var (
		c                   CheckpointerStats
		writeTime, syncTime float64
		reset, sampled      pgtype.Timestamptz
	)
	err := queryRowScan(ctx, s.on(ctx), checkpointerStatsSelect(int(s.version)), nil,
		&c.Timed, &c.Requested, &c.Done,
		&c.RestartpointsTimed, &c.RestartpointsRequested, &c.RestartpointsDone,
		&writeTime, &syncTime, &c.BuffersWritten, &c.SLRUWritten,
		&reset, &sampled)
	if err != nil {
		return nil, wrapRead("read checkpointer statistics", err)
	}
	c.WriteTime, c.SyncTime = msDuration(writeTime), msDuration(syncTime)
	c.StatsReset, c.SampledAt = reset.Time, sampled.Time
	return &c, nil
}

// WALStats is pg_stat_wal: the write-ahead log generated.
type WALStats struct {
	// Records are the WAL records generated, FullPageImages the full-page
	// images among them, Bytes their size.
	Records, FullPageImages, Bytes int64

	// BuffersFull are the times WAL was written to disk because the WAL
	// buffers were full.
	BuffersFull int64

	// Writes and Syncs are the WAL write and sync requests, WriteTime and
	// SyncTime their time (track_wal_io_timing). Before 18 only; zero from
	// 18, where pg_stat_io (IOStats, object "wal") counts them.
	Writes, Syncs       int64
	WriteTime, SyncTime time.Duration

	// StatsReset is when these counters were last reset; SampledAt is the
	// server's time of the read.
	StatsReset, SampledAt time.Time
}

// walStatsSelect is WALStats' read on server num. wal_bytes is numeric.
func walStatsSelect(num int) string {
	return `SELECT w.wal_records, w.wal_fpi, w.wal_bytes::bigint, w.wal_buffers_full,
	` + colUntil(num, PostgreSQL18, "w.wal_write", "0::bigint") + `, ` + colUntil(num, PostgreSQL18, "w.wal_sync", "0::bigint") + `,
	` + colUntil(num, PostgreSQL18, "w.wal_write_time", "0::double precision") + `, ` + colUntil(num, PostgreSQL18, "w.wal_sync_time", "0::double precision") + `,
	w.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_wal w`
}

// WALStats reads pg_stat_wal.
func (s *Server) WALStats(ctx context.Context) (*WALStats, error) {
	var (
		w                   WALStats
		writeTime, syncTime float64
		reset, sampled      pgtype.Timestamptz
	)
	err := queryRowScan(ctx, s.on(ctx), walStatsSelect(int(s.version)), nil,
		&w.Records, &w.FullPageImages, &w.Bytes, &w.BuffersFull,
		&w.Writes, &w.Syncs, &writeTime, &syncTime,
		&reset, &sampled)
	if err != nil {
		return nil, wrapRead("read WAL statistics", err)
	}
	w.WriteTime, w.SyncTime = msDuration(writeTime), msDuration(syncTime)
	w.StatsReset, w.SampledAt = reset.Time, sampled.Time
	return &w, nil
}

// ArchiverStats is pg_stat_archiver: WAL archiving's successes and
// failures. With archive_mode off every field but SampledAt stays zero.
type ArchiverStats struct {
	// ArchivedCount are the WAL files archived; LastArchivedWAL and
	// LastArchivedTime the last one and when.
	ArchivedCount    int64
	LastArchivedWAL  string
	LastArchivedTime time.Time

	// FailedCount are the failed attempts; LastFailedWAL and
	// LastFailedTime the last one and when.
	FailedCount    int64
	LastFailedWAL  string
	LastFailedTime time.Time

	// StatsReset is when these counters were last reset; SampledAt is the
	// server's time of the read.
	StatsReset, SampledAt time.Time
}

// archiverStatsQuery is ArchiverStats' read.
const archiverStatsQuery = `SELECT a.archived_count, COALESCE(a.last_archived_wal, ''), a.last_archived_time,
	a.failed_count, COALESCE(a.last_failed_wal, ''), a.last_failed_time,
	a.stats_reset, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_archiver a`

// ArchiverStats reads pg_stat_archiver.
func (s *Server) ArchiverStats(ctx context.Context) (*ArchiverStats, error) {
	var (
		a                                ArchiverStats
		archived, failed, reset, sampled pgtype.Timestamptz
	)
	err := queryRowScan(ctx, s.on(ctx), archiverStatsQuery, nil,
		&a.ArchivedCount, &a.LastArchivedWAL, &archived,
		&a.FailedCount, &a.LastFailedWAL, &failed,
		&reset, &sampled)
	if err != nil {
		return nil, wrapRead("read archiver statistics", err)
	}
	a.LastArchivedTime, a.LastFailedTime = archived.Time, failed.Time
	a.StatsReset, a.SampledAt = reset.Time, sampled.Time
	return &a, nil
}
