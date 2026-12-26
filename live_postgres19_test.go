//go:build livedb

package pgmo

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// TestLiveRepack runs REPACK in each form (the relation's file replaced, the
// index marked) and holds Table.IdentityIndex to what CONCURRENTLY takes and
// refuses. Before 19 every form is refused by pgmo.
func TestLiveRepack(t *testing.T) {
	l := newLiveScripter(t)
	d := l.s.DatabaseRef(l.db)
	l.exec(l.conn,
		`CREATE TABLE public.pk (a integer PRIMARY KEY, b integer)`,
		`INSERT INTO public.pk SELECT g, -g FROM pg_catalog.generate_series(1, 1000) g`,
		`CREATE INDEX pk_b ON public.pk (b)`,
		`CREATE TABLE public.nopk (a integer)`,
		`CREATE TABLE public.deferred (a integer PRIMARY KEY DEFERRABLE)`,
		`CREATE TABLE public.chosen (a integer NOT NULL)`,
		`CREATE UNIQUE INDEX chosen_a ON public.chosen (a)`,
		`ALTER TABLE public.chosen REPLICA IDENTITY USING INDEX chosen_a`,
		`CREATE TABLE public.dropped (a integer NOT NULL)`,
		`CREATE UNIQUE INDEX dropped_a ON public.dropped (a)`,
		`ALTER TABLE public.dropped REPLICA IDENTITY USING INDEX dropped_a`,
		`DROP INDEX public.dropped_a`,
		`CREATE TABLE public.whole (a integer PRIMARY KEY)`,
		`ALTER TABLE public.whole REPLICA IDENTITY FULL`,
		`CREATE TABLE public.none (a integer PRIMARY KEY)`,
		`ALTER TABLE public.none REPLICA IDENTITY NOTHING`,
		`CREATE MATERIALIZED VIEW public.mv AS SELECT a FROM public.pk`)

	tables, err := d.Tables(l.ctx, ObjectFilter{Schema: []TextCriterion{{Op: TextEquals, Value: "public"}}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"pk": true, "chosen": true, "nopk": false, "deferred": false, "dropped": false, "whole": false, "none": false}
	if len(tables) != len(want) {
		t.Errorf("%d tables listed, want %d", len(tables), len(want))
	}
	for _, tb := range tables {
		one, err := d.TableByName(l.ctx, tb.Schema, tb.Name)
		if err != nil {
			t.Fatal(err)
		}
		if tb.IdentityIndex != want[tb.Name] || one.IdentityIndex != want[tb.Name] {
			t.Errorf("%s: IdentityIndex %v listed, %v by name, want %v", tb.Name, tb.IdentityIndex, one.IdentityIndex, want[tb.Name])
		}
	}

	if l.num < 190000 {
		if err := d.TableRef("public", "pk").Repack(l.ctx, RepackOptions{}); !errors.Is(err, ErrUnsupportedVersion) {
			t.Errorf("Repack on %d: %v, want ErrUnsupportedVersion", l.num, err)
		}
		return
	}
	for _, tb := range tables {
		if err := tb.Repack(l.ctx, RepackOptions{Concurrently: true}); (err == nil) != tb.IdentityIndex {
			t.Errorf("REPACK (CONCURRENTLY) %s: %v, with IdentityIndex %v", tb.Name, err, tb.IdentityIndex)
		}
	}

	filenode := func(rel string) (n int64) {
		t.Helper()
		if err := l.conn.QueryRow(l.ctx, "SELECT pg_catalog.pg_relation_filenode($1::pg_catalog.text::pg_catalog.regclass)::bigint", rel).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	pk, mv := d.TableRef("public", "pk"), d.MaterializedViewRef("public", "mv")
	for _, c := range []struct {
		name, rel string
		run       func() error
	}{
		{"table", "public.pk", func() error { return pk.Repack(l.ctx, RepackOptions{}) }},
		{"table analyze", "public.pk", func() error { return pk.Repack(l.ctx, RepackOptions{Analyze: true, Columns: []string{"b"}}) }},
		{"table on an index", "public.pk", func() error { return pk.Repack(l.ctx, RepackOptions{Index: "pk_b"}) }},
		{"table on the marked index, concurrently", "public.pk", func() error {
			return pk.Repack(l.ctx, RepackOptions{UsingIndex: true, Analyze: true, Concurrently: true})
		}},
		{"clustered tables", "public.pk", func() error { return d.Repack(l.ctx, RepackOptions{UsingIndex: true}) }},
		{"materialized view", "public.mv", func() error { return mv.Repack(l.ctx, RepackOptions{Analyze: true}) }},
		{"database", "public.nopk", func() error { return d.Repack(l.ctx, RepackOptions{}) }},
	} {
		before := filenode(c.rel)
		if err := c.run(); err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if filenode(c.rel) == before {
			t.Errorf("%s: %s kept its file", c.name, c.rel)
		}
	}
	var first int
	if err := l.conn.QueryRow(l.ctx, "SELECT a FROM public.pk LIMIT 1").Scan(&first); err != nil || first != 1000 {
		t.Errorf("first row after REPACK … USING INDEX pk_b: %d, %v; want 1000", first, err)
	}
}

// TestLiveAutovacuumScoresAndLocks makes a table overdue and holds a lock past
// deadlock_timeout, and reads both back.
func TestLiveAutovacuumScoresAndLocks(t *testing.T) {
	l := newLiveScripter(t)
	if l.num < 190000 {
		t.Skip("pg_stat_autovacuum_scores and pg_stat_lock are PostgreSQL 19's")
	}
	d := l.s.DatabaseRef(l.db)
	l.exec(l.conn,
		// Off, so that no worker gets there first: the scores are computed all
		// the same, and only what it would do is no.
		`CREATE TABLE public.t (a integer) WITH (autovacuum_enabled = off)`,
		`CREATE TABLE public.part (a integer) PARTITION BY RANGE (a)`,
		`INSERT INTO public.t SELECT pg_catalog.generate_series(1, 1000)`,
		`DELETE FROM public.t`,
		`SELECT pg_catalog.pg_stat_force_next_flush()`)
	tb, err := d.TableByName(l.ctx, "public", "t")
	if err != nil {
		t.Fatal(err)
	}
	var score *AutovacuumScore
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if score, err = tb.AutovacuumScore(l.ctx); err != nil {
			t.Fatal(err)
		}
		if score.Vacuum > 1 {
			break
		}
	}
	if score.Vacuum <= 1 || score.Score < score.Vacuum || score.Name != "t" || score.NeedsVacuum || score.NeedsAnalyze || score.SampledAt.IsZero() {
		t.Errorf("score = %+v: want the dead rows past their threshold, autovacuum off", *score)
	}
	// The user's tables alone: the shared catalogs' scores are the whole
	// cluster's doing.
	all, err := d.AutovacuumScores(l.ctx, ObjectFilter{System: new(false)})
	if err != nil || len(all) == 0 || all[0].Name != "t" {
		t.Errorf("AutovacuumScores: %d rows, %v; want public.t first", len(all), err)
	}
	part, err := d.TableByName(l.ctx, "public", "part")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.AutovacuumScore(l.ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("a partitioned table's score: %v, want ErrNotFound", err)
	}

	advisory := func() (s LockStats) {
		t.Helper()
		ls, err := l.s.LockStats(l.ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(ls, func(x *LockStats) bool { return x.LockType == "advisory" })
		if i < 0 {
			t.Fatalf("%d rows, none for advisory", len(ls))
		}
		return *ls[i]
	}
	before := advisory()
	waiter := liveScratchConn(t, l.ctx, l.db)
	l.exec(waiter, `SET deadlock_timeout = '100ms'`)
	l.exec(l.conn, `SELECT pg_catalog.pg_advisory_lock(19)`)
	got := make(chan error, 1)
	go func() {
		_, err := waiter.Exec(l.ctx, `SELECT pg_catalog.pg_advisory_lock(19)`)
		got <- err
	}()
	time.Sleep(500 * time.Millisecond)
	l.exec(l.conn, `SELECT pg_catalog.pg_advisory_unlock(19)`)
	if err := <-got; err != nil {
		t.Fatal(err)
	}
	l.exec(waiter, `SELECT pg_catalog.pg_stat_force_next_flush()`)
	after := before
	for deadline := time.Now().Add(10 * time.Second); after.Waits == before.Waits && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		after = advisory()
	}
	if after.Waits <= before.Waits || after.WaitTime-before.WaitTime < 100*time.Millisecond {
		t.Errorf("advisory waits %d for %v, then %d for %v", before.Waits, before.WaitTime, after.Waits, after.WaitTime)
	}
}

// TestLiveExplainIO reads the I/O figures of a sequential scan.
func TestLiveExplainIO(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn, `CREATE TABLE public.t AS SELECT pg_catalog.generate_series(1, 1000) AS a`)
	r, err := l.s.DatabaseRef(l.db).Explain(l.ctx, "SELECT a FROM public.t", ExplainOptions{Analyze: true, IO: true})
	if before(l.num, PostgreSQL19) {
		if !errors.Is(err, ErrUnsupportedVersion) {
			t.Errorf("IO on %s: %v, want ErrUnsupportedVersion", l.s.Version(), err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	found := false
	var walk func(n *PlanNode)
	walk = func(n *PlanNode) {
		_, ok := n.Properties.Get("I/O Count")
		found = found || ok
		for _, c := range n.Plans {
			walk(c)
		}
	}
	walk(r.Plans[0].Plan)
	if !found {
		t.Error("no node with an I/O Count")
	}
}
