//go:build livedb

package pgmo

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptConstraintCopyNames: DROP and CREATE of a partitioned table's
// key leaves a partition's index its default name where another partition's,
// since renamed, takes it first: that one's table has a name to cut that is not
// ASCII, or the key is on an expression.
func TestLiveScriptConstraintCopyNames(t *testing.T) {
	l := newLiveScripter(t)
	long := strings.Repeat("l", 60)
	keys := map[string]string{"k": "UNIQUE (a)"}
	if l.num >= 170000 {
		keys["x"] = "EXCLUDE USING btree (a WITH =, (a + b) WITH =)"
	}
	for name, def := range keys {
		for _, last := range []string{"é", "2"} {
			l.exec(l.conn, `DROP TABLE IF EXISTS public.p`,
				`CREATE TABLE public.p (a integer, b integer, CONSTRAINT `+name+` `+def+`) PARTITION BY LIST (a)`,
				`CREATE TABLE public."`+long+last+`" PARTITION OF public.p FOR VALUES IN (1)`)
			state := func() []string {
				t.Helper()
				rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s %s', conrelid::pg_catalog.regclass, conname)
					FROM pg_catalog.pg_constraint WHERE connamespace = 'public'::pg_catalog.regnamespace AND contype IN ('u', 'x') ORDER BY 1`)
				if err != nil {
					t.Fatal(err)
				}
				got, err := pgx.CollectRows(rows, pgx.RowTo[string])
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			var first string
			if err := l.conn.QueryRow(l.ctx, `SELECT conname FROM pg_catalog.pg_constraint WHERE conrelid = $1::text::pg_catalog.regclass AND contype IN ('u', 'x')`,
				`public."`+long+last+`"`).Scan(&first); err != nil {
				t.Fatal(err)
			}
			l.exec(l.conn, `ALTER INDEX public."`+first+`" RENAME TO mine`,
				`CREATE TABLE public.`+long+`1 PARTITION OF public.p FOR VALUES IN (3)`)
			want := state()
			if !slices.Contains(want, long+"1 "+first) {
				t.Fatalf("%s, %s: the partitions' names are not cut to one: %q", name, last, want)
			}
			o := DefaultScriptOptions()
			o.Verb = ScriptDropAndCreate
			s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptConstraint(l.ctx, "public", "p", name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := l.conn.Exec(l.ctx, s); err != nil {
				t.Fatalf("%s, %s: %v\n%s", name, last, err, s)
			}
			if got := state(); !slices.Equal(got, want) {
				t.Errorf("%s, %s:\ngot  %q\nwant %q\n%s", name, last, got, want, s)
			}
		}
	}
}
