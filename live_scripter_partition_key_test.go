//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptPartitionKeyAttached: DROP and CREATE of a partition whose own
// key is attached to its parent's plain index leaves the key attached and makes
// no second index.
func TestLiveScriptPartitionKeyAttached(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE TABLE s.p (a integer, b integer DEFAULT 1, CONSTRAINT ck CHECK (a >= 0)) PARTITION BY RANGE (a)`,
		`CREATE UNIQUE INDEX p_a ON s.p (a)`,
		`CREATE INDEX p_b ON s.p (b)`,
		`CREATE TABLE s.pk (a integer CONSTRAINT "My key" PRIMARY KEY, b integer DEFAULT 2, CONSTRAINT ck CHECK (a >= 0))`,
		`CREATE INDEX extra ON s.pk (b, a)`,
		`ALTER TABLE s.p ATTACH PARTITION s.pk FOR VALUES FROM (0) TO (10)`,
		`COMMENT ON CONSTRAINT "My key" ON s.pk IS 'key'`,
		`CREATE TABLE s.uq (a integer, b integer, CONSTRAINT uq_u UNIQUE (a) WITH (fillfactor = 50), CONSTRAINT ck CHECK (a >= 0))`,
		`ALTER TABLE s.p ATTACH PARTITION s.uq FOR VALUES FROM (10) TO (20)`,
		// Itself partitioned.
		`CREATE TABLE s.mid (a integer CONSTRAINT mid_pk PRIMARY KEY, b integer, CONSTRAINT ck CHECK (a >= 0)) PARTITION BY RANGE (a)`,
		`ALTER TABLE s.p ATTACH PARTITION s.mid FOR VALUES FROM (20) TO (30)`,
		`CREATE TABLE s.same PARTITION OF s.p FOR VALUES FROM (30) TO (40)`)
	state := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s | %s | %s | %s', pg_catalog.pg_get_indexdef(i.indexrelid),
				h.inhparent::pg_catalog.regclass, pg_catalog.pg_get_constraintdef(c.oid), pg_catalog.obj_description(c.oid, 'pg_constraint'))
			FROM pg_catalog.pg_index i
			LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = i.indexrelid
			LEFT JOIN pg_catalog.pg_constraint c ON c.conindid = i.indexrelid AND c.contype IN ('p', 'u')
			JOIN pg_catalog.pg_class r ON r.oid = i.indrelid WHERE r.relnamespace = 's'::pg_catalog.regnamespace
			UNION ALL
			SELECT pg_catalog.format('%s %s %s %s', a.attrelid::pg_catalog.regclass, a.attname, a.attnotnull, pg_catalog.pg_get_expr(d.adbin, d.adrelid))
			FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class r ON r.oid = a.attrelid
			LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
			WHERE a.attnum > 0 AND r.relkind IN ('r', 'p') AND r.relnamespace = 's'::pg_catalog.regnamespace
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
	want := state()
	o := DefaultScriptOptions()
	o.Verb = ScriptDropAndCreate
	for _, name := range []string{"pk", "uq", "mid", "same"} {
		script, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTable(l.ctx, "s", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.conn.Exec(l.ctx, script); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, script)
		}
		if got := state(); !slices.Equal(got, want) {
			t.Fatalf("%s:\ngot  %q\nwant %q\n%s", name, got, want, script)
		}
	}
}
