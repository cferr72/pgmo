//go:build livedb

package pgmo

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptInheritedConstraintComments: every script making again a
// constraint a table takes from its parent, the table's own and the
// database's, leaves it its comment.
func TestLiveScriptInheritedConstraintComments(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`, // sorts before its parent's
		`CREATE FOREIGN DATA WRAPPER w`,
		`CREATE SERVER srv FOREIGN DATA WRAPPER w`,
		`CREATE TABLE public.ref (k integer PRIMARY KEY)`,
		`CREATE TABLE public.p (k integer NOT NULL, v integer, CONSTRAINT "C c" CHECK (k > 0), CONSTRAINT p_pk PRIMARY KEY (k)) PARTITION BY LIST (k)`,
		`ALTER TABLE public.p ADD CONSTRAINT late CHECK (k < 100) NOT VALID`,
		`CREATE TABLE public.mid PARTITION OF public.p FOR VALUES IN (1, 2) PARTITION BY LIST (k)`,
		`CREATE TABLE "A a"."L l" PARTITION OF public.mid FOR VALUES IN (1)`,
		`CREATE TABLE public.renamed PARTITION OF public.p FOR VALUES IN (3)`,
		`CREATE TABLE public.moved (v integer, k integer NOT NULL, CONSTRAINT "C c" CHECK (k > 0), CONSTRAINT late CHECK (k < 100))`,
		`ALTER TABLE public.p ATTACH PARTITION public.moved FOR VALUES IN (4)`,
		// Its key is attached to its parent's plain index.
		`CREATE TABLE public.keyed PARTITION OF public.p (CONSTRAINT own UNIQUE (k, v)) FOR VALUES IN (6)`,
		`CREATE UNIQUE INDEX p_kv ON public.p (k, v)`,
		`ALTER TABLE public.p ADD CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.ref`,
		`ALTER TABLE public.renamed RENAME CONSTRAINT fk TO other`,
		// Keys like the parent's, which would take them for its copies.
		`ALTER TABLE "A a"."L l" ADD CONSTRAINT alike FOREIGN KEY (k) REFERENCES public.ref`,
		`ALTER TABLE public.mid ADD CONSTRAINT alike2 FOREIGN KEY (k) REFERENCES public.ref`,
		// A foreign partition cannot have a key.
		`CREATE TABLE public.fp (k integer, CONSTRAINT fck CHECK (k > 0)) PARTITION BY LIST (k)`,
		`CREATE FOREIGN TABLE public.ft PARTITION OF public.fp FOR VALUES IN (1) SERVER srv`,
		`CREATE TABLE public.top (a integer CONSTRAINT ick CHECK (a > 0))`,
		`CREATE TABLE public.top2 (b integer)`,
		`ALTER TABLE public.top2 ADD CONSTRAINT second CHECK (b > 0) NOT VALID`,
		`CREATE TABLE "A a".child () INHERITS (public.top, public.top2)`,
		// The function reads the table: the CHECK is detached from its CREATE.
		`CREATE TABLE public.loop (a integer)`,
		`CREATE FUNCTION public.ok(integer) RETURNS boolean LANGUAGE sql BEGIN ATOMIC SELECT pg_catalog.count(*) >= 0 FROM public.loop; END`,
		`ALTER TABLE public.loop ADD CONSTRAINT called CHECK (public.ok(a))`,
		`CREATE TABLE "A a".looped () INHERITS (public.loop)`,
		`COMMENT ON CONSTRAINT "C c" ON public.p IS 'parent'`,
		`COMMENT ON CONSTRAINT "C c" ON public.mid IS 'middle'`,
		`COMMENT ON CONSTRAINT "C c" ON "A a"."L l" IS 'it''s deep'`,
		`COMMENT ON CONSTRAINT late ON "A a"."L l" IS 'not valid'`,
		`COMMENT ON CONSTRAINT fk ON "A a"."L l" IS 'key'`,
		`COMMENT ON CONSTRAINT "L l_pkey" ON "A a"."L l" IS 'primary key'`,
		`COMMENT ON CONSTRAINT "C c" ON public.renamed IS 'beside a renamed key'`,
		`COMMENT ON CONSTRAINT "C c" ON public.moved IS 'attached'`,
		`COMMENT ON CONSTRAINT fk ON public.moved IS 'attached key'`,
		`COMMENT ON CONSTRAINT "C c" ON public.keyed IS 'with a key'`,
		`COMMENT ON CONSTRAINT late ON public.keyed IS 'with a key, not valid'`,
		`COMMENT ON CONSTRAINT own ON public.keyed IS 'own key'`,
		`COMMENT ON CONSTRAINT fck ON public.ft IS 'foreign'`,
		`COMMENT ON CONSTRAINT ick ON "A a".child IS 'child'`,
		`COMMENT ON CONSTRAINT second ON "A a".child IS 'second parent'`,
		`COMMENT ON CONSTRAINT called ON "A a".looped IS 'detached'`)
	if l.s.version.Major() >= 18 {
		l.exec(l.conn, `COMMENT ON CONSTRAINT p_k_not_null ON "A a"."L l" IS 'not null'`,
			`ALTER TABLE public.top2 ADD CONSTRAINT nn NOT NULL b NOT VALID`,
			`COMMENT ON CONSTRAINT nn ON "A a".child IS 'not null, not valid'`,
			`ALTER TABLE public.fp ADD CONSTRAINT fnn NOT NULL k`,
			`COMMENT ON CONSTRAINT fnn ON public.ft IS 'foreign not null'`,
			// Its own name is written in its CREATE.
			`CREATE TABLE public.named (k integer CONSTRAINT mine NOT NULL, v integer, CONSTRAINT "C c" CHECK (k > 0), CONSTRAINT late CHECK (k < 100))`,
			`ALTER TABLE public.p ATTACH PARTITION public.named FOR VALUES IN (5)`,
			`COMMENT ON CONSTRAINT mine ON public.named IS 'own name'`,
			`CREATE FOREIGN TABLE public.fnamed (k integer CONSTRAINT fmine NOT NULL, CONSTRAINT fck CHECK (k > 0)) SERVER srv`,
			`ALTER TABLE public.fp ATTACH PARTITION public.fnamed FOR VALUES IN (2)`,
			`COMMENT ON CONSTRAINT fmine ON public.fnamed IS 'foreign own name'`)
	}
	comments := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s.%I %I %s', c.relnamespace::pg_catalog.regnamespace::pg_catalog.text,
				c.relname, co.conname, ds.description)
			FROM pg_catalog.pg_constraint co JOIN pg_catalog.pg_class c ON c.oid = co.conrelid
			JOIN pg_catalog.pg_description ds ON ds.objoid = co.oid AND ds.classoid = 'pg_catalog.pg_constraint'::pg_catalog.regclass
			ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := comments()
	check := func(name, script string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := l.conn.Exec(l.ctx, script); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, script)
		}
		if got := comments(); !slices.Equal(got, want) {
			t.Errorf("%s:\ngot  %q\nwant %q\n%s", name, got, want, script)
		}
		for _, line := range strings.Split(script, "\n") {
			if strings.HasPrefix(line, "COMMENT ON CONSTRAINT") && strings.Count(script, line) != 1 {
				t.Errorf("%s: more than one %s", name, line)
			}
		}
	}
	scripter := func(verb ScriptVerb, comments bool) *Scripter {
		o := DefaultScriptOptions()
		o.Verb, o.IncludeComments = verb, comments
		return NewScripter(l.s.DatabaseRef(l.db), o)
	}
	// A key's copy with a name of its own gets its parent's: a comment under
	// its own name would fail the script.
	l.exec(l.conn, `COMMENT ON CONSTRAINT other ON public.renamed IS 'renamed'`)
	again := scripter(ScriptDropAndCreate, true)
	s, err := again.ScriptTable(l.ctx, "public", "renamed")
	check("renamed key", s, err)
	for _, name := range [][2]string{{"A a", "L l"}, {"public", "moved"}, {"public", "keyed"}, {"A a", "child"}, {"A a", "looped"}} {
		s, err := again.ScriptTable(l.ctx, name[0], name[1])
		check(name[1], s, err)
	}
	s, err = again.ScriptForeignTable(l.ctx, "public", "ft")
	check("ft", s, err)
	if l.s.version.Major() >= 18 {
		s, err = again.ScriptTable(l.ctx, "public", "named")
		check("named", s, err)
		s, err = again.ScriptForeignTable(l.ctx, "public", "fnamed")
		check("fnamed", s, err)
	}
	for name, sc := range map[string]*Scripter{"DROP": scripter(ScriptDrop, true), "no comments": scripter(ScriptCreate, false)} {
		if s, err := sc.ScriptTable(l.ctx, "A a", "L l"); err != nil || strings.Contains(s, "COMMENT") {
			t.Errorf("%s: %v\n%s", name, err, s)
		}
	}

	l.exec(l.conn, `ALTER TABLE public.renamed RENAME CONSTRAINT fk TO other`, `COMMENT ON CONSTRAINT other ON public.renamed IS 'renamed'`)

	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	l.recreate()
	check("database", r.String(), nil)
}
