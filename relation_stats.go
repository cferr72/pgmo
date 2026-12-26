package pgmo

// relation_stats.go is the per-database half of the cumulative statistics
// system: each table's scan, row and vacuum counters with its block I/O
// (pg_stat_all_tables joined to pg_statio_all_tables), each index's
// (pg_stat_all_indexes, pg_statio_all_indexes) and each sequence's block
// I/O (pg_statio_all_sequences). P6.2.
//
// These views show the relations of the database they are read in only, so
// the reads are Database methods, each in its own database's pool. What
// cumulative_stats.go says of counters holds here too: they only grow from
// a reset, a rate is the caller's difference of two reads over SampledAt,
// they arrive up to a second late, and they are frozen inside a
// transaction (stats_fetch_consistency). Any role may read them, for every
// relation, whatever its privileges on the relation.
//
// Each listing takes an ObjectFilter, pushed into its query as every
// listing's is: Name and Schema compare the relation's (the index's, for
// IndexStats), System keeps or drops pg_catalog, pg_toast and
// information_schema, ExtensionMember an extension's relations.

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// TableStats is one table's counters: a row of pg_stat_all_tables with the
// table's row of pg_statio_all_tables. The relations listed are tables,
// TOAST tables, materialized views and (from 16) partitioned tables — a
// partitioned table's own counts are its scans alone; its rows are its
// partitions'.
type TableStats struct {
	OID          OID
	Schema, Name string

	// SequentialScans are the sequential scans started on the table, and
	// LastSequentialScan when the last one ended (16; zero before, and for
	// none); SequentialTuplesRead the live rows they read.
	SequentialScans      int64
	LastSequentialScan   time.Time
	SequentialTuplesRead int64

	// IndexScans are the index scans started on any of the table's indexes,
	// LastIndexScan when the last ended (16; zero before, and for none),
	// IndexTuplesFetched the live rows they fetched. Zero for a table with no
	// index.
	IndexScans         int64
	LastIndexScan      time.Time
	IndexTuplesFetched int64

	// TuplesInserted, TuplesUpdated and TuplesDeleted are the rows written,
	// TuplesHOTUpdated the updates that needed no index change (heap-only
	// tuples), TuplesNewPageUpdated the updates whose new row version went
	// to another page (16; zero before).
	TuplesInserted, TuplesUpdated, TuplesDeleted int64
	TuplesHOTUpdated, TuplesNewPageUpdated       int64

	// LiveTuples and DeadTuples are the estimated live and dead rows now —
	// gauges, not counters; ModifiedSinceAnalyze the rows changed since the
	// last analyze, InsertedSinceVacuum those inserted since the last vacuum:
	// what autovacuum's thresholds compare.
	LiveTuples, DeadTuples                    int64
	ModifiedSinceAnalyze, InsertedSinceVacuum int64

	// When the table was last vacuumed and analyzed, by hand and by
	// autovacuum (VACUUM FULL is not a vacuum here); zero for never.
	LastVacuum, LastAutovacuum, LastAnalyze, LastAutoanalyze time.Time

	// How often it was, and (18; zero before) the time it took.
	VacuumCount, AutovacuumCount, AnalyzeCount, AutoanalyzeCount int64
	VacuumTime, AutovacuumTime, AnalyzeTime, AutoanalyzeTime     time.Duration

	// Block I/O, from pg_statio_all_tables: blocks read from outside shared
	// buffers (Read) and found in them (Hit), of the table's heap, of all
	// its indexes, of its TOAST table and of the TOAST table's index. Zero
	// for the parts it does not have.
	HeapBlocksRead, HeapBlocksHit             int64
	IndexBlocksRead, IndexBlocksHit           int64
	ToastBlocksRead, ToastBlocksHit           int64
	ToastIndexBlocksRead, ToastIndexBlocksHit int64

	// SampledAt is the server's time of the read.
	SampledAt time.Time
}

// tableStatsSelect is TableStats' read on server num, ready for a filter's
// " AND …" terms.
func tableStatsSelect(num int) string {
	return `SELECT s.relid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	COALESCE(s.seq_scan, 0), ` + colSince(num, PostgreSQL16, "s.last_seq_scan", "NULL::pg_catalog.timestamptz") + `, COALESCE(s.seq_tup_read, 0),
	COALESCE(s.idx_scan, 0), ` + colSince(num, PostgreSQL16, "s.last_idx_scan", "NULL::pg_catalog.timestamptz") + `, COALESCE(s.idx_tup_fetch, 0),
	COALESCE(s.n_tup_ins, 0), COALESCE(s.n_tup_upd, 0), COALESCE(s.n_tup_del, 0),
	COALESCE(s.n_tup_hot_upd, 0), COALESCE(` + colSince(num, PostgreSQL16, "s.n_tup_newpage_upd", "0::bigint") + `, 0),
	COALESCE(s.n_live_tup, 0), COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	s.last_vacuum, s.last_autovacuum, s.last_analyze, s.last_autoanalyze,
	COALESCE(s.vacuum_count, 0), COALESCE(s.autovacuum_count, 0), COALESCE(s.analyze_count, 0), COALESCE(s.autoanalyze_count, 0),
	COALESCE(` + colSince(num, PostgreSQL18, "s.total_vacuum_time", "0::double precision") + `, 0),
	COALESCE(` + colSince(num, PostgreSQL18, "s.total_autovacuum_time", "0::double precision") + `, 0),
	COALESCE(` + colSince(num, PostgreSQL18, "s.total_analyze_time", "0::double precision") + `, 0),
	COALESCE(` + colSince(num, PostgreSQL18, "s.total_autoanalyze_time", "0::double precision") + `, 0),
	COALESCE(io.heap_blks_read, 0), COALESCE(io.heap_blks_hit, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	COALESCE(io.toast_blks_read, 0), COALESCE(io.toast_blks_hit, 0),
	COALESCE(io.tidx_blks_read, 0), COALESCE(io.tidx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_tables s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_tables io ON io.relid = s.relid
WHERE true`
}

// TableStats returns the counters of the database's tables f keeps, in
// schema and name order. A zero ObjectFilter lists the system catalogs'
// too; System: false leaves them out.
func (d *Database) TableStats(ctx context.Context, f ObjectFilter) ([]*TableStats, error) {
	where, args, err := f.clause(relationFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("read table statistics of database %q", d.Name), scanTableStats,
		tableStatsSelect(int(d.server.version))+where+`
ORDER BY n.nspname, c.relname`, args...)
}

// Stats reads the table's counters: Database.TableStats' row for this one
// table, by its OID. A partitioned table's are its scans alone, its rows
// being its partitions' (and before 16 it has none: ErrNotFound, as for a
// table dropped since it was read). Any role may read them.
func (t *Table) Stats(ctx context.Context) (*TableStats, error) {
	if err := t.requireLoaded("read statistics of table"); err != nil {
		return nil, err
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	what := "read statistics of table " + t.QualifiedName()
	rows, err := scanRows(ctx, q, what, scanTableStats,
		tableStatsSelect(int(t.db.server.version))+` AND s.relid = $1`, t.OID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, notFoundf("pgmo: no statistics for table %s in database %q", t.QualifiedName(), t.db.Name)
	}
	return rows[0], nil
}

func scanTableStats(scan func(...any) error) (*TableStats, error) {
	var (
		t                                          TableStats
		lastSeq, lastIdx, vac, autovac, an, autoan pgtype.Timestamptz
		sampled                                    pgtype.Timestamptz
		vacTime, autovacTime, anTime, autoanTime   float64
	)
	if err := scan(&t.OID, &t.Schema, &t.Name,
		&t.SequentialScans, &lastSeq, &t.SequentialTuplesRead,
		&t.IndexScans, &lastIdx, &t.IndexTuplesFetched,
		&t.TuplesInserted, &t.TuplesUpdated, &t.TuplesDeleted,
		&t.TuplesHOTUpdated, &t.TuplesNewPageUpdated,
		&t.LiveTuples, &t.DeadTuples, &t.ModifiedSinceAnalyze, &t.InsertedSinceVacuum,
		&vac, &autovac, &an, &autoan,
		&t.VacuumCount, &t.AutovacuumCount, &t.AnalyzeCount, &t.AutoanalyzeCount,
		&vacTime, &autovacTime, &anTime, &autoanTime,
		&t.HeapBlocksRead, &t.HeapBlocksHit, &t.IndexBlocksRead, &t.IndexBlocksHit,
		&t.ToastBlocksRead, &t.ToastBlocksHit, &t.ToastIndexBlocksRead, &t.ToastIndexBlocksHit,
		&sampled); err != nil {
		return nil, err
	}
	t.LastSequentialScan, t.LastIndexScan = lastSeq.Time, lastIdx.Time
	t.LastVacuum, t.LastAutovacuum, t.LastAnalyze, t.LastAutoanalyze = vac.Time, autovac.Time, an.Time, autoan.Time
	t.VacuumTime, t.AutovacuumTime = msDuration(vacTime), msDuration(autovacTime)
	t.AnalyzeTime, t.AutoanalyzeTime = msDuration(anTime), msDuration(autoanTime)
	t.SampledAt = sampled.Time
	return &t, nil
}

// AutovacuumScore is how urgently autovacuum sees one table: a row of
// pg_stat_autovacuum_scores (PostgreSQL 19 and later). A worker takes the
// tables of its database in descending Score. The scores are what the server
// computes at the read from its settings, the table's storage parameters and
// its counters: a component above its autovacuum_*_score_weight (1 by default)
// is past its threshold.
type AutovacuumScore struct {
	OID          OID
	Schema, Name string

	// Score is the greatest of the components.
	Score float64

	// XID and MultiXactID are the age of the table's oldest transaction ID
	// and multixact against autovacuum_freeze_max_age and its multixact
	// counterpart; Vacuum the dead rows, VacuumInsert the rows inserted and
	// Analyze those modified, against their thresholds.
	XID, MultiXactID, Vacuum, VacuumInsert, Analyze float64

	// NeedsVacuum and NeedsAnalyze are what the next autovacuum of the table
	// would do — neither, whatever the scores, where autovacuum is off — and
	// ForWraparound that it would be to prevent wraparound.
	NeedsVacuum, NeedsAnalyze, ForWraparound bool

	// SampledAt is the server's time of the read.
	SampledAt time.Time
}

// autovacuumScoresSelect is AutovacuumScores' read on server num, ready for a
// filter's " AND …" terms; "" before 19, which has no such view.
func autovacuumScoresSelect(num int) string {
	if !hasColumnSince(num, PostgreSQL19) {
		return ""
	}
	return `SELECT s.relid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	s.score, s.xid_score, s.mxid_score, s.vacuum_score, s.vacuum_insert_score, s.analyze_score,
	s.do_vacuum, s.do_analyze, s.for_wraparound, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_autovacuum_scores s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE true`
}

// AutovacuumScores returns autovacuum's view of the database's tables f
// keeps — tables, TOAST tables and materialized views; a partitioned table has
// none — the most urgent first. A server before 19 is refused with
// ErrUnsupportedVersion before anything is sent. Any role may read them.
func (d *Database) AutovacuumScores(ctx context.Context, f ObjectFilter) ([]*AutovacuumScore, error) {
	op := fmt.Sprintf("read autovacuum scores of database %q", d.Name)
	sql := autovacuumScoresSelect(int(d.server.version))
	if sql == "" {
		return nil, d.server.refuseAutovacuumScores(op)
	}
	where, args, err := f.clause(relationFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, op, scanAutovacuumScore, sql+where+`
ORDER BY s.score DESC, n.nspname, c.relname`, args...)
}

// AutovacuumScore reads Database.AutovacuumScores' row for this one table, by
// its OID; ErrNotFound for a partitioned table, which has none.
func (t *Table) AutovacuumScore(ctx context.Context) (*AutovacuumScore, error) {
	op := "read autovacuum score of table " + t.QualifiedName()
	sql := autovacuumScoresSelect(int(t.db.server.version))
	if sql == "" {
		return nil, t.db.server.refuseAutovacuumScores(op)
	}
	if err := t.requireLoaded("read autovacuum score of table"); err != nil {
		return nil, err
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := scanRows(ctx, q, op, scanAutovacuumScore, sql+` AND s.relid = $1`, t.OID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, notFoundf("pgmo: no autovacuum score for table %s in database %q", t.QualifiedName(), t.db.Name)
	}
	return rows[0], nil
}

// refuseAutovacuumScores is op's refusal on a server without the view.
func (s *Server) refuseAutovacuumScores(op string) error {
	return refusalf(ErrUnsupportedVersion, "pgmo: %s: pg_stat_autovacuum_scores needs %s or later; the server is %s", op, PostgreSQL19, s.version)
}

func scanAutovacuumScore(scan func(...any) error) (*AutovacuumScore, error) {
	var (
		a       AutovacuumScore
		sampled pgtype.Timestamptz
	)
	if err := scan(&a.OID, &a.Schema, &a.Name,
		&a.Score, &a.XID, &a.MultiXactID, &a.Vacuum, &a.VacuumInsert, &a.Analyze,
		&a.NeedsVacuum, &a.NeedsAnalyze, &a.ForWraparound, &sampled); err != nil {
		return nil, err
	}
	a.SampledAt = sampled.Time
	return &a, nil
}

// IndexStats is one index's counters: a row of pg_stat_all_indexes with
// the index's row of pg_statio_all_indexes.
type IndexStats struct {
	// OID, Schema and Name are the index's; TableOID and Table the relation
	// it indexes (in the same schema).
	OID          OID
	Schema, Name string
	TableOID     OID
	Table        string

	// Scans are the scans started on the index, LastScan when the last one
	// ended (16; zero before, and for none). TuplesRead are the index
	// entries the scans returned, TuplesFetched the live table rows a plain
	// index scan fetched through them — a bitmap scan's rows count against
	// the table, not here.
	Scans                     int64
	LastScan                  time.Time
	TuplesRead, TuplesFetched int64

	// BlocksRead and BlocksHit are the index's blocks read from outside
	// shared buffers and found in them.
	BlocksRead, BlocksHit int64

	// SampledAt is the server's time of the read.
	SampledAt time.Time
}

// indexStatsSelect is IndexStats' read on server num, ready for a filter's
// " AND …" terms; c is the index's pg_class row, so the filter's name is
// the index's.
func indexStatsSelect(num int) string {
	return `SELECT s.indexrelid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, s.relid, s.relname::pg_catalog.text,
	COALESCE(s.idx_scan, 0), ` + colSince(num, PostgreSQL16, "s.last_idx_scan", "NULL::pg_catalog.timestamptz") + `,
	COALESCE(s.idx_tup_read, 0), COALESCE(s.idx_tup_fetch, 0),
	COALESCE(io.idx_blks_read, 0), COALESCE(io.idx_blks_hit, 0),
	pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_all_indexes s
JOIN pg_catalog.pg_class c ON c.oid = s.indexrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_statio_all_indexes io ON io.indexrelid = s.indexrelid
WHERE true`
}

// IndexStats returns the counters of the database's indexes f keeps, in
// schema, table and index name order. The filter's Name compares the
// index's name.
func (d *Database) IndexStats(ctx context.Context, f ObjectFilter) ([]*IndexStats, error) {
	where, args, err := f.clause(relationFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("read index statistics of database %q", d.Name), func(scan func(...any) error) (*IndexStats, error) {
		var (
			x                 IndexStats
			lastScan, sampled pgtype.Timestamptz
		)
		if err := scan(&x.OID, &x.Schema, &x.Name, &x.TableOID, &x.Table,
			&x.Scans, &lastScan, &x.TuplesRead, &x.TuplesFetched,
			&x.BlocksRead, &x.BlocksHit, &sampled); err != nil {
			return nil, err
		}
		x.LastScan, x.SampledAt = lastScan.Time, sampled.Time
		return &x, nil
	}, indexStatsSelect(int(d.server.version))+where+`
ORDER BY n.nspname, s.relname, c.relname`, args...)
}

// SequenceStats is one sequence's block I/O, a row of
// pg_statio_all_sequences — all the cumulative statistics system keeps of
// a sequence.
type SequenceStats struct {
	OID          OID
	Schema, Name string

	// BlocksRead and BlocksHit are the sequence's blocks read from outside
	// shared buffers and found in them.
	BlocksRead, BlocksHit int64

	// SampledAt is the server's time of the read.
	SampledAt time.Time
}

// sequenceStatsQuery is SequenceStats' read, ready for a filter's " AND …"
// terms.
const sequenceStatsQuery = `SELECT s.relid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	COALESCE(s.blks_read, 0), COALESCE(s.blks_hit, 0), pg_catalog.statement_timestamp()
FROM pg_catalog.pg_statio_all_sequences s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE true`

// SequenceStats returns the block I/O of the database's sequences f keeps,
// in schema and name order.
func (d *Database) SequenceStats(ctx context.Context, f ObjectFilter) ([]*SequenceStats, error) {
	where, args, err := f.clause(relationFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("read sequence statistics of database %q", d.Name), func(scan func(...any) error) (*SequenceStats, error) {
		var (
			x       SequenceStats
			sampled pgtype.Timestamptz
		)
		if err := scan(&x.OID, &x.Schema, &x.Name, &x.BlocksRead, &x.BlocksHit, &sampled); err != nil {
			return nil, err
		}
		x.SampledAt = sampled.Time
		return &x, nil
	}, sequenceStatsQuery+where+`
ORDER BY n.nspname, c.relname`, args...)
}

// TupleCounts are a database's estimated live and dead rows, summed over
// its tables, as Database.TupleCounts reads them.
type TupleCounts struct {
	// Live and Dead are pg_stat_all_tables' n_live_tup and n_dead_tup
	// summed: estimates, as TableStats' LiveTuples and DeadTuples.
	Live, Dead int64
}

// tupleCountsQuery sums the gauges over the database's tables, materialized
// views and system catalogs. TOAST tables are left out: their tuples are
// chunks of other rows' values, not rows.
const tupleCountsQuery = `SELECT COALESCE(pg_catalog.sum(s.n_live_tup), 0)::pg_catalog.int8, COALESCE(pg_catalog.sum(s.n_dead_tup), 0)::pg_catalog.int8
FROM pg_catalog.pg_stat_all_tables s
JOIN pg_catalog.pg_class c ON c.oid = s.relid
WHERE c.relkind <> 't'`

// TupleCounts reads the database's live and dead row estimates, summed
// over its tables in one round trip through its own pool: how much of
// what its tables hold VACUUM has yet to reclaim. Any role may read it.
// The counts arrive up to a second late, and are frozen inside a
// transaction, as TableStats' are.
func (d *Database) TupleCounts(ctx context.Context) (TupleCounts, error) {
	var c TupleCounts
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return c, err
	}
	if err := queryRowScan(ctx, q, tupleCountsQuery, nil, &c.Live, &c.Dead); err != nil {
		return TupleCounts{}, wrapRead(fmt.Sprintf("read tuple counts of database %q", d.Name), err)
	}
	return c, nil
}
