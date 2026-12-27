//go:build livedb

package pgmo

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptNotNullNames: a table's NOT NULL constraints keep their default
// names in its script though another table has them too, as CREATE TABLE …
// (LIKE …) copies them.
func TestLiveScriptNotNullNames(t *testing.T) {
	l := newLiveScripter(t)
	if l.num < 180000 {
		t.Skip("no NOT NULL constraints before 18")
	}
	l.exec(l.conn,
		`CREATE SCHEMA s`, `CREATE SCHEMA other`,
		`CREATE TABLE s.t (id integer PRIMARY KEY, "V v" text NOT NULL, w text)`,
		`CREATE TABLE s.a_copy (LIKE s.t)`,
		`CREATE FOREIGN DATA WRAPPER w`, `CREATE SERVER srv FOREIGN DATA WRAPPER w`,
		`CREATE FOREIGN TABLE s.ft (a integer NOT NULL) SERVER srv`,
		`CREATE TABLE s.a_ft (LIKE s.ft)`,
		// Names left to the server: free, taken in another schema, and
		// shared with a partition's and a child's inherited copies alone.
		`CREATE TABLE s.free (a integer NOT NULL)`, `CREATE TABLE other.free (LIKE s.free)`,
		`CREATE TABLE s.p (a integer NOT NULL) PARTITION BY LIST (a)`, `CREATE TABLE s.p1 PARTITION OF s.p FOR VALUES IN (1)`,
		`CREATE TABLE s.i (a integer NOT NULL)`, `CREATE TABLE s.i1 () INHERITS (s.i)`)
	names := func(conn *pgx.Conn) []string {
		t.Helper()
		rows, err := conn.Query(l.ctx, `SELECT pg_catalog.format('%s %s', conrelid::pg_catalog.regclass, conname)
			FROM pg_catalog.pg_constraint WHERE contype = 'n' AND connamespace::pg_catalog.regnamespace::pg_catalog.text IN ('s', 'other') ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := names(l.conn)
	if !slices.Contains(want, "s.a_copy t_id_not_null") || !slices.Contains(want, "s.a_ft ft_a_not_null") {
		t.Fatalf("LIKE copied no names: %q", want)
	}
	o := DefaultScriptOptions()
	o.Verb = ScriptDropAndCreate
	sc := NewScripter(l.s.DatabaseRef(l.db), o)
	for _, name := range []string{"t", "a_copy", "ft", "a_ft", "free"} {
		script := sc.ScriptTable
		if name == "ft" {
			script = sc.ScriptForeignTable
		}
		s, err := script(l.ctx, "s", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.conn.Exec(l.ctx, s); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, s)
		}
		if got := names(l.conn); !slices.Equal(got, want) {
			t.Errorf("%s:\ngot  %q\nwant %q\n%s", name, got, want, s)
		}
	}
	o.Verb = ScriptCreate
	sc = NewScripter(l.s.DatabaseRef(l.db), o)
	for _, name := range []string{"free", "p", "i"} {
		if s, err := sc.ScriptTable(l.ctx, "s", name); err != nil || strings.Contains(s, "CONSTRAINT") {
			t.Errorf("%s: a name that is free is written (%v)\n%s", name, err, s)
		}
	}
	all, err := sc.ScriptDatabaseObjects(l.ctx, ObjectScriptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	l.exec(l.conn, `DROP SCHEMA s, other CASCADE`, `DROP FOREIGN DATA WRAPPER w CASCADE`)
	if _, err := l.conn.Exec(l.ctx, all); err != nil {
		t.Fatalf("%v\n%s", err, all)
	}
	l.exec(l.conn, `RESET ALL`)
	if got := names(l.conn); !slices.Equal(got, want) {
		t.Errorf("the whole database:\ngot  %q\nwant %q\n%s", got, want, all)
	}
}
