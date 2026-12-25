//go:build livedb

package pgmo

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo/pgsql"
)

// TestLiveScriptConstraintIndex: DROP and CREATE of a primary key, unique or
// exclusion constraint leaves its index what the constraint's definition does
// not say, and a DROP and a CREATE run apart do too.
func TestLiveScriptConstraintIndex(t *testing.T) {
	l := newLiveScripter(t)
	tbsp := pgsql.QuoteIdent(l.tbsp)
	l.exec(l.admin, "SET allow_in_place_tablespaces = on", "CREATE TABLESPACE "+tbsp+" LOCATION ''", "RESET allow_in_place_tablespaces")
	l.exec(l.conn,
		`CREATE SCHEMA "S s"`,
		`CREATE TABLE "S s"."T t" (a integer, b integer NOT NULL, CONSTRAINT "P k" PRIMARY KEY (a),
			CONSTRAINT "U k" UNIQUE (b) WITH (fillfactor = 70) USING INDEX TABLESPACE `+tbsp+`,
			CONSTRAINT "X k" EXCLUDE USING btree (b WITH =, (a + b) WITH =) WITH (fillfactor = 60) USING INDEX TABLESPACE `+tbsp+` WHERE (a > 0))`,
		`ALTER TABLE "S s"."T t" REPLICA IDENTITY USING INDEX "U k"`,
		`ALTER TABLE "S s"."T t" CLUSTER ON "P k"`,
		`ALTER INDEX "S s"."X k" ALTER COLUMN 2 SET STATISTICS 7`,
		`COMMENT ON INDEX "S s"."P k" IS 'it''s the key'`,
		`COMMENT ON INDEX "S s"."U k" IS 'unique index'`,
		`COMMENT ON CONSTRAINT "U k" ON "S s"."T t" IS 'unique constraint'`,
		`COMMENT ON INDEX "S s"."X k" IS 'excluding index'`,
		// An inheritance child has none of them.
		`CREATE TABLE "S s".child () INHERITS ("S s"."T t")`,
		`CREATE TABLE "S s".p (a integer NOT NULL, CONSTRAINT k UNIQUE (a)) PARTITION BY LIST (a)`,
		`ALTER TABLE "S s".p REPLICA IDENTITY USING INDEX k`,
		`COMMENT ON INDEX "S s".k IS 'partitioned'`,
		`CREATE TABLE "S s".p1 PARTITION OF "S s".p FOR VALUES IN (1)`)
	keys := [][2]string{{"T t", "P k"}, {"T t", "U k"}, {"T t", "X k"}, {"p", "k"}}
	if l.num >= 170000 {
		l.exec(l.conn,
			`CREATE TABLE "S s".e (a integer, CONSTRAINT x EXCLUDE USING btree (a WITH =, (a + 1) WITH =) USING INDEX TABLESPACE `+tbsp+`) PARTITION BY LIST (a)`,
			`ALTER INDEX "S s".x ALTER COLUMN 2 SET STATISTICS 9`,
			`COMMENT ON INDEX "S s".x IS 'partitioned too'`,
			// The parent's SET STATISTICS reaches it: its own must come after.
			`CREATE TABLE "S s".e1 PARTITION OF "S s".e FOR VALUES IN (1)`,
			`ALTER INDEX "S s".e1_a_expr_excl ALTER COLUMN 2 SET STATISTICS 4`)
		keys = append(keys, [2]string{"e", "x"})
	}
	state := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s | %s | %s %s | %s | %s | %s | %s | %s', i.indrelid::pg_catalog.regclass,
				pg_catalog.pg_get_indexdef(i.indexrelid), i.indisreplident, i.indisclustered, c.reloptions,
				(SELECT ts.spcname FROM pg_catalog.pg_tablespace ts WHERE ts.oid = c.reltablespace), pg_catalog.obj_description(c.oid, 'pg_class'),
				pg_catalog.obj_description(co.oid, 'pg_constraint'),
				(SELECT pg_catalog.array_agg(a.attnum || ':' || a.attstattarget ORDER BY a.attnum) FROM pg_catalog.pg_attribute a
					WHERE a.attrelid = c.oid AND a.attstattarget >= 0))
			FROM pg_catalog.pg_index i
			JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
			LEFT JOIN pg_catalog.pg_constraint co ON co.conindid = c.oid AND co.conrelid = i.indrelid
			WHERE c.relnamespace = '"S s"'::pg_catalog.regnamespace ORDER BY 1`)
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
			script := func(verb ScriptVerb) string {
				t.Helper()
				o.Verb = verb
				s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptConstraint(l.ctx, "S s", k[0], k[1])
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			path := ""
			if !o.SchemaQualify {
				path = "SET search_path = \"S s\";\n"
			}
			for _, s := range []string{script(ScriptDropAndCreate), script(ScriptDrop) + script(ScriptCreate)} {
				if _, err := l.conn.Exec(l.ctx, path+s+";RESET search_path"); err != nil {
					t.Fatalf("%s: %v\n%s", k, err, s)
				}
				if got := state(); !slices.Equal(got, want) {
					t.Errorf("%s:\ngot  %s\nwant %s\n%s", k, strings.Join(got, "\n     "), strings.Join(want, "\n     "), s)
				}
			}
		}
	}
}
