//go:build livedb

package pgmo

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptInheritedConstraint: the script of a CHECK or, on 18, a NOT NULL
// constraint inheritance children take runs, and leaves parent and children
// as they were; its DROP alone leaves none of the inherited copies behind.
func TestLiveScriptInheritedConstraint(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE TABLE public.p (a integer, b integer,
			CONSTRAINT ck CHECK (a > 0), CONSTRAINT own CHECK (b > 0) NO INHERIT, CONSTRAINT k UNIQUE (a))`,
		`CREATE TABLE public.c () INHERITS (public.p)`,
		`CREATE TABLE public.g () INHERITS (public.c)`,
		// The child has this one of its own too, so it outlives the parent's.
		`CREATE TABLE public.m (CONSTRAINT ck CHECK (a > 0)) INHERITS (public.p)`,
		`COMMENT ON CONSTRAINT ck ON public.p IS 'positive'`)
	names := []string{"ck", "own", "k"}
	if l.num >= 180000 {
		l.exec(l.conn, `ALTER TABLE public.p ADD CONSTRAINT nn NOT NULL a`)
		names = append(names, "nn")
	}
	state := func(name string) []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s %s %s %s %s', conrelid::pg_catalog.regclass, conislocal, coninhcount,
				pg_catalog.pg_get_constraintdef(oid), pg_catalog.obj_description(oid, 'pg_constraint'))
			FROM pg_catalog.pg_constraint WHERE conname = $1 ORDER BY 1`, name)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	script := func(verb ScriptVerb, name string) string {
		t.Helper()
		o := DefaultScriptOptions()
		o.Verb = verb
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptConstraint(l.ctx, "public", "p", name)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	left := map[string][]string{"ck": {"m t 0 CHECK ((a > 0)) "}}
	for _, name := range names {
		want := state(name)
		remake, drop, create := script(ScriptDropAndCreate, name), script(ScriptDrop, name), script(ScriptCreate, name)
		if _, err := l.conn.Exec(l.ctx, remake); err != nil {
			t.Errorf("%s: %v\n%s", name, err, remake)
			continue
		}
		if got := state(name); !slices.Equal(got, want) {
			t.Errorf("%s remade: %q, want %q", name, got, want)
		}
		l.exec(l.conn, drop)
		if got := state(name); !slices.Equal(got, left[name]) {
			t.Errorf("%s dropped: %q left, want %q", name, got, left[name])
		}
		l.exec(l.conn, create)
		if got := state(name); !slices.Equal(got, want) {
			t.Errorf("%s created: %q, want %q", name, got, want)
		}
	}
}

// TestLiveScriptConstraintCopyComments: DROP and CREATE of a constraint leaves
// the copies partitions and inheritance children have of it their comments, and
// runs where the server makes a copy under another name, or none.
func TestLiveScriptConstraintCopyComments(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`,
		`CREATE FOREIGN DATA WRAPPER w`,
		`CREATE SERVER srv FOREIGN DATA WRAPPER w`,
		`CREATE TABLE public.r (id integer PRIMARY KEY)`,
		`CREATE TABLE public.p (k integer, CONSTRAINT "C c" CHECK (k > 0), CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r) PARTITION BY LIST (k)`,
		`CREATE TABLE public.mid PARTITION OF public.p FOR VALUES IN (1, 2) PARTITION BY LIST (k)`,
		`CREATE TABLE "A a"."L l" PARTITION OF public.mid FOR VALUES IN (1)`,
		`COMMENT ON CONSTRAINT "C c" ON public.p IS 'root'`,
		`COMMENT ON CONSTRAINT "C c" ON public.mid IS 'mid'`,
		`COMMENT ON CONSTRAINT "C c" ON "A a"."L l" IS 'it''s deep'`,
		`COMMENT ON CONSTRAINT fk ON "A a"."L l" IS 'deep key'`,
		// Made again as fk.
		`CREATE TABLE public.renamed PARTITION OF public.p FOR VALUES IN (3)`,
		`ALTER TABLE public.renamed RENAME CONSTRAINT fk TO other`,
		`COMMENT ON CONSTRAINT other ON public.renamed IS 'renamed'`,
		// With a key of its own like fk, which becomes the copy of the new one:
		// no fk is made here, nor below the partitioned one.
		`CREATE TABLE public.own (k integer, CONSTRAINT "C c" CHECK (k > 0), CONSTRAINT mine FOREIGN KEY (k) REFERENCES public.r,
			CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r)`,
		`ALTER TABLE public.p ATTACH PARTITION public.own FOR VALUES IN (4)`,
		`COMMENT ON CONSTRAINT fk ON public.own IS 'copy'`,
		`CREATE TABLE public.ownmid (k integer, CONSTRAINT "C c" CHECK (k > 0), CONSTRAINT mine FOREIGN KEY (k) REFERENCES public.r) PARTITION BY LIST (k)`,
		`CREATE TABLE public.ownleaf PARTITION OF public.ownmid FOR VALUES IN (5)`,
		`ALTER TABLE public.ownmid ADD CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r`,
		`ALTER TABLE public.p ATTACH PARTITION public.ownmid FOR VALUES IN (5)`,
		`COMMENT ON CONSTRAINT fk ON public.ownleaf IS 'copy below'`,
		// With another key, not like it.
		`CREATE TABLE public.cascade PARTITION OF public.p (CONSTRAINT mine FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE) FOR VALUES IN (6)`,
		`COMMENT ON CONSTRAINT fk ON public.cascade IS 'beside another'`,
		// Inheritance, a grandchild reached by two ways and a foreign table; the
		// child with the constraint of its own keeps it.
		`CREATE TABLE public.i (a integer, CONSTRAINT ck CHECK (a > 0))`,
		`CREATE TABLE public.c1 () INHERITS (public.i)`,
		`CREATE TABLE public.c2 (CONSTRAINT ck CHECK (a > 0)) INHERITS (public.i)`,
		`CREATE TABLE public.g () INHERITS (public.c1, public.c2)`,
		`CREATE FOREIGN TABLE public.ft () INHERITS (public.i) SERVER srv`,
		`COMMENT ON CONSTRAINT ck ON public.c1 IS 'child'`,
		`COMMENT ON CONSTRAINT ck ON public.c2 IS 'own too'`,
		`COMMENT ON CONSTRAINT ck ON public.g IS 'grandchild'`,
		`COMMENT ON CONSTRAINT ck ON public.ft IS 'foreign'`,
		// The same name on a table that has nothing to do with it.
		`CREATE TABLE public.z (a integer, CONSTRAINT ck CHECK (a > 0))`,
		`CREATE TABLE public.zc () INHERITS (public.z)`,
		`COMMENT ON CONSTRAINT ck ON public.zc IS 'unrelated'`)
	type target struct {
		table, name string
		gone        []string // comments on names the server does not make again
	}
	targets := []target{{"p", "C c", nil}, {"i", "ck", nil}, {"p", "fk", []string{"copy", "copy below", "renamed"}}}
	if l.num >= 180000 {
		l.exec(l.conn,
			`ALTER TABLE public.i ADD CONSTRAINT nn NOT NULL a`,
			`COMMENT ON CONSTRAINT nn ON public.g IS 'not null'`,
			`CREATE TABLE public.c3 (a integer CONSTRAINT mine NOT NULL, CONSTRAINT ck CHECK (a > 0))`,
			`ALTER TABLE public.c3 INHERIT public.i`,
			`COMMENT ON CONSTRAINT mine ON public.c3 IS 'its own not null'`)
		targets = append(targets, target{"i", "nn", nil})
	}
	comments := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s %s: %s', co.conrelid::pg_catalog.regclass, co.conname, ds.description)
			FROM pg_catalog.pg_constraint co JOIN pg_catalog.pg_description ds ON ds.objoid = co.oid AND ds.classoid = 'pg_catalog.pg_constraint'::pg_catalog.regclass
			WHERE co.connamespace <> 'pg_catalog'::pg_catalog.regnamespace AND co.conrelid <> 0 ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	script := func(verb ScriptVerb, comments bool, x target) string {
		t.Helper()
		o := DefaultScriptOptions()
		o.Verb, o.IncludeComments = verb, comments
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptConstraint(l.ctx, "public", x.table, x.name)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, x := range targets {
		want := slices.DeleteFunc(comments(), func(c string) bool {
			_, text, _ := strings.Cut(c, ": ")
			return slices.Contains(x.gone, text)
		})
		for _, s := range []string{script(ScriptDrop, true, x), script(ScriptDropAndCreate, false, x)} {
			if strings.Contains(s, "COMMENT") {
				t.Errorf("%s: a comment in\n%s", x.name, s)
			}
		}
		s := script(ScriptDropAndCreate, true, x)
		if strings.Contains(s, "unrelated") {
			t.Errorf("%s: another table's comment in\n%s", x.name, s)
		}
		if _, err := l.conn.Exec(l.ctx, s); err != nil {
			t.Fatalf("%s: %v\n%s", x.name, err, s)
		}
		if got := comments(); !slices.Equal(got, want) {
			t.Errorf("%s:\ngot  %q\nwant %q\n%s", x.name, got, want, s)
		}
	}
}
