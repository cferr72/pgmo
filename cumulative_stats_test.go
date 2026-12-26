package pgmo_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// repeat is n copies of oid, for a run of same-typed columns.
func repeat(n int, oid uint32) []uint32 {
	out := make([]uint32, n)
	for i := range out {
		out[i] = oid
	}
	return out
}

// types concatenates runs of column types.
func types(runs ...[]uint32) []uint32 { return slices.Concat(runs...) }

var (
	i8  = func(n int) []uint32 { return repeat(n, pgtype.Int8OID) }
	f8  = func(n int) []uint32 { return repeat(n, pgtype.Float8OID) }
	tz  = func(n int) []uint32 { return repeat(n, pgtype.TimestamptzOID) }
	txt = func(n int) []uint32 { return repeat(n, pgtype.TextOID) }
	one = func(oid uint32) []uint32 { return []uint32{oid} }
)

// Every DatabaseStats field is filled from its own column, milliseconds
// become durations, NULL timestamps the zero time.
func TestDatabaseStatsFillEveryField(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	f := pgmotest.New(t)
	f.On("pg_stat_database", rowsOf(types(one(pgtype.OIDOID), txt(1), one(pgtype.Int4OID), i8(14), tz(1), f8(5), i8(6), tz(2)),
		[]any{uint32(5), "app", int32(3), int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), int64(7), int64(8), int64(9),
			int64(10), int64(11), int64(12), int64(13), int64(14), t0,
			1.5, 2.0, 3.0, 4.0, 5.0,
			int64(15), int64(16), int64(17), int64(18), int64(19), int64(20), nil, t0.Add(time.Hour)}))
	got, err := f.Server().DatabaseStats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ms := time.Millisecond
	want := pgmo.DatabaseStats{DatabaseOID: 5, Database: "app", Backends: 3, XactCommit: 1, XactRollback: 2, BlocksRead: 3, BlocksHit: 4,
		TuplesReturned: 5, TuplesFetched: 6, TuplesInserted: 7, TuplesUpdated: 8, TuplesDeleted: 9,
		Conflicts: 10, Deadlocks: 11, TempFiles: 12, TempBytes: 13, ChecksumFailures: 14,
		BlockReadTime: 1500 * time.Microsecond, BlockWriteTime: 2 * ms, SessionTime: 3 * ms, ActiveTime: 4 * ms, IdleInTransactionTime: 5 * ms,
		Sessions: 15, SessionsAbandoned: 16, SessionsFatal: 17, SessionsKilled: 18, ParallelWorkersToLaunch: 19, ParallelWorkersLaunched: 20}
	if len(got) != 1 {
		t.Fatalf("%d rows", len(got))
	}
	d := *got[0]
	if !d.ChecksumLastFailure.Equal(t0) || !d.StatsReset.IsZero() || !d.SampledAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("times = %v, %v, %v", d.ChecksumLastFailure, d.StatsReset, d.SampledAt)
	}
	d.ChecksumLastFailure, d.SampledAt = time.Time{}, time.Time{}
	if d != want {
		t.Errorf("stats = %+v\nwant    %+v", d, want)
	}
}

// pg_stat_io is 16's: on 15 IOStats is refused before anything is sent.
func TestIOStatsRefusedBefore16(t *testing.T) {
	f := pgmotest.New(t)
	f.Version = pgmo.PostgreSQL15
	s := f.Server()
	if _, err := s.IOStats(t.Context()); !errors.Is(err, pgmo.ErrUnsupportedVersion) {
		t.Errorf("IOStats on 15: %v, want ErrUnsupportedVersion", err)
	}
	for _, q := range f.Queries() {
		if strings.Contains(q.Text, "pg_stat_io") {
			t.Errorf("sent %q", q.Text)
		}
	}
}

// Every IOStats field is filled from its own column.
func TestIOStatsFillEveryField(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	f := pgmotest.New(t)
	f.On("pg_stat_io", rowsOf(types(txt(3), i8(11), f8(5), tz(2)),
		[]any{"client backend", "relation", "normal", int64(1), int64(2), int64(3), int64(4), int64(5), int64(6),
			int64(7), int64(8), int64(9), int64(10), int64(11), 1.0, 2.0, 3.0, 4.0, 5.0, t0, t0}))
	got, err := f.Server().IOStats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ms := time.Millisecond
	want := pgmo.IOStats{BackendType: "client backend", Object: "relation", Context: "normal",
		Reads: 1, ReadBytes: 2, Writes: 3, WriteBytes: 4, Extends: 5, ExtendBytes: 6, Writebacks: 7, Fsyncs: 8,
		Hits: 9, Evictions: 10, Reuses: 11, ReadTime: ms, WriteTime: 2 * ms, WritebackTime: 3 * ms, ExtendTime: 4 * ms, FsyncTime: 5 * ms}
	if len(got) != 1 || !got[0].StatsReset.Equal(t0) || !got[0].SampledAt.Equal(t0) {
		t.Fatalf("rows = %+v", got)
	}
	x := *got[0]
	x.StatsReset, x.SampledAt = time.Time{}, time.Time{}
	if x != want {
		t.Errorf("stats = %+v\nwant    %+v", x, want)
	}
}

// The checkpointer's counters come from pg_stat_checkpointer from 17 and
// pg_stat_bgwriter before; the single-row reads fill every field.
func TestServerStatsReads(t *testing.T) {
	// pgx answers a timestamptz in time.Local, and these compare whole
	// structs.
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.Local)
	ms := time.Millisecond
	for _, v := range []pgmo.ServerVersion{pgmo.PostgreSQL16, pgmo.PostgreSQL18} {
		f := pgmotest.New(t)
		f.Version = v
		f.On("FROM pg_catalog.pg_stat_checkpointer", rowsOf(types(i8(6), f8(2), i8(2), tz(2)),
			[]any{int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), 7.0, 8.0, int64(9), int64(10), t0, t0}))
		f.On("pg_stat_bgwriter b", func(q pgmotest.Query) pgmotest.Result {
			if strings.Contains(q.Text, "checkpoints_timed") {
				return rowsOf(types(i8(6), f8(2), i8(2), tz(2)),
					[]any{int64(1), int64(2), int64(0), int64(0), int64(0), int64(0), 7.0, 8.0, int64(9), int64(0), t0, t0})(q)
			}
			return rowsOf(types(i8(5), tz(2)), []any{int64(1), int64(2), int64(3), int64(4), int64(5), t0, t0})(q)
		})
		f.On("pg_stat_wal", rowsOf(types(i8(6), f8(2), tz(2)),
			[]any{int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), 7.0, 8.0, t0, t0}))
		f.On("pg_stat_archiver", rowsOf(types(i8(1), txt(1), tz(1), i8(1), txt(1), tz(3)),
			[]any{int64(1), "000000010000000000000001", t0, int64(2), "", nil, nil, t0}))
		s := f.Server()

		c, err := s.CheckpointerStats(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		want := pgmo.CheckpointerStats{Timed: 1, Requested: 2, Done: 3, RestartpointsTimed: 4, RestartpointsRequested: 5, RestartpointsDone: 6,
			WriteTime: 7 * ms, SyncTime: 8 * ms, BuffersWritten: 9, SLRUWritten: 10, StatsReset: t0, SampledAt: t0}
		if v < pgmo.PostgreSQL17 {
			want.Done, want.RestartpointsTimed, want.RestartpointsRequested, want.RestartpointsDone, want.SLRUWritten = 0, 0, 0, 0, 0
		}
		c.StatsReset, c.SampledAt = t0, t0
		if *c != want {
			t.Errorf("%s: checkpointer = %+v\nwant %+v", v, *c, want)
		}
		sent := f.Queries()[len(f.Queries())-1].Text
		if fromCheckpointer := strings.Contains(sent, "pg_stat_checkpointer"); fromCheckpointer != (v >= pgmo.PostgreSQL17) {
			t.Errorf("%s: read %q", v, sent)
		}

		b, err := s.BgWriterStats(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if *b != (pgmo.BgWriterStats{BuffersClean: 1, MaxWrittenClean: 2, BuffersAlloc: 3, BuffersBackend: 4, BuffersBackendFsync: 5, StatsReset: t0, SampledAt: t0}) {
			t.Errorf("%s: bgwriter = %+v", v, *b)
		}
		w, err := s.WALStats(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if *w != (pgmo.WALStats{Records: 1, FullPageImages: 2, Bytes: 3, BuffersFull: 4, Writes: 5, Syncs: 6, WriteTime: 7 * ms, SyncTime: 8 * ms, StatsReset: t0, SampledAt: t0}) {
			t.Errorf("%s: WAL = %+v", v, *w)
		}
		a, err := s.ArchiverStats(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if *a != (pgmo.ArchiverStats{ArchivedCount: 1, LastArchivedWAL: "000000010000000000000001", LastArchivedTime: t0, FailedCount: 2, SampledAt: t0}) {
			t.Errorf("%s: archiver = %+v", v, *a)
		}
	}
}

// TableStats reads in its own database, pushes its filter into the query
// and fills every field.
func TestTableStatsFillEveryField(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	ms := time.Millisecond
	f := pgmotest.New(t)
	other := f.Database("appdb")
	other.On("pg_stat_all_tables", rowsOf(types(one(pgtype.OIDOID), txt(2),
		i8(1), tz(1), i8(2), tz(1), i8(10), tz(4), i8(4), f8(4), i8(8), tz(1)),
		[]any{uint32(16400), "app", "t",
			int64(1), t0, int64(2), int64(3), t0, int64(4), int64(5), int64(6), int64(7), int64(8), int64(9),
			int64(10), int64(11), int64(12), int64(13), nil, t0, t0, t0,
			int64(14), int64(15), int64(16), int64(17), 1.0, 2.0, 3.0, 4.0,
			int64(18), int64(19), int64(20), int64(21), int64(22), int64(23), int64(24), int64(25), t0}))
	f.On("pg_stat_all_tables", func(q pgmotest.Query) pgmotest.Result {
		t.Errorf("TableStats read in the connected database: %q", q.Text)
		return pgmotest.Result{}
	})
	got, err := f.Server().DatabaseRef("appdb").TableStats(t.Context(),
		pgmo.ObjectFilter{Schema: []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: "app"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := pgmo.TableStats{OID: 16400, Schema: "app", Name: "t",
		SequentialScans: 1, LastSequentialScan: t0, SequentialTuplesRead: 2, IndexScans: 3, LastIndexScan: t0, IndexTuplesFetched: 4,
		TuplesInserted: 5, TuplesUpdated: 6, TuplesDeleted: 7, TuplesHOTUpdated: 8, TuplesNewPageUpdated: 9,
		LiveTuples: 10, DeadTuples: 11, ModifiedSinceAnalyze: 12, InsertedSinceVacuum: 13,
		LastAutovacuum: t0, LastAnalyze: t0, LastAutoanalyze: t0,
		VacuumCount: 14, AutovacuumCount: 15, AnalyzeCount: 16, AutoanalyzeCount: 17,
		VacuumTime: ms, AutovacuumTime: 2 * ms, AnalyzeTime: 3 * ms, AutoanalyzeTime: 4 * ms,
		HeapBlocksRead: 18, HeapBlocksHit: 19, IndexBlocksRead: 20, IndexBlocksHit: 21,
		ToastBlocksRead: 22, ToastBlocksHit: 23, ToastIndexBlocksRead: 24, ToastIndexBlocksHit: 25, SampledAt: t0}
	if len(got) != 1 {
		t.Fatalf("%d rows", len(got))
	}
	x := *got[0]
	for _, p := range []*time.Time{&x.LastSequentialScan, &x.LastIndexScan, &x.LastAutovacuum, &x.LastAnalyze, &x.LastAutoanalyze, &x.SampledAt} {
		if !p.Equal(t0) {
			t.Errorf("a time is %v, want %v", *p, t0)
		}
		*p = t0
	}
	if x != want {
		t.Errorf("stats = %+v\nwant    %+v", x, want)
	}
	q := other.Queries()[len(other.Queries())-1]
	if !strings.Contains(q.Text, "n.nspname = $1") || q.Arg(0) != "app" {
		t.Errorf("filter not pushed: %q %v", q.Text, q.Args)
	}
}

// Progress reads the six views in the given database and fills every kind.
func TestProgressFillsEveryKind(t *testing.T) {
	ms := time.Millisecond
	target := []any{int32(42), uint32(5), "app", uint32(16400), "app", "t", false}
	targetTypes := types(one(pgtype.Int4OID), one(pgtype.OIDOID), txt(1), one(pgtype.OIDOID), txt(2), one(pgtype.BoolOID))
	f := pgmotest.New(t)
	other := f.Database("appdb")
	other.On("pg_stat_progress_vacuum", rowsOf(types(targetTypes, txt(1), i8(10), f8(1)),
		slices.Concat(target, []any{"scanning heap", int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), int64(7), int64(8), int64(9), int64(10), 11.0})))
	other.On("pg_stat_progress_analyze", rowsOf(types(targetTypes, txt(1), i8(6), one(pgtype.OIDOID), f8(1)),
		slices.Concat(target, []any{"computing statistics", int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), uint32(16401), 7.0})))
	other.On("pg_stat_progress_create_index", rowsOf(types(targetTypes, one(pgtype.OIDOID), txt(3), i8(2), one(pgtype.Int4OID), i8(6)),
		slices.Concat(target, []any{uint32(16402), "t_pkey", "REINDEX", "building index", int64(1), int64(2), int32(43),
			int64(3), int64(4), int64(5), int64(6), int64(7), int64(8)})))
	other.On("pg_stat_progress_repack", rowsOf(types(targetTypes, txt(2), one(pgtype.OIDOID), i8(6)),
		slices.Concat(target, []any{"REPACK", "catch-up", uint32(0), int64(1), int64(2), int64(3), int64(4), int64(5), int64(6)})))
	other.On("pg_stat_progress_copy", rowsOf(types(targetTypes, txt(2), i8(5)),
		slices.Concat(target, []any{"COPY FROM", "PIPE", int64(1), int64(2), int64(3), int64(4), int64(5)})))
	other.On("pg_stat_progress_basebackup", rowsOf(types(one(pgtype.Int4OID), txt(1), i8(4), one(pgtype.BoolOID)),
		[]any{int32(44), "", int64(0), int64(0), int64(0), int64(0), true}))

	p, err := f.Server().DatabaseRef("appdb").Progress(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pt := pgmo.ProgressTarget{PID: 42, DatabaseOID: 5, Database: "app", RelationOID: 16400, RelationSchema: "app", RelationName: "t"}
	if len(p.Vacuum) != 1 || *p.Vacuum[0] != (pgmo.VacuumProgress{ProgressTarget: pt, Phase: "scanning heap",
		HeapBlocksTotal: 1, HeapBlocksScanned: 2, HeapBlocksVacuumed: 3, IndexVacuumCount: 4, DeadItemIDs: 5,
		MaxDeadTuples: 6, MaxDeadTupleBytes: 7, DeadTupleBytes: 8, IndexesTotal: 9, IndexesProcessed: 10, DelayTime: 11 * ms}) {
		t.Errorf("vacuum = %+v", p.Vacuum)
	}
	if len(p.Analyze) != 1 || *p.Analyze[0] != (pgmo.AnalyzeProgress{ProgressTarget: pt, Phase: "computing statistics",
		SampleBlocksTotal: 1, SampleBlocksScanned: 2, ExtendedStatsTotal: 3, ExtendedStatsComputed: 4,
		ChildTablesTotal: 5, ChildTablesDone: 6, CurrentChildTableOID: 16401, DelayTime: 7 * ms}) {
		t.Errorf("analyze = %+v", p.Analyze)
	}
	if len(p.CreateIndex) != 1 || *p.CreateIndex[0] != (pgmo.CreateIndexProgress{ProgressTarget: pt, IndexOID: 16402, IndexName: "t_pkey",
		Command: "REINDEX", Phase: "building index", LockersTotal: 1, LockersDone: 2, CurrentLockerPID: 43,
		BlocksTotal: 3, BlocksDone: 4, TuplesTotal: 5, TuplesDone: 6, PartitionsTotal: 7, PartitionsDone: 8}) {
		t.Errorf("create index = %+v", p.CreateIndex)
	}
	if len(p.Cluster) != 1 || *p.Cluster[0] != (pgmo.ClusterProgress{ProgressTarget: pt, Command: "REPACK", Phase: "catch-up",
		HeapTuplesScanned: 1, HeapTuplesWritten: 2, HeapTuplesDeleted: 3, HeapBlocksTotal: 4, HeapBlocksScanned: 5, IndexRebuildCount: 6}) {
		t.Errorf("cluster = %+v", p.Cluster)
	}
	if len(p.Copy) != 1 || *p.Copy[0] != (pgmo.CopyProgress{ProgressTarget: pt, Command: "COPY FROM", Type: "PIPE",
		BytesProcessed: 1, BytesTotal: 2, TuplesProcessed: 3, TuplesExcluded: 4, TuplesSkipped: 5}) {
		t.Errorf("copy = %+v", p.Copy)
	}
	if len(p.BaseBackup) != 1 || *p.BaseBackup[0] != (pgmo.BaseBackupProgress{PID: 44, DetailsHidden: true}) {
		t.Errorf("base backup = %+v", p.BaseBackup)
	}
	if n := len(other.Queries()); n != 6 {
		t.Errorf("%d statements in appdb, want 6", n)
	}
}

// pg_stat_lock and pg_stat_autovacuum_scores are 19's: refused before anything
// is sent on 18.
func TestStatsRefusedBefore19(t *testing.T) {
	f := pgmotest.New(t)
	f.Version = pgmo.PostgreSQL18
	s := f.Server()
	_, locks := s.LockStats(t.Context())
	_, scores := s.DatabaseRef("app").AutovacuumScores(t.Context(), pgmo.ObjectFilter{})
	_, score := s.DatabaseRef("app").TableRef("app", "t").AutovacuumScore(t.Context())
	for name, err := range map[string]error{"LockStats": locks, "AutovacuumScores": scores, "AutovacuumScore": score} {
		if !errors.Is(err, pgmo.ErrUnsupportedVersion) {
			t.Errorf("%s on 18: %v, want ErrUnsupportedVersion", name, err)
		}
	}
	for _, q := range f.Queries() {
		if strings.Contains(q.Text, "pg_stat_") {
			t.Errorf("sent %q", q.Text)
		}
	}
}

// Every LockStats and AutovacuumScore field is filled from its own column; the
// scores are read in their own database, filtered there.
func TestLockStatsAndScoresFillEveryField(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.Local)
	f := pgmotest.New(t)
	f.On("pg_stat_lock", rowsOf(types(txt(1), i8(1), f8(1), i8(1), tz(2)), []any{"relation", int64(1), 2.5, int64(3), t0, t0.Add(time.Hour)}))
	locks, err := f.Server().LockStats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := (pgmo.LockStats{LockType: "relation", Waits: 1, WaitTime: 2500 * time.Microsecond, FastPathExceeded: 3,
		StatsReset: t0, SampledAt: t0.Add(time.Hour)}); len(locks) != 1 || *locks[0] != want {
		t.Errorf("locks = %+v, want %+v", *locks[0], want)
	}

	other := f.Database("appdb")
	other.On("pg_stat_autovacuum_scores", rowsOf(types(one(pgtype.OIDOID), txt(2), f8(6), repeat(3, pgtype.BoolOID), tz(1)),
		[]any{uint32(16400), "app", "t", 1.5, 0.1, 0.2, 1.5, 0.3, 0.4, true, false, true, t0}))
	scores, err := f.Server().DatabaseRef("appdb").AutovacuumScores(t.Context(),
		pgmo.ObjectFilter{Schema: []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: "app"}}})
	if err != nil {
		t.Fatal(err)
	}
	if want := (pgmo.AutovacuumScore{OID: 16400, Schema: "app", Name: "t", Score: 1.5, XID: 0.1, MultiXactID: 0.2, Vacuum: 1.5,
		VacuumInsert: 0.3, Analyze: 0.4, NeedsVacuum: true, ForWraparound: true, SampledAt: t0}); len(scores) != 1 || *scores[0] != want {
		t.Errorf("scores = %+v, want %+v", *scores[0], want)
	}
	q := other.Queries()[len(other.Queries())-1]
	if !strings.Contains(q.Text, "n.nspname = $1") || q.Arg(0) != "app" {
		t.Errorf("filter not pushed: %q %v", q.Text, q.Args)
	}
}
