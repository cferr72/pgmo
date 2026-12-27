//go:build livedb

package pgmo

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// TestLiveScriptIndexPartitionIndexes: DROP and CREATE of a partitioned table's
// plain index leaves partitions their own indexes and keys like it, beside
// their copies of it.
func TestLiveScriptIndexPartitionIndexes(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`,
		`CREATE TABLE public.p (a integer NOT NULL, b integer) PARTITION BY LIST (a)`,
		`CREATE TABLE public.p1 PARTITION OF public.p FOR VALUES IN (1)`,
		`CREATE TABLE public.mid PARTITION OF public.p FOR VALUES IN (2, 3) PARTITION BY LIST (a)`,
		`CREATE TABLE "A a"."L l" PARTITION OF public.mid FOR VALUES IN (2)`,
		`CREATE TABLE public.p3 PARTITION OF public.mid FOR VALUES IN (3)`,
		`CREATE TABLE public.p4 (b integer, a integer NOT NULL)`,
		`ALTER TABLE public.p ATTACH PARTITION public.p4 FOR VALUES IN (4)`,
		`CREATE TABLE public.bare PARTITION OF public.p FOR VALUES IN (5)`,
		// A key of the partition's own.
		`CREATE UNIQUE INDEX uq ON public.p (a) WITH (fillfactor = 80)`,
		`COMMENT ON INDEX public.uq IS 'top'`,
		`ALTER TABLE public.p REPLICA IDENTITY USING INDEX uq`,
		`ALTER TABLE public.p1 ADD CONSTRAINT mine UNIQUE (a)`,
		`ALTER TABLE public.p4 ADD CONSTRAINT p4pk PRIMARY KEY (a)`,
		`ALTER INDEX public.p1_a_idx SET (fillfactor = 50)`,
		`COMMENT ON INDEX public.p1_a_idx IS 'copy'`,
		`ALTER INDEX public.p1_a_idx RENAME TO "C c"`,
		`ALTER TABLE public.p1 REPLICA IDENTITY USING INDEX "C c"`,
		// A plain one, in another order, on a leaf alone.
		`CREATE INDEX plain ON public.p (b) INCLUDE (a)`,
		`CREATE INDEX deep ON "A a"."L l" (b DESC) INCLUDE (a)`,
		`COMMENT ON INDEX "A a".deep IS 'own'`,
		`ALTER TABLE "A a"."L l" CLUSTER ON "L l_b_a_idx"`,
		// One on a partition itself partitioned, whose own copies stay.
		`CREATE INDEX expr ON public.p ((a + b)) WHERE b > 0`,
		`CREATE INDEX midown ON public.mid ((a + b)) WHERE b > 0`,
		`ALTER INDEX public.bare_expr_idx ALTER COLUMN 1 SET STATISTICS 7`,
		// None like it: another predicate, another method.
		`CREATE INDEX unlike ON public.p (b)`,
		`CREATE INDEX partial ON public.p1 (b) WHERE b > 0`,
		`CREATE INDEX hashed ON public.p1 USING hash (b)`,
		`CREATE UNIQUE INDEX uniq ON public.p1 (b)`)
	state := func() []string { return partitionIndexState(t, l) }
	bare := DefaultScriptOptions()
	bare.SchemaQualify = false
	want := state()
	for _, x := range []struct {
		index string
		apart bool
	}{{"uq", true}, {"plain", true}, {"expr", true}, {"unlike", false}} {
		for _, o := range []ScriptOptions{DefaultScriptOptions(), bare} {
			o.Verb = ScriptDropAndCreate
			s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptIndex(l.ctx, "public", "p", x.index)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(s, "ATTACH PARTITION"); got != x.apart {
				t.Errorf("%s: made apart %v, want %v\n%s", x.index, got, x.apart, s)
			}
			if _, err := l.conn.Exec(l.ctx, s); err != nil {
				t.Fatalf("%s: %v\n%s", x.index, err, s)
			}
			if got := state(); !slices.Equal(got, want) {
				t.Fatalf("%s:\ngot  %s\nwant %s\n%s", x.index, strings.Join(got, "\n     "), strings.Join(want, "\n     "), s)
			}
		}
	}
}

// partitionIndexState is what the indexes of the schemas public and "A a" are.
func partitionIndexState(t *testing.T, l *liveScripter) []string {
	t.Helper()
	rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s: %s of %s key=%s valid=%s ri=%s cl=%s %s %s', c.oid::pg_catalog.regclass, pg_catalog.pg_get_indexdef(c.oid),
			h.inhparent::pg_catalog.regclass, co.conname, i.indisvalid, i.indisreplident, i.indisclustered,
			(SELECT pg_catalog.array_agg(a.attstattarget ORDER BY a.attnum) FROM pg_catalog.pg_attribute a WHERE a.attrelid = c.oid),
			pg_catalog.obj_description(c.oid, 'pg_class')) COLLATE "C"
		FROM pg_catalog.pg_index i
		JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
		LEFT JOIN pg_catalog.pg_constraint co ON co.conindid = c.oid AND co.conrelid = i.indrelid
		LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = c.oid
		WHERE c.relnamespace::pg_catalog.regnamespace::pg_catalog.text IN ('public', '"A a"') ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestLiveScriptIndexPartitionState: DROP and CREATE of a partitioned table's
// plain index restates what its partitions' copies have of their own.
func TestLiveScriptIndexPartitionState(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`,
		`CREATE TABLE public.p (a integer NOT NULL, b integer, c integer) PARTITION BY LIST (a)`,
		`CREATE TABLE public.p1 PARTITION OF public.p FOR VALUES IN (1)`,
		`CREATE TABLE public.mid PARTITION OF public.p FOR VALUES IN (2, 3) PARTITION BY LIST (a)`,
		`CREATE TABLE "A a"."L l" PARTITION OF public.mid FOR VALUES IN (2)`,
		`CREATE TABLE public.p3 PARTITION OF public.mid FOR VALUES IN (3)`,
		`CREATE TABLE public.bare PARTITION OF public.p FOR VALUES IN (5)`,
		`CREATE UNIQUE INDEX uq ON public.p (a) WITH (fillfactor = 80)`,
		`ALTER INDEX public.p1_a_idx RENAME TO "C c"`,
		`ALTER INDEX public."C c" SET (fillfactor = 50)`,
		`COMMENT ON INDEX public."C c" IS 'copy'`,
		`ALTER TABLE public.p1 REPLICA IDENTITY USING INDEX "C c"`,
		`ALTER INDEX public.p3_a_idx RESET (fillfactor)`,
		`ALTER TABLE "A a"."L l" CLUSTER ON "L l_a_idx"`,
		`COMMENT ON INDEX public.mid_a_idx IS 'middle'`,
		`CREATE INDEX expr ON public.p ((a + b))`,
		`ALTER INDEX public.p3_expr_idx ALTER COLUMN 1 SET STATISTICS 7`,
		// What the server cannot give a copy: a partitioned one's parameters,
		// and another order.
		`CREATE INDEX stored ON public.p (b) INCLUDE (a)`,
		`DROP INDEX public.stored`,
		`CREATE INDEX midstored ON public.mid (b) INCLUDE (a) WITH (fillfactor = 60)`,
		`CREATE INDEX stored ON public.p (b) INCLUDE (a)`,
		`CREATE INDEX sorted ON ONLY public.p (b)`,
		`CREATE INDEX down1 ON public.p1 (b DESC)`,
		`CREATE INDEX midsorted ON public.mid (b)`,
		`CREATE INDEX baresorted ON public.bare (b)`,
		`ALTER INDEX public.sorted ATTACH PARTITION public.down1`,
		`ALTER INDEX public.sorted ATTACH PARTITION public.midsorted`,
		`ALTER INDEX public.sorted ATTACH PARTITION public.baresorted`,
		`CREATE INDEX same ON public.p (c)`)
	bare := DefaultScriptOptions()
	bare.SchemaQualify = false
	want := partitionIndexState(t, l)
	for _, x := range []struct {
		index         string
		blocks, apart bool
	}{{"uq", true, false}, {"expr", true, false}, {"stored", false, true}, {"sorted", false, true}, {"same", false, false}} {
		for _, o := range []ScriptOptions{DefaultScriptOptions(), bare} {
			o.Verb = ScriptDropAndCreate
			s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptIndex(l.ctx, "public", "p", x.index)
			if err != nil {
				t.Fatal(err)
			}
			if blocks, apart := strings.Contains(s, "DO $"), strings.Contains(s, "ATTACH PARTITION"); blocks != x.blocks || apart != x.apart {
				t.Errorf("%s: restated %v, made apart %v, want %v, %v\n%s", x.index, blocks, apart, x.blocks, x.apart, s)
			}
			if _, err := l.conn.Exec(l.ctx, s); err != nil {
				t.Fatalf("%s: %v\n%s", x.index, err, s)
			}
			if got := partitionIndexState(t, l); !slices.Equal(got, want) {
				t.Errorf("%s:\ngot  %s\nwant %s\n%s", x.index, strings.Join(got, "\n     "), strings.Join(want, "\n     "), s)
			}
		}
	}
}

// TestLiveScriptIndexPartitionKeys: DROP and CREATE of a partitioned table's
// plain index drops the partitions' own keys attached to it, which DROP INDEX
// refuses to, and puts them back.
func TestLiveScriptIndexPartitionKeys(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`,
		`CREATE TABLE public.p (a integer NOT NULL, b integer) PARTITION BY LIST (a)`,
		`CREATE TABLE public.p1 PARTITION OF public.p FOR VALUES IN (1)`,
		`CREATE TABLE public.mid PARTITION OF public.p FOR VALUES IN (2, 3) PARTITION BY LIST (a)`,
		`CREATE TABLE "A a"."L l" PARTITION OF public.mid FOR VALUES IN (2)`,
		`CREATE TABLE public.p4 PARTITION OF public.p FOR VALUES IN (4) PARTITION BY LIST (a)`,
		`CREATE TABLE public.p41 PARTITION OF public.p4 FOR VALUES IN (4)`,
		`CREATE TABLE public.bare PARTITION OF public.p FOR VALUES IN (5)`,
		`ALTER TABLE public.p1 ADD CONSTRAINT "K k" UNIQUE (a) INCLUDE (b) WITH (fillfactor = 50) DEFERRABLE INITIALLY DEFERRED`,
		`COMMENT ON CONSTRAINT "K k" ON public.p1 IS 'key'`,
		`COMMENT ON INDEX public."K k" IS 'its index'`,
		`ALTER TABLE public.p1 CLUSTER ON "K k"`,
		// A partitioned one, with a copy of its own below.
		`ALTER TABLE public.mid ADD CONSTRAINT midkey UNIQUE (a) INCLUDE (b)`,
		`COMMENT ON CONSTRAINT "L l_a_b_key" ON "A a"."L l" IS 'below'`,
		// One below a plain copy.
		`ALTER TABLE public.p41 ADD CONSTRAINT deep PRIMARY KEY (a) INCLUDE (b)`,
		`CREATE UNIQUE INDEX uq ON public.p (a) INCLUDE (b)`,
		// Another like it, attached to none.
		`ALTER TABLE public.p1 ADD CONSTRAINT other UNIQUE (a) INCLUDE (b)`)
	state := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s on %s: %s local=%s inherited=%s %s', conname, conrelid::pg_catalog.regclass,
				pg_catalog.pg_get_constraintdef(oid), conislocal, coninhcount, pg_catalog.obj_description(oid, 'pg_constraint')) COLLATE "C"
			FROM pg_catalog.pg_constraint WHERE connamespace::pg_catalog.regnamespace::pg_catalog.text IN ('public', '"A a"') ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return append(partitionIndexState(t, l), keys...)
	}
	bare, cascade := DefaultScriptOptions(), DefaultScriptOptions()
	bare.SchemaQualify, bare.IfExists = false, true
	cascade.Cascade, cascade.IfExists = true, true
	want := state()
	for k, o := range []ScriptOptions{DefaultScriptOptions(), bare, cascade, DefaultScriptOptions()} {
		if k == 3 { // the attached ones alone
			l.exec(l.conn, `ALTER TABLE public.p1 DROP CONSTRAINT other`)
			want = state()
		}
		o.Verb = ScriptDropAndCreate
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptIndex(l.ctx, "public", "p", "uq")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.conn.Exec(l.ctx, s); err != nil {
			t.Errorf("%v\n%s", err, s)
		}
		if got := state(); !slices.Equal(got, want) {
			t.Fatalf("\ngot  %s\nwant %s\n%s", strings.Join(got, "\n     "), strings.Join(want, "\n     "), s)
		}
	}

	// What else needs one keeps it: nothing is dropped, but with CASCADE, and
	// then that is.
	for _, x := range []struct{ create, drop, detail string }{
		{`CREATE TABLE public.f (a integer REFERENCES public.p41)`, `DROP TABLE IF EXISTS public.f`, "constraint f_a_fkey on table"},
		{`CREATE VIEW public.v AS SELECT a, b FROM public.p41 GROUP BY a`, `DROP VIEW IF EXISTS public.v`, "view"},
	} {
		l.exec(l.conn, x.create)
		o := DefaultScriptOptions()
		o.Verb = ScriptDropAndCreate
		before := state()
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptIndex(l.ctx, "public", "p", "uq")
		if err != nil {
			t.Fatal(err)
		}
		_, err = l.conn.Exec(l.ctx, s)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "2BP01" || !strings.Contains(pgErr.Detail, x.detail) {
			t.Errorf("%s: got %v, want 2BP01\n%s", x.create, err, s)
		}
		if got := state(); !slices.Equal(got, before) {
			t.Errorf("%s:\ngot  %s\nwant %s", x.create, strings.Join(got, "\n     "), strings.Join(before, "\n     "))
		}
		o.Cascade = true
		if s, err = NewScripter(l.s.DatabaseRef(l.db), o).ScriptIndex(l.ctx, "public", "p", "uq"); err != nil {
			t.Fatal(err)
		}
		if _, err := l.conn.Exec(l.ctx, s); err != nil {
			t.Errorf("%s: with CASCADE: %v\n%s", x.create, err, s)
		}
		l.exec(l.conn, x.drop)
		if got := state(); !slices.Equal(got, want) {
			t.Errorf("%s: with CASCADE:\ngot  %s\nwant %s", x.create, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
		}
	}
}
