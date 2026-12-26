//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo/pgsql"
)

// TestLiveStatistics does known work on a throwaway schema — rows inserted,
// updated and deleted, a sequential and an index scan, a sequence advanced,
// a CHECKPOINT — and checks the cumulative statistics reads count it; then
// holds a COPY FROM STDIN open and checks Progress reports it, named from
// the connected database. P6.2.
func TestLiveStatistics(t *testing.T) {
	admin, ctx, done := liveDB(t)
	t.Cleanup(done)
	schema := fmt.Sprintf("pgmo_live_stats_%d", time.Now().UnixNano())
	qs := pgsql.QuoteIdent(schema)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+qs+"; CREATE TABLE "+qs+".t (id integer PRIMARY KEY, v integer); "+
		"CREATE TABLE "+qs+".c (v text); CREATE SEQUENCE "+qs+".s"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+qs+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})

	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, ApplicationName: "pgmo - live statistics"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	num := int(s.Version())

	walBefore, err := s.WALStats(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// The work, on one connection, whose counts it then flushes at once
	// rather than when it next idles (up to 10 s later).
	c, err := pgx.Connect(ctx, *liveConnString)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	for _, stmt := range []string{
		"INSERT INTO " + qs + ".t SELECT g, g FROM pg_catalog.generate_series(1, 100) g",
		"UPDATE " + qs + ".t SET v = -v WHERE id <= 10",
		"DELETE FROM " + qs + ".t WHERE id > 95",
		"SET enable_indexscan = off; SET enable_bitmapscan = off; SELECT pg_catalog.count(*) FROM " + qs + ".t; RESET ALL",
		"SET enable_seqscan = off; SELECT v FROM " + qs + ".t WHERE id = 7; RESET ALL",
		"SELECT pg_catalog.nextval('" + schema + ".s')",
		"SELECT pg_catalog.pg_stat_force_next_flush()",
	} {
		if _, err := c.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	only := ObjectFilter{Schema: []TextCriterion{{Op: TextEquals, Value: pgsql.QuoteIdent(schema)}}}
	var tbl *TableStats
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		ts, err := s.DatabaseRef(s.CurrentDatabase()).TableStats(ctx, only)
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(ts, func(x *TableStats) bool { return x.Name == "t" }); i >= 0 && ts[i].TuplesDeleted == 5 {
			tbl = ts[i]
			if len(ts) != 2 {
				t.Errorf("%d tables in %s, want t and c", len(ts), schema)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the work on %s.t never showed in TableStats: %v", schema, ts)
		}
	}
	if tbl.Schema != schema || tbl.OID == 0 || tbl.TuplesInserted != 100 || tbl.TuplesUpdated != 10 ||
		tbl.LiveTuples != 95 || tbl.DeadTuples != 15 || tbl.SequentialScans < 1 || tbl.IndexScans < 1 ||
		tbl.HeapBlocksHit+tbl.HeapBlocksRead == 0 || tbl.IndexBlocksHit+tbl.IndexBlocksRead == 0 || tbl.SampledAt.IsZero() {
		t.Errorf("table stats = %+v", *tbl)
	}
	if atLeast(num, PostgreSQL16) == tbl.LastSequentialScan.IsZero() || atLeast(num, PostgreSQL16) == tbl.LastIndexScan.IsZero() {
		t.Errorf("on %d: last scans %v, %v", num, tbl.LastSequentialScan, tbl.LastIndexScan)
	}

	xs, err := s.DatabaseRef(s.CurrentDatabase()).IndexStats(ctx, only)
	if err != nil {
		t.Fatal(err)
	}
	if len(xs) != 1 || xs[0].Name != "t_pkey" || xs[0].Table != "t" || xs[0].TableOID != tbl.OID || xs[0].Scans < 1 ||
		xs[0].TuplesRead < 1 || xs[0].BlocksHit+xs[0].BlocksRead == 0 || atLeast(num, PostgreSQL16) == xs[0].LastScan.IsZero() {
		t.Errorf("index stats = %+v", xs)
	}
	ss, err := s.DatabaseRef(s.CurrentDatabase()).SequenceStats(ctx, only)
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 || ss[0].Name != "s" || ss[0].BlocksHit+ss[0].BlocksRead == 0 {
		t.Errorf("sequence stats = %+v", ss)
	}

	ds, err := s.DatabaseStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ds) == 0 || ds[0].DatabaseOID != 0 || ds[0].Database != "" {
		t.Errorf("the shared catalogs' row is not first: %+v", ds)
	}
	if i := slices.IndexFunc(ds, func(d *DatabaseStats) bool { return d.Database == s.CurrentDatabase() }); i < 0 {
		t.Errorf("no row for %q", s.CurrentDatabase())
	} else if d := ds[i]; d.Backends < 2 || d.XactCommit == 0 || d.TuplesInserted < 100 || d.Sessions == 0 ||
		d.SessionTime == 0 || d.SampledAt.IsZero() {
		t.Errorf("database stats = %+v", *d)
	}

	ios, err := s.IOStats(ctx)
	switch {
	case before(num, PostgreSQL16):
		if !errors.Is(err, ErrUnsupportedVersion) {
			t.Errorf("IOStats on %d: %v, want ErrUnsupportedVersion", num, err)
		}
	case err != nil:
		t.Fatal(err)
	default:
		i := slices.IndexFunc(ios, func(x *IOStats) bool {
			return x.BackendType == "client backend" && x.Object == "relation" && x.Context == "normal"
		})
		if i < 0 || ios[i].Hits == 0 || ios[i].SampledAt.IsZero() {
			t.Fatalf("no client backend relation I/O with hits: %+v", ios)
		}
		// Before 18 the bytes are the count times the block size; 18
		// counts them, and a read may combine several blocks
		// (io_combine_limit).
		for _, x := range ios {
			if x.Object != "relation" {
				continue
			}
			if exact := x.ReadBytes == x.Reads*8192; before(num, PostgreSQL18) && !exact || x.ReadBytes < x.Reads*8192 {
				t.Errorf("%s/%s/%s: %d reads, %d bytes", x.BackendType, x.Object, x.Context, x.Reads, x.ReadBytes)
			}
		}
	}

	walAfter, err := s.WALStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if walAfter.Records <= walBefore.Records || walAfter.Bytes <= walBefore.Bytes || !walAfter.SampledAt.After(walBefore.SampledAt) {
		t.Errorf("WAL before %+v, after %+v", *walBefore, *walAfter)
	}
	if _, err := s.BgWriterStats(ctx); err != nil {
		t.Error(err)
	}
	if _, err := s.ArchiverStats(ctx); err != nil {
		t.Error(err)
	}
	cpBefore, err := s.CheckpointerStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, "CHECKPOINT"); err != nil {
		t.Logf("CHECKPOINT refused (%v): the checkpointer's counters are read but not checked", err)
	} else {
		cpAfter, err := s.CheckpointerStats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if cpAfter.Requested <= cpBefore.Requested || (atLeast(num, PostgreSQL18) && cpAfter.Done <= cpBefore.Done) ||
			cpAfter.BuffersWritten < cpBefore.BuffersWritten || !cpAfter.SampledAt.After(cpBefore.SampledAt) {
			t.Errorf("checkpointer before %+v, after %+v", *cpBefore, *cpAfter)
		}
	}

	// A COPY FROM STDIN held open: the server has the bytes sent so far.
	// It counts a row only once it parses past it, so TuplesProcessed is not
	// checked — the bytes are what a waiting COPY shows.
	r, w := io.Pipe()
	copied := make(chan error, 1)
	var copyPID int
	if err := c.QueryRow(ctx, "SELECT pg_catalog.pg_backend_pid()").Scan(&copyPID); err != nil {
		t.Fatal(err)
	}
	go func() {
		_, err := c.PgConn().CopyFrom(ctx, r, "COPY "+qs+".c FROM STDIN")
		copied <- err
	}()
	finished := false
	t.Cleanup(func() { // before c closes: end the COPY first on a failure
		if !finished {
			w.CloseWithError(errors.New("test failed"))
			<-copied
		}
	})
	if _, err := w.Write([]byte("a\nb\nc\n")); err != nil {
		t.Fatal(err)
	}
	for _, read := range []struct {
		name string
		read func(context.Context) (*Progress, error)
	}{{"Server", s.Progress}, {"Database", s.DatabaseRef(s.CurrentDatabase()).Progress}} {
		var cp *CopyProgress
		for deadline := time.Now().Add(10 * time.Second); cp == nil; time.Sleep(50 * time.Millisecond) {
			p, err := read.read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if i := slices.IndexFunc(p.Copy, func(x *CopyProgress) bool { return x.PID == copyPID && x.BytesProcessed == 6 }); i >= 0 {
				cp = p.Copy[i]
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s.Progress: the COPY of %d never showed 6 bytes: %+v", read.name, copyPID, p.Copy)
			}
		}
		if cp.Command != "COPY FROM" || cp.Type != "PIPE" || cp.RelationSchema != schema || cp.RelationName != "c" ||
			cp.RelationOID == 0 || cp.Database != s.CurrentDatabase() || cp.DatabaseOID == 0 || cp.BytesTotal != 0 || cp.DetailsHidden {
			t.Errorf("%s.Progress: copy = %+v", read.name, *cp)
		}
	}

	// A role that may not see the COPY's session sees its PID and database
	// alone.
	weak := schema + "_weak"
	if _, err := admin.Exec(ctx, "CREATE ROLE "+pgsql.QuoteIdent(weak)+" NOLOGIN"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP ROLE "+pgsql.QuoteIdent(weak)); err != nil {
			t.Errorf("drop role: %v", err)
		}
	})
	err = s.InTransaction(ctx, func(ctx context.Context) error {
		if _, err := s.on(ctx).Exec(ctx, "SET LOCAL ROLE "+pgsql.QuoteIdent(weak)); err != nil {
			return err
		}
		p, err := s.Progress(ctx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(p.Copy, func(x *CopyProgress) bool { return x.PID == copyPID })
		if i < 0 {
			t.Errorf("the COPY is not listed for %s", weak)
		} else if x := p.Copy[i]; !x.DetailsHidden || x.Database != s.CurrentDatabase() || x.RelationOID != 0 ||
			x.Command != "" || x.BytesProcessed != 0 {
			t.Errorf("the COPY as seen by %s = %+v, want its details hidden", weak, *x)
		}
		return errors.New("roll back")
	})
	if err == nil || err.Error() != "roll back" {
		t.Fatalf("InTransaction as %s: %v", weak, err)
	}

	w.Close()
	finished = true
	if err := <-copied; err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := c.QueryRow(ctx, "SELECT pg_catalog.count(*) FROM "+qs+".c").Scan(&rows); err != nil || rows != 3 {
		t.Errorf("copied %d rows (%v), want 3", rows, err)
	}
}

// TestLiveClusterProgress holds a rewrite in its index build, whose expression
// sleeps, and checks Progress reports it under its own command: VACUUM FULL,
// and from 19 REPACK, which pg_stat_progress_cluster calls VACUUM FULL too.
func TestLiveClusterProgress(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE TABLE public.t (a integer)`,
		`INSERT INTO public.t VALUES (1), (2)`,
		`CREATE FUNCTION public.slow(integer) RETURNS integer IMMUTABLE LANGUAGE plpgsql AS 'BEGIN RETURN $1; END'`,
		`CREATE INDEX i ON public.t (public.slow(a))`,
		`CREATE OR REPLACE FUNCTION public.slow(integer) RETURNS integer IMMUTABLE LANGUAGE plpgsql AS 'BEGIN PERFORM pg_catalog.pg_sleep(30); RETURN $1; END'`)
	commands := []string{"VACUUM FULL"}
	if l.num >= 190000 {
		commands = append(commands, "REPACK")
	}
	pid := int(l.conn.PgConn().PID())
	for _, command := range commands {
		ctx, cancel := context.WithCancel(l.ctx)
		ran := make(chan error, 1)
		go func() {
			_, err := l.conn.Exec(ctx, command+" public.t")
			ran <- err
		}()
		var got *ClusterProgress
		for deadline := time.Now().Add(10 * time.Second); got == nil && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			p, err := l.s.DatabaseRef(l.db).Progress(l.ctx)
			if err != nil {
				t.Error(err)
				break
			}
			if i := slices.IndexFunc(p.Cluster, func(x *ClusterProgress) bool { return x.PID == pid && x.Phase == "rebuilding index" }); i >= 0 {
				got = p.Cluster[i]
			}
		}
		if got == nil {
			t.Errorf("%s: never seen rebuilding its index", command)
		} else if got.Command != command || got.RelationName != "t" || got.HeapTuplesScanned != 2 || got.HeapTuplesWritten != 2 || got.HeapTuplesDeleted != 0 {
			t.Errorf("%s: %+v", command, *got)
		}
		if _, err := l.admin.Exec(l.ctx, "SELECT pg_catalog.pg_cancel_backend($1)", pid); err != nil {
			t.Error(err)
		}
		if err := <-ran; !IsQueryCanceled(err) {
			t.Errorf("%s: %v, want it cancelled", command, err)
		}
		cancel()
	}
}
