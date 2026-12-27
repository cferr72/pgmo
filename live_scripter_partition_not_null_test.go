//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptPartitionNotNull: the scripts of a partition and of the database
// leave a NOT NULL it only inherits (18+) inherited alone, so that it goes with
// its parent's, and one that is its own too its own.
func TestLiveScriptPartitionNotNull(t *testing.T) {
	l := newLiveScripter(t)
	if l.num < 180000 {
		t.Skip("no NOT NULL constraints before 18")
	}
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`,
		`CREATE EXTENSION file_fdw`,
		`CREATE SERVER files FOREIGN DATA WRAPPER file_fdw`,
		`CREATE TABLE public.p (k integer, a integer NOT NULL, b integer, CONSTRAINT p_pk PRIMARY KEY (k)) PARTITION BY LIST (k)`,
		`CREATE TABLE public.same PARTITION OF public.p FOR VALUES IN (1)`,
		// Attached with names of their own, the default ones and others.
		`CREATE TABLE public.attached (k integer NOT NULL, a integer NOT NULL, b integer NOT NULL)`,
		`ALTER TABLE public.p ATTACH PARTITION public.attached FOR VALUES IN (2)`,
		`COMMENT ON CONSTRAINT attached_a_not_null ON public.attached IS 'inherited'`,
		`CREATE TABLE "A a"."T t" (k integer CONSTRAINT "K k" NOT NULL, a integer CONSTRAINT "N n" NOT NULL DEFAULT 3, b integer,
			CONSTRAINT "O o" UNIQUE (k), CONSTRAINT alike PRIMARY KEY (k))`,
		`ALTER TABLE public.p ATTACH PARTITION "A a"."T t" FOR VALUES IN (3)`,
		// The partition's own too: all of them, or one beside an inherited one.
		`CREATE TABLE public.own PARTITION OF public.p (CONSTRAINT mine NOT NULL a) FOR VALUES IN (4)`,
		`CREATE TABLE public.both (k integer CONSTRAINT bk NOT NULL, a integer CONSTRAINT ba NOT NULL, b integer)`,
		`ALTER TABLE public.p ATTACH PARTITION public.both FOR VALUES IN (5)`,
		`ALTER TABLE public.both ADD CONSTRAINT ba NOT NULL a`,
		`COMMENT ON CONSTRAINT ba ON public.both IS 'both'`,
		// Partitioned, over one with the same name and one with another.
		`CREATE TABLE public.mid (k integer CONSTRAINT mk NOT NULL, a integer CONSTRAINT ma NOT NULL, b integer) PARTITION BY LIST (k)`,
		`CREATE TABLE public.leaf1 PARTITION OF public.mid FOR VALUES IN (6)`,
		`CREATE TABLE public.leaf2 (k integer NOT NULL, a integer NOT NULL, b integer)`,
		`ALTER TABLE public.mid ATTACH PARTITION public.leaf2 FOR VALUES IN (7)`,
		`ALTER TABLE public.p ATTACH PARTITION public.mid FOR VALUES IN (6, 7)`,
		// Under the name the server gives the copy of the parent's key: its own, its
		// own too, and one named as its parent's.
		`CREATE TABLE public.named (k integer CONSTRAINT p_k_not_null NOT NULL, a integer CONSTRAINT p_a_not_null NOT NULL,
			b integer CONSTRAINT named_pkey NOT NULL)`,
		`ALTER TABLE public.p ATTACH PARTITION public.named FOR VALUES IN (8)`,
		`COMMENT ON CONSTRAINT named_pkey ON public.named IS 'named'`,
		`CREATE TABLE public.twice (k integer CONSTRAINT p_k_not_null NOT NULL, a integer CONSTRAINT twice_pkey NOT NULL, b integer)`,
		`ALTER TABLE public.p ATTACH PARTITION public.twice FOR VALUES IN (9)`,
		`ALTER TABLE public.twice ADD CONSTRAINT twice_pkey NOT NULL a`,
		`CREATE TABLE public.up (k integer, a integer CONSTRAINT down_k_key NOT NULL, CONSTRAINT up_k UNIQUE (k)) PARTITION BY LIST (k)`,
		`CREATE TABLE public.down (k integer, a integer CONSTRAINT down_k_key NOT NULL)`,
		`ALTER TABLE public.up ATTACH PARTITION public.down FOR VALUES IN (1)`,
		// Foreign tables.
		`CREATE TABLE public.q (k integer, a integer NOT NULL, b integer NOT NULL) PARTITION BY LIST (k)`,
		`CREATE FOREIGN TABLE public.far (k integer, a integer NOT NULL, b integer CONSTRAINT fb NOT NULL) SERVER files OPTIONS (filename '/dev/null')`,
		`ALTER TABLE public.q ATTACH PARTITION public.far FOR VALUES IN (1)`,
		`ALTER FOREIGN TABLE public.far ADD CONSTRAINT fb NOT NULL b`)
	state := func() []string {
		t.Helper()
		l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
		rows, err := l.conn.Query(l.ctx, `SELECT format('%s.%I %s, local %s, inherited %s: %s', conrelid::regclass, conname,
				pg_get_constraintdef(oid), conislocal, coninhcount, obj_description(oid, 'pg_constraint')) COLLATE "C"
			FROM pg_constraint WHERE conrelid >= 16384 ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := state()
	check := func(what, script string) {
		t.Helper()
		got := state()
		if slices.Equal(got, want) {
			return
		}
		t.Log(script)
		for _, s := range want {
			if !slices.Contains(got, s) {
				t.Errorf("%s: lost %s", what, s)
			}
		}
		for _, s := range got {
			if !slices.Contains(want, s) {
				t.Errorf("%s: made %s", what, s)
			}
		}
	}

	o := DefaultScriptOptions()
	r := l.scriptDatabase(o, ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	database := r.String()
	o.Verb = ScriptDropAndCreate
	sc := NewScripter(l.s.DatabaseRef(l.db), o)
	for _, n := range []ObjectName{{"public", "same"}, {"public", "attached"}, {"A a", "T t"}, {"public", "own"}, {"public", "both"},
		{"public", "leaf1"}, {"public", "leaf2"}, {"public", "named"}, {"public", "twice"}, {"public", "down"}, {"public", "far"}} {
		script, err := sc.ScriptTable(l.ctx, n.Schema, n.Name)
		if n.Name == "far" {
			script, err = sc.ScriptForeignTable(l.ctx, n.Schema, n.Name)
		}
		if err != nil {
			t.Fatal(err)
		}
		tx, err := l.conn.Begin(l.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(l.ctx, script); err != nil {
			t.Errorf("%s: %v\n%s", n.QualifiedName(), err, script)
		} else {
			check(n.QualifiedName(), script)
		}
		if err := tx.Rollback(l.ctx); err != nil {
			t.Fatal(err)
		}
	}

	l.recreate()
	l.exec(l.conn, database)
	check("database", database)
}
