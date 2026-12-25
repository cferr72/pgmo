//go:build livedb

package pgmo

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptConstraintPartitionKeys: DROP and CREATE of a partitioned
// table's key leaves partitions their own keys on the same columns, beside their
// copies of it.
func TestLiveScriptConstraintPartitionKeys(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`,
		`CREATE TABLE public.p (a integer NOT NULL, b integer, CONSTRAINT k UNIQUE (a) WITH (fillfactor = 80)) PARTITION BY LIST (a)`,
		`COMMENT ON CONSTRAINT k ON public.p IS 'top'`,
		`COMMENT ON INDEX public.k IS 'its index'`,
		`ALTER TABLE public.p REPLICA IDENTITY USING INDEX k`,
		`CREATE TABLE public.p1 PARTITION OF public.p FOR VALUES IN (1)`,
		`ALTER TABLE public.p1 ADD CONSTRAINT mine UNIQUE (a)`,
		`COMMENT ON CONSTRAINT mine ON public.p1 IS 'own'`,
		`COMMENT ON CONSTRAINT p1_a_key ON public.p1 IS 'copy'`,
		`ALTER INDEX public.p1_a_key SET (fillfactor = 50)`,
		`ALTER INDEX public.p1_a_key RENAME TO "C c"`,
		`ALTER TABLE public.p1 REPLICA IDENTITY USING INDEX "C c"`,
		`ALTER TABLE public.p1 CLUSTER ON mine`,
		`CREATE TABLE public.mid PARTITION OF public.p FOR VALUES IN (2, 3) PARTITION BY LIST (a)`,
		`ALTER TABLE public.mid ADD CONSTRAINT midown UNIQUE (a)`,
		`CREATE TABLE "A a"."L l" PARTITION OF public.mid FOR VALUES IN (2)`,
		`ALTER TABLE "A a"."L l" ADD CONSTRAINT deep UNIQUE (a) DEFERRABLE`,
		`COMMENT ON INDEX "A a"."L l_a_key1" IS 'an index'`,
		`CREATE TABLE public.p3 PARTITION OF public.mid FOR VALUES IN (3)`,
		// One of its two became the copy.
		`CREATE TABLE public.p4 (b integer, a integer NOT NULL, CONSTRAINT first UNIQUE (a))`,
		`ALTER TABLE public.p4 ADD CONSTRAINT second UNIQUE (a)`,
		`ALTER TABLE public.p ATTACH PARTITION public.p4 FOR VALUES IN (4)`,
		`CREATE TABLE public.bare PARTITION OF public.p FOR VALUES IN (5)`,
		// A key of the other kind.
		`CREATE TABLE public.u (a integer NOT NULL, CONSTRAINT uk UNIQUE (a)) PARTITION BY LIST (a)`,
		`CREATE TABLE public.u1 PARTITION OF public.u FOR VALUES IN (1)`,
		`ALTER TABLE public.u1 ADD CONSTRAINT u1pk PRIMARY KEY (a)`,
		`CREATE TABLE public.r (a integer REFERENCES public.u1)`, // it could not be dropped
		`CREATE TABLE public.w (a integer, CONSTRAINT wk PRIMARY KEY (a)) PARTITION BY LIST (a)`,
		`CREATE TABLE public.w1 PARTITION OF public.w FOR VALUES IN (1)`,
		`ALTER TABLE public.w1 ADD CONSTRAINT w1u UNIQUE (a)`)
	keys := [][2]string{{"p", "k"}, {"u", "uk"}, {"w", "wk"}, {"mid", "midown"}}
	if l.num >= 170000 {
		l.exec(l.conn,
			`CREATE TABLE public.e (a integer, CONSTRAINT ex EXCLUDE USING btree (a WITH =)) PARTITION BY LIST (a)`,
			`CREATE TABLE public.e1 PARTITION OF public.e FOR VALUES IN (1)`,
			`ALTER TABLE public.e1 ADD CONSTRAINT mye EXCLUDE USING btree (a WITH =)`)
		keys = append(keys, [2]string{"e", "ex"})
	}
	state := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s %s: %s local=%s of %s valid=%s %s ri=%s cl=%s %s %s', co.conrelid::pg_catalog.regclass, co.conname,
				pg_catalog.pg_get_constraintdef(co.oid), co.conislocal, h.inhparent::pg_catalog.regclass, i.indisvalid, c.reloptions, i.indisreplident,
				i.indisclustered, pg_catalog.obj_description(c.oid, 'pg_class'), pg_catalog.obj_description(co.oid, 'pg_constraint')) COLLATE "C"
			FROM pg_catalog.pg_constraint co
			JOIN pg_catalog.pg_index i ON i.indexrelid = co.conindid
			JOIN pg_catalog.pg_class c ON c.oid = co.conindid
			LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = c.oid
			WHERE co.contype IN ('p', 'u', 'x') AND co.connamespace::pg_catalog.regnamespace::pg_catalog.text IN ('public', '"A a"') ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	bare := DefaultScriptOptions()
	bare.SchemaQualify = false
	want := state()
	for _, k := range keys {
		for _, o := range []ScriptOptions{DefaultScriptOptions(), bare} {
			o.Verb = ScriptDropAndCreate
			s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptConstraint(l.ctx, "public", k[0], k[1])
			if err != nil {
				t.Fatal(err)
			}
			if _, err := l.conn.Exec(l.ctx, s); err != nil {
				t.Fatalf("%s: %v\n%s", k[1], err, s)
			}
			if got := state(); !slices.Equal(got, want) {
				t.Fatalf("%s:\ngot  %s\nwant %s\n%s", k[1], strings.Join(got, "\n     "), strings.Join(want, "\n     "), s)
			}
		}
	}
}
