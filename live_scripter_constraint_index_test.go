//go:build livedb

package pgmo

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo/pgsql"
)

// TestLiveScriptConstraintCopyIndexes: DROP and CREATE of a partitioned table's
// key leaves the indexes partitions have for it what they had of their own, and
// a DROP and a CREATE run apart do too.
func TestLiveScriptConstraintCopyIndexes(t *testing.T) {
	l := newLiveScripter(t)
	tbsp := pgsql.QuoteIdent(l.tbsp)
	l.exec(l.admin, "SET allow_in_place_tablespaces = on", "CREATE TABLESPACE "+tbsp+" LOCATION ''", "RESET allow_in_place_tablespaces")
	long := strings.Repeat("l", 60)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`,
		`CREATE TABLE public.p (a integer NOT NULL, b integer NOT NULL, CONSTRAINT k UNIQUE (a) WITH (fillfactor = 80),
			CONSTRAINT pk PRIMARY KEY (b, a)) PARTITION BY LIST (a)`,
		// Its copies stay attached to it, not the ones to take for k's.
		`ALTER TABLE public.p ADD CONSTRAINT twin UNIQUE (a)`,
		`CREATE INDEX plain ON public.p (b)`,
		`CREATE TABLE public.p1 PARTITION OF public.p FOR VALUES IN (1)`,
		`ALTER INDEX public.p1_a_key SET (fillfactor = 50)`,
		`ALTER TABLE public.p1 REPLICA IDENTITY USING INDEX p1_a_key`,
		`ALTER INDEX public.p1_a_key SET TABLESPACE `+tbsp,
		`ALTER TABLE public.p1 CLUSTER ON p1_a_key`,
		`COMMENT ON INDEX public.p1_a_key IS 'p1 index'`,
		`COMMENT ON CONSTRAINT p1_a_key ON public.p1 IS 'it''s p1'`,
		`ALTER INDEX public.p1_b_idx RENAME TO untouched`,
		`COMMENT ON INDEX public.untouched IS 'another index'`,
		`ALTER INDEX public.p1_pkey RENAME TO "P1 key"`,
		`CREATE TABLE public.mid PARTITION OF public.p FOR VALUES IN (2, 3) PARTITION BY LIST (a)`,
		`COMMENT ON CONSTRAINT mid_a_key ON public.mid IS 'mid'`,
		`CREATE TABLE "A a"."L l" PARTITION OF public.mid FOR VALUES IN (2)`,
		`ALTER INDEX "A a"."L l_a_key" RENAME TO "C c"`,
		`ALTER INDEX "A a"."C c" RESET (fillfactor)`,
		`ALTER TABLE "A a"."L l" REPLICA IDENTITY USING INDEX "L l_pkey"`,
		`COMMENT ON CONSTRAINT "C c" ON "A a"."L l" IS 'deep'`,
		`CREATE TABLE public.bare PARTITION OF public.mid FOR VALUES IN (3)`,
		// Names the server cuts to the same one, given in the order of the bounds.
		`CREATE TABLE public.`+long+`2 PARTITION OF public.p FOR VALUES IN (5)`,
		`CREATE TABLE public.`+long+`1 PARTITION OF public.p FOR VALUES IN (4)`,
		// Attached with a key of its own, which becomes the parent's.
		`CREATE TABLE public.joined (b integer NOT NULL, a integer NOT NULL, CONSTRAINT mine UNIQUE (a))`,
		`ALTER TABLE public.p ATTACH PARTITION public.joined FOR VALUES IN (6)`)
	names := []string{"k", "pk"}
	if l.num >= 170000 {
		l.exec(l.conn,
			`ALTER TABLE public.p ADD CONSTRAINT x EXCLUDE USING btree (a WITH =, (a + b) WITH =)`,
			`ALTER INDEX public.p1_a_expr_excl RENAME TO px`,
			`ALTER INDEX public.px ALTER COLUMN 2 SET STATISTICS 7`,
			`COMMENT ON CONSTRAINT px ON public.p1 IS 'excluded'`)
		names = append(names, "x")
	}
	state := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s | %s | %s | %s %s | %s | %s | %s | %s | %s', i.indrelid::pg_catalog.regclass, pg_catalog.pg_get_indexdef(i.indexrelid),
				h.inhparent::pg_catalog.regclass, i.indisreplident, i.indisclustered, c.reloptions,
				(SELECT ts.spcname FROM pg_catalog.pg_tablespace ts WHERE ts.oid = c.reltablespace), pg_catalog.obj_description(c.oid, 'pg_class'),
				pg_catalog.obj_description(co.oid, 'pg_constraint'),
				(SELECT pg_catalog.array_agg(a.attstattarget ORDER BY a.attnum) FROM pg_catalog.pg_attribute a WHERE a.attrelid = c.oid AND a.attstattarget >= 0))
			FROM pg_catalog.pg_index i
			JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
			LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = c.oid
			LEFT JOIN pg_catalog.pg_constraint co ON co.conindid = c.oid AND co.conrelid = i.indrelid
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
	script := func(o ScriptOptions, verb ScriptVerb, table, name string) string {
		t.Helper()
		o.Verb = verb
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptConstraint(l.ctx, "public", table, name)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	bare := DefaultScriptOptions()
	bare.SchemaQualify = false
	want := state()
	for _, name := range names {
		for _, o := range []ScriptOptions{DefaultScriptOptions(), bare} {
			remake, drop, create := script(o, ScriptDropAndCreate, "p", name), script(o, ScriptDrop, "p", name), script(o, ScriptCreate, "p", name)
			if strings.Count(drop, ";\n") != 1 {
				t.Errorf("%s: DROP is\n%s", name, drop)
			}
			for _, s := range []string{remake, drop + create} {
				// The name of x's, on an expression, is always restated.
				if strings.Contains(s, "untouched") || name != "x" && strings.Contains(s, "bare") {
					t.Errorf("%s: an index with nothing to restate in\n%s", name, s)
				}
				if _, err := l.conn.Exec(l.ctx, s); err != nil {
					t.Fatalf("%s: %v\n%s", name, err, s)
				}
				if got := state(); !slices.Equal(got, want) {
					t.Fatalf("%s:\ngot  %s\nwant %s\n%s", name, strings.Join(got, "\n     "), strings.Join(want, "\n     "), s)
				}
			}
		}
	}
	o := DefaultScriptOptions()
	o.IncludeComments = false
	if s := script(o, ScriptDropAndCreate, "p", "k"); strings.Contains(s, "COMMENT") || !strings.Contains(s, "REPLICA IDENTITY USING INDEX p1_a_key") {
		t.Errorf("without comments:\n%s", s)
	}

	// A CREATE alone, which may run without a partition's own key like it, says
	// nothing of the copy: beside that key the server takes it for the copy.
	l.exec(l.conn,
		`CREATE TABLE public.q (a integer, CONSTRAINT k2 UNIQUE (a)) PARTITION BY LIST (a)`,
		`CREATE TABLE public.q1 PARTITION OF public.q FOR VALUES IN (1)`,
		`ALTER TABLE public.q1 ADD CONSTRAINT own UNIQUE (a)`,
		`COMMENT ON CONSTRAINT q1_a_key ON public.q1 IS 'copy'`,
		`COMMENT ON CONSTRAINT own ON public.q1 IS 'own'`)
	o = DefaultScriptOptions()
	s := script(o, ScriptCreate, "q", "k2")
	l.exec(l.conn, `ALTER TABLE public.q DROP CONSTRAINT k2`)
	if _, err := l.conn.Exec(l.ctx, s); err != nil {
		t.Fatalf("%v\n%s", err, s)
	}
	var left string
	if err := l.conn.QueryRow(l.ctx, `SELECT pg_catalog.string_agg(conname || ' ' || pg_catalog.obj_description(oid, 'pg_constraint'), ',')
		FROM pg_catalog.pg_constraint WHERE conrelid = 'public.q1'::pg_catalog.regclass AND contype = 'u'`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != "own own" {
		t.Errorf("q1 has %q\n%s", left, s)
	}

	// An exclusion constraint's definition leaves its tablespace out: the
	// partition's index is back in it all the same.
	if l.num < 170000 {
		return
	}
	l.exec(l.conn,
		`CREATE TABLE public.e (a integer, CONSTRAINT ex EXCLUDE USING btree (a WITH =) USING INDEX TABLESPACE `+tbsp+`) PARTITION BY LIST (a)`,
		`CREATE TABLE public.e1 PARTITION OF public.e FOR VALUES IN (1)`)
	o.Verb = ScriptDropAndCreate
	s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptConstraint(l.ctx, "public", "e", "ex")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.conn.Exec(l.ctx, s); err != nil {
		t.Fatalf("%v\n%s", err, s)
	}
	if err := l.conn.QueryRow(l.ctx, `SELECT COALESCE((SELECT ts.spcname FROM pg_catalog.pg_tablespace ts WHERE ts.oid = c.reltablespace), '')
		FROM pg_catalog.pg_class c WHERE c.oid = 'public.e1_a_excl'::pg_catalog.regclass`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != l.tbsp {
		t.Errorf("e1's index is in %q\n%s", left, s)
	}
}
