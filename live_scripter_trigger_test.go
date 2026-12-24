//go:build livedb

package pgmo

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptPartitionedTrigger: every script making a partitioned
// table's trigger again leaves the partitions' copies in the states they had,
// where those are not their parent's.
func TestLiveScriptPartitionedTrigger(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE FUNCTION public.f() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RETURN NULL; END$$`,
		`CREATE SCHEMA "O o"`,
		`CREATE FOREIGN DATA WRAPPER w`,
		`CREATE SERVER srv FOREIGN DATA WRAPPER w`,
		`CREATE TABLE public.p (k integer) PARTITION BY LIST (k)`,
		// Its own partitions sort before it, and its state sets theirs.
		`CREATE TABLE public.z_mid PARTITION OF public.p FOR VALUES IN (1, 2) PARTITION BY LIST (k)`,
		`CREATE TABLE public.a_leaf PARTITION OF public.z_mid FOR VALUES IN (1)`,
		`CREATE TABLE public.b_leaf PARTITION OF public.z_mid FOR VALUES IN (2)`,
		// Follows the root's, with a partition that does not.
		`CREATE TABLE public.y_mid PARTITION OF public.p FOR VALUES IN (3) PARTITION BY LIST (k)`,
		`CREATE TABLE public.c_leaf PARTITION OF public.y_mid FOR VALUES IN (3)`,
		`CREATE TABLE "O o"."Q q" PARTITION OF public.p FOR VALUES IN (4)`,
		`CREATE FOREIGN TABLE public.ft PARTITION OF public.p FOR VALUES IN (5) SERVER srv`,
		`CREATE TABLE public.same PARTITION OF public.p FOR VALUES IN (6)`,
		`CREATE TRIGGER "T t" AFTER INSERT ON public.p FOR EACH ROW EXECUTE FUNCTION public.f()`,
		`CREATE TRIGGER other AFTER INSERT ON public.p FOR EACH ROW EXECUTE FUNCTION public.f()`)
	states := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s %s %s', tgrelid::pg_catalog.regclass, tgname, tgenabled)
			FROM pg_catalog.pg_trigger WHERE NOT tgisinternal ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	script := func(verb ScriptVerb, qualify bool, name string) string {
		t.Helper()
		o := DefaultScriptOptions()
		o.Verb, o.SchemaQualify = verb, qualify
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTrigger(l.ctx, "public", "p", name)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, root := range []string{"ENABLE", "DISABLE"} {
		l.exec(l.conn,
			`ALTER TABLE public.p `+root+` TRIGGER "T t"`,
			`ALTER TABLE public.z_mid ENABLE REPLICA TRIGGER "T t"`,
			`ALTER TABLE public.a_leaf ENABLE TRIGGER "T t"`,
			`ALTER TABLE public.c_leaf ENABLE ALWAYS TRIGGER "T t"`,
			`ALTER TABLE "O o"."Q q" ENABLE ALWAYS TRIGGER "T t"`,
			`ALTER FOREIGN TABLE public.ft ENABLE REPLICA TRIGGER "T t"`)
		want := states()
		for _, qualify := range []bool{true, false} {
			drop, create := script(ScriptDrop, qualify, "T t"), script(ScriptCreate, qualify, "T t")
			for _, tc := range []struct{ name, script string }{
				{"ALTER", script(ScriptAlter, qualify, "T t")},
				{"DROP and CREATE", script(ScriptDropAndCreate, qualify, "T t")},
				{"DROP, then CREATE", drop + create},
			} {
				if _, err := l.conn.Exec(l.ctx, tc.script); err != nil {
					t.Fatalf("root %s, %s: %v\n%s", root, tc.name, err, tc.script)
				}
				if got := states(); !slices.Equal(got, want) {
					t.Errorf("root %s, %s:\ngot  %q\nwant %q\n%s", root, tc.name, got, want, tc.script)
				}
			}
			if strings.Contains(drop, "ALTER") || strings.Contains(create, "b_leaf") || strings.Contains(create, "same") {
				t.Errorf("root %s: a state written that needs none:\n%s%s", root, drop, create)
			}
		}
	}
	// Copies all in their parent's state need no statement.
	if s := script(ScriptCreate, true, "other"); strings.Contains(s, "ALTER") {
		t.Errorf("other:\n%s", s)
	}
}
