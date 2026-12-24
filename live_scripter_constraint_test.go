//go:build livedb

package pgmo

import (
	"slices"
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
