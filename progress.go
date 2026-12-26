package pgmo

// progress.go is the progress of the long commands running now, from the
// pg_stat_progress_* views: VACUUM (and autovacuum), ANALYZE, CREATE INDEX
// and REINDEX, CLUSTER and VACUUM FULL, COPY, and base backups
// (Server.Progress, Database.Progress). P6.2.
//
// The views are cluster-wide — every database's commands are listed — but
// a relation is named only from the catalog of the database the read runs
// in, as Locks names them: Database.Progress of the command's database
// names its relation, and any database names a shared catalog's.
//
// What a role may see of another role's command is what it may see of its
// session (Session): without the privileges of that role or of
// pg_read_all_stats the server withholds everything but the PID and
// database. DetailsHidden is then set and the rest is zero.
//
// The six views are six statements, so a Progress is not one snapshot: a
// command may finish between them, or (CLUSTER rebuilding an index) show
// in two. Inside a transaction the server keeps the process table it first
// read for the rest of it (as pg_stat_activity), so a polling caller reads
// outside one.

import (
	"context"
	"fmt"
	"time"
)

// Progress is every command reporting progress now, by kind. A kind with
// none running is an empty slice.
type Progress struct {
	Vacuum      []*VacuumProgress
	Analyze     []*AnalyzeProgress
	CreateIndex []*CreateIndexProgress
	Cluster     []*ClusterProgress
	Copy        []*CopyProgress
	BaseBackup  []*BaseBackupProgress
}

// ProgressTarget is what every progress row but a base backup's has: the
// process, its database and the relation the command works on.
type ProgressTarget struct {
	// PID is the process running the command: a client backend, an
	// autovacuum worker, …
	PID int

	// DatabaseOID and Database are the database the process is connected
	// to.
	DatabaseOID OID
	Database    string

	// RelationOID is the relation the command works on, 0 for none (COPY of
	// a query). RelationSchema and RelationName are its schema and name,
	// read in the database the read ran in: empty for a relation of another
	// database (see progress.go).
	RelationOID                  OID
	RelationSchema, RelationName string

	// DetailsHidden reports that the server withheld the command's details
	// from the reading role: everything but PID and the database is zero,
	// meaning "not shown", not "none".
	DetailsHidden bool
}

// progressTargetColumns are ProgressTarget's columns of the view p, in
// scanProgressTarget's order. The server blanks relid with the rest for a
// role that may not see the command, and relid is otherwise never NULL (0
// for none), so its NULL is the hidden test.
const progressTargetColumns = `p.pid, COALESCE(p.datid, 0), COALESCE(p.datname::pg_catalog.text, ''),
	COALESCE(p.relid, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	p.relid IS NULL`

// progressRelationJoin names p.relid where this database's catalog has it:
// a relation of the current database, or a shared catalog.
const progressRelationJoin = `LEFT JOIN pg_catalog.pg_class c ON c.oid = p.relid
	AND (p.datname = pg_catalog.current_database() OR c.relisshared)
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace`

// progressTargetDest is the scan destinations of progressTargetColumns.
func progressTargetDest(t *ProgressTarget) []any {
	return []any{&t.PID, &t.DatabaseOID, &t.Database,
		&t.RelationOID, &t.RelationSchema, &t.RelationName, &t.DetailsHidden}
}

// VacuumProgress is a VACUUM, by hand or by autovacuum, in progress: a row
// of pg_stat_progress_vacuum. VACUUM FULL reports as a ClusterProgress.
type VacuumProgress struct {
	ProgressTarget

	// Phase is where it is: "initializing", "scanning heap", "vacuuming
	// indexes", "vacuuming heap", "cleaning up indexes", "truncating heap",
	// "performing final cleanup".
	Phase string

	// HeapBlocksTotal is the heap's size in blocks at the start;
	// HeapBlocksScanned those scanned so far (the visibility map lets it
	// skip some, which count as scanned), HeapBlocksVacuumed those vacuumed.
	HeapBlocksTotal, HeapBlocksScanned, HeapBlocksVacuumed int64

	// IndexVacuumCount are the index vacuuming cycles completed — more than
	// one when the dead items outgrew the memory for them.
	IndexVacuumCount int64

	// DeadItemIDs are the dead item identifiers collected since the last
	// index vacuuming cycle. Before 17, MaxDeadTuples is how many fit before
	// a cycle is needed; from 17 MaxDeadTupleBytes and DeadTupleBytes are
	// the memory for them and its use (each zero on the other releases).
	DeadItemIDs                       int64
	MaxDeadTuples                     int64
	MaxDeadTupleBytes, DeadTupleBytes int64

	// IndexesTotal are the indexes to vacuum or clean up, IndexesProcessed
	// those done in the current phase. 17 and later; zero before.
	IndexesTotal, IndexesProcessed int64

	// DelayTime is the time slept in cost-based delays (track_cost_delay_timing).
	// 18 and later; zero before.
	DelayTime time.Duration
}

// vacuumProgressSelect is VacuumProgress' read on server num.
func vacuumProgressSelect(num int) string {
	return `SELECT ` + progressTargetColumns + `, COALESCE(p.phase, ''),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.heap_blks_vacuumed, 0),
	COALESCE(p.index_vacuum_count, 0),
	COALESCE(` + colSince(num, PostgreSQL17, "p.num_dead_item_ids", "p.num_dead_tuples") + `, 0),
	COALESCE(` + colUntil(num, PostgreSQL17, "p.max_dead_tuples", "0::bigint") + `, 0),
	COALESCE(` + colSince(num, PostgreSQL17, "p.max_dead_tuple_bytes", "0::bigint") + `, 0),
	COALESCE(` + colSince(num, PostgreSQL17, "p.dead_tuple_bytes", "0::bigint") + `, 0),
	COALESCE(` + colSince(num, PostgreSQL17, "p.indexes_total", "0::bigint") + `, 0),
	COALESCE(` + colSince(num, PostgreSQL17, "p.indexes_processed", "0::bigint") + `, 0),
	COALESCE(` + colSince(num, PostgreSQL18, "p.delay_time", "0::double precision") + `, 0)
FROM pg_catalog.pg_stat_progress_vacuum p
` + progressRelationJoin + `
ORDER BY p.pid`
}

// AnalyzeProgress is an ANALYZE, by hand or by autovacuum, in progress: a
// row of pg_stat_progress_analyze. A VACUUM (ANALYZE) reports here for its
// analyze part.
type AnalyzeProgress struct {
	ProgressTarget

	// Phase is "initializing", "acquiring sample rows", "acquiring
	// inherited sample rows", "computing statistics", "computing extended
	// statistics" or "finalizing analyze".
	Phase string

	// SampleBlocksTotal are the heap blocks to sample, SampleBlocksScanned
	// those done.
	SampleBlocksTotal, SampleBlocksScanned int64

	// ExtendedStatsTotal are the extended statistics objects to compute,
	// ExtendedStatsComputed those done.
	ExtendedStatsTotal, ExtendedStatsComputed int64

	// ChildTablesTotal are the inheritance children or partitions to sample,
	// ChildTablesDone those done, CurrentChildTableOID the one being sampled
	// (0 for none).
	ChildTablesTotal, ChildTablesDone int64
	CurrentChildTableOID              OID

	// DelayTime is the time slept in cost-based delays (track_cost_delay_timing).
	// 18 and later; zero before.
	DelayTime time.Duration
}

// analyzeProgressSelect is AnalyzeProgress' read on server num.
func analyzeProgressSelect(num int) string {
	return `SELECT ` + progressTargetColumns + `, COALESCE(p.phase, ''),
	COALESCE(p.sample_blks_total, 0), COALESCE(p.sample_blks_scanned, 0),
	COALESCE(p.ext_stats_total, 0), COALESCE(p.ext_stats_computed, 0),
	COALESCE(p.child_tables_total, 0), COALESCE(p.child_tables_done, 0), COALESCE(p.current_child_table_relid, 0),
	COALESCE(` + colSince(num, PostgreSQL18, "p.delay_time", "0::double precision") + `, 0)
FROM pg_catalog.pg_stat_progress_analyze p
` + progressRelationJoin + `
ORDER BY p.pid`
}

// CreateIndexProgress is a CREATE INDEX or REINDEX in progress: a row of
// pg_stat_progress_create_index. The relation is the table indexed.
type CreateIndexProgress struct {
	ProgressTarget

	// IndexOID is the index being built, 0 while CREATE INDEX has not made
	// it yet; IndexName its name, read as the relation's is (it is in the
	// table's schema).
	IndexOID  OID
	IndexName string

	// Command is "CREATE INDEX", "CREATE INDEX CONCURRENTLY", "REINDEX" or
	// "REINDEX CONCURRENTLY".
	Command string

	// Phase is where it is: "initializing", "waiting for writers before
	// build", "building index", "building index: <access method phase>",
	// "waiting for writers before validation", "index validation: …",
	// "waiting for old snapshots", "waiting for readers before marking
	// dead", "waiting for readers before dropping".
	Phase string

	// LockersTotal are the lockers to wait for in a waiting phase,
	// LockersDone those waited for, CurrentLockerPID the one waited for now
	// (0 for none).
	LockersTotal, LockersDone int64
	CurrentLockerPID          int

	// BlocksTotal and BlocksDone, TuplesTotal and TuplesDone are the
	// current phase's work and progress, where it has any.
	BlocksTotal, BlocksDone, TuplesTotal, TuplesDone int64

	// PartitionsTotal are the partitions to index of a partitioned table,
	// PartitionsDone those done; zero both for a plain table and for
	// REINDEX.
	PartitionsTotal, PartitionsDone int64
}

// createIndexProgressQuery is CreateIndexProgress' read; i is the index,
// named the way the table is.
const createIndexProgressQuery = `SELECT ` + progressTargetColumns + `,
	COALESCE(p.index_relid, 0), COALESCE(i.relname::pg_catalog.text, ''),
	COALESCE(p.command, ''), COALESCE(p.phase, ''),
	COALESCE(p.lockers_total, 0), COALESCE(p.lockers_done, 0), COALESCE(p.current_locker_pid, 0)::integer,
	COALESCE(p.blocks_total, 0), COALESCE(p.blocks_done, 0), COALESCE(p.tuples_total, 0), COALESCE(p.tuples_done, 0),
	COALESCE(p.partitions_total, 0), COALESCE(p.partitions_done, 0)
FROM pg_catalog.pg_stat_progress_create_index p
` + progressRelationJoin + `
LEFT JOIN pg_catalog.pg_class i ON i.oid = p.index_relid
	AND (p.datname = pg_catalog.current_database() OR i.relisshared)
ORDER BY p.pid`

// ClusterProgress is a CLUSTER, VACUUM FULL or REPACK in progress: a row of
// pg_stat_progress_cluster, from 19 of pg_stat_progress_repack. 19 keeps the
// old view, but it shows a REPACK as the CLUSTER or VACUUM FULL it stands for.
type ClusterProgress struct {
	ProgressTarget

	// Command is "CLUSTER", "VACUUM FULL" or, from 19, "REPACK".
	Command string

	// Phase is "initializing", "seq scanning heap", "index scanning heap",
	// "sorting tuples", "writing new heap", "catch-up" (a REPACK
	// CONCURRENTLY applying the changes made meanwhile), "swapping relation
	// files", "rebuilding index" or "performing final cleanup".
	Phase string

	// ClusterIndexOID is the index a CLUSTER or REPACK orders by, 0 for none.
	ClusterIndexOID OID

	// HeapTuplesScanned and HeapTuplesWritten are the rows read and
	// written (from 19 those inserted and, catching up, updated);
	// HeapTuplesDeleted those deleted catching up (19 and later; zero
	// before); HeapBlocksTotal and HeapBlocksScanned the heap's blocks and
	// those read (a sequential scan's only); IndexRebuildCount the indexes
	// rebuilt.
	HeapTuplesScanned, HeapTuplesWritten int64
	HeapTuplesDeleted                    int64
	HeapBlocksTotal, HeapBlocksScanned   int64
	IndexRebuildCount                    int64
}

// clusterProgressSelect is ClusterProgress' read on server num.
func clusterProgressSelect(num int) string {
	view, index, written, deleted := "pg_stat_progress_cluster", "p.cluster_index_relid", "p.heap_tuples_written", "0::bigint"
	if hasColumnSince(num, PostgreSQL19) {
		view, index = "pg_stat_progress_repack", "p.repack_index_relid"
		written, deleted = "p.heap_tuples_inserted + p.heap_tuples_updated", "p.heap_tuples_deleted"
	}
	return `SELECT ` + progressTargetColumns + `,
	COALESCE(p.command, ''), COALESCE(p.phase, ''), COALESCE(` + index + `, 0),
	COALESCE(p.heap_tuples_scanned, 0), COALESCE(` + written + `, 0), COALESCE(` + deleted + `, 0),
	COALESCE(p.heap_blks_total, 0), COALESCE(p.heap_blks_scanned, 0), COALESCE(p.index_rebuild_count, 0)
FROM pg_catalog.` + view + ` p
` + progressRelationJoin + `
ORDER BY p.pid`
}

// CopyProgress is a COPY in progress: a row of pg_stat_progress_copy. The
// relation is the table copied, none (RelationOID 0) for COPY of a query.
type CopyProgress struct {
	ProgressTarget

	// Command is "COPY FROM" or "COPY TO"; Type where the data goes or
	// comes from: "FILE", "PROGRAM", "PIPE" (the client: COPY … STDIN or
	// STDOUT) or "CALLBACK" (logical replication's initial sync).
	Command, Type string

	// BytesProcessed are the bytes copied so far; BytesTotal the source
	// file's size for a COPY FROM a file, 0 otherwise.
	BytesProcessed, BytesTotal int64

	// TuplesProcessed are the rows copied; TuplesExcluded those a WHERE
	// clause left out; TuplesSkipped those ON_ERROR ignore skipped for
	// malformed data (17 and later; zero before).
	TuplesProcessed, TuplesExcluded, TuplesSkipped int64
}

// copyProgressSelect is CopyProgress' read on server num.
func copyProgressSelect(num int) string {
	return `SELECT ` + progressTargetColumns + `,
	COALESCE(p.command, ''), COALESCE(p.type, ''),
	COALESCE(p.bytes_processed, 0), COALESCE(p.bytes_total, 0),
	COALESCE(p.tuples_processed, 0), COALESCE(p.tuples_excluded, 0),
	COALESCE(` + colSince(num, PostgreSQL17, "p.tuples_skipped", "0::bigint") + `, 0)
FROM pg_catalog.pg_stat_progress_copy p
` + progressRelationJoin + `
ORDER BY p.pid`
}

// BaseBackupProgress is a base backup a WAL sender is streaming
// (pg_basebackup, or BASE_BACKUP on a replication connection): a row of
// pg_stat_progress_basebackup. It has no database or relation.
type BaseBackupProgress struct {
	// PID is the WAL sender's process.
	PID int

	// Phase is "initializing", "waiting for checkpoint to finish",
	// "estimating backup size", "streaming database files", "waiting for
	// wal archiving to finish" or "transferring wal files".
	Phase string

	// BackupTotal is the estimated size of the data to stream, 0 while it
	// is not known (pg_basebackup --no-estimate-size, or the estimate not
	// made yet); BackupStreamed what has been streamed.
	BackupTotal, BackupStreamed int64

	// TablespacesTotal are the tablespaces to stream, TablespacesStreamed
	// those done.
	TablespacesTotal, TablespacesStreamed int64

	// DetailsHidden reports that the server withheld the backup's details
	// from the reading role: everything but PID is zero.
	DetailsHidden bool
}

// baseBackupProgressQuery is BaseBackupProgress' read. backup_streamed is
// never NULL but for a role that may not see the backup.
const baseBackupProgressQuery = `SELECT p.pid, COALESCE(p.phase, ''),
	COALESCE(p.backup_total, 0), COALESCE(p.backup_streamed, 0),
	COALESCE(p.tablespaces_total, 0), COALESCE(p.tablespaces_streamed, 0),
	p.backup_streamed IS NULL
FROM pg_catalog.pg_stat_progress_basebackup p
ORDER BY p.pid`

// Progress reads every command reporting progress, naming the relations of
// the connected database (and the shared catalogs).
func (s *Server) Progress(ctx context.Context) (*Progress, error) {
	return readProgress(ctx, s.on(ctx), int(s.version), "read command progress")
}

// Progress reads every command reporting progress, as Server.Progress,
// read in this database so its relations are the ones named.
func (d *Database) Progress(ctx context.Context) (*Progress, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readProgress(ctx, q, int(d.server.version), fmt.Sprintf("read command progress in database %q", d.Name))
}

// readProgress reads the six views on q, one statement each.
func readProgress(ctx context.Context, q Querier, num int, what string) (*Progress, error) {
	var (
		p   Progress
		err error
	)
	if p.Vacuum, err = scanRows(ctx, q, what, func(scan func(...any) error) (*VacuumProgress, error) {
		var (
			v     VacuumProgress
			delay float64
		)
		if err := scan(append(progressTargetDest(&v.ProgressTarget), &v.Phase,
			&v.HeapBlocksTotal, &v.HeapBlocksScanned, &v.HeapBlocksVacuumed, &v.IndexVacuumCount,
			&v.DeadItemIDs, &v.MaxDeadTuples, &v.MaxDeadTupleBytes, &v.DeadTupleBytes,
			&v.IndexesTotal, &v.IndexesProcessed, &delay)...); err != nil {
			return nil, err
		}
		v.DelayTime = msDuration(delay)
		return &v, nil
	}, vacuumProgressSelect(num)); err != nil {
		return nil, err
	}
	if p.Analyze, err = scanRows(ctx, q, what, func(scan func(...any) error) (*AnalyzeProgress, error) {
		var (
			a     AnalyzeProgress
			delay float64
		)
		if err := scan(append(progressTargetDest(&a.ProgressTarget), &a.Phase,
			&a.SampleBlocksTotal, &a.SampleBlocksScanned, &a.ExtendedStatsTotal, &a.ExtendedStatsComputed,
			&a.ChildTablesTotal, &a.ChildTablesDone, &a.CurrentChildTableOID, &delay)...); err != nil {
			return nil, err
		}
		a.DelayTime = msDuration(delay)
		return &a, nil
	}, analyzeProgressSelect(num)); err != nil {
		return nil, err
	}
	if p.CreateIndex, err = scanRows(ctx, q, what, func(scan func(...any) error) (*CreateIndexProgress, error) {
		var c CreateIndexProgress
		if err := scan(append(progressTargetDest(&c.ProgressTarget), &c.IndexOID, &c.IndexName,
			&c.Command, &c.Phase, &c.LockersTotal, &c.LockersDone, &c.CurrentLockerPID,
			&c.BlocksTotal, &c.BlocksDone, &c.TuplesTotal, &c.TuplesDone,
			&c.PartitionsTotal, &c.PartitionsDone)...); err != nil {
			return nil, err
		}
		return &c, nil
	}, createIndexProgressQuery); err != nil {
		return nil, err
	}
	if p.Cluster, err = scanRows(ctx, q, what, func(scan func(...any) error) (*ClusterProgress, error) {
		var c ClusterProgress
		if err := scan(append(progressTargetDest(&c.ProgressTarget), &c.Command, &c.Phase, &c.ClusterIndexOID,
			&c.HeapTuplesScanned, &c.HeapTuplesWritten, &c.HeapTuplesDeleted, &c.HeapBlocksTotal, &c.HeapBlocksScanned,
			&c.IndexRebuildCount)...); err != nil {
			return nil, err
		}
		return &c, nil
	}, clusterProgressSelect(num)); err != nil {
		return nil, err
	}
	if p.Copy, err = scanRows(ctx, q, what, func(scan func(...any) error) (*CopyProgress, error) {
		var c CopyProgress
		if err := scan(append(progressTargetDest(&c.ProgressTarget), &c.Command, &c.Type,
			&c.BytesProcessed, &c.BytesTotal, &c.TuplesProcessed, &c.TuplesExcluded, &c.TuplesSkipped)...); err != nil {
			return nil, err
		}
		return &c, nil
	}, copyProgressSelect(num)); err != nil {
		return nil, err
	}
	if p.BaseBackup, err = scanRows(ctx, q, what, func(scan func(...any) error) (*BaseBackupProgress, error) {
		var b BaseBackupProgress
		if err := scan(&b.PID, &b.Phase, &b.BackupTotal, &b.BackupStreamed,
			&b.TablespacesTotal, &b.TablespacesStreamed, &b.DetailsHidden); err != nil {
			return nil, err
		}
		return &b, nil
	}, baseBackupProgressQuery); err != nil {
		return nil, err
	}
	return &p, nil
}
