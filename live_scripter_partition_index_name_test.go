//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptPartitionIndexNames: a partition's own index may have the name
// the server gives the partition's copy of one of its parent's. The script of
// the database and the partition's own both replay.
func TestLiveScriptPartitionIndexNames(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		// The copy of a key, and of a plain index.
		`CREATE TABLE s.y (a integer NOT NULL, b integer, c integer, CONSTRAINT yk UNIQUE (a)) PARTITION BY LIST (a)`,
		`CREATE INDEX yi ON s.y (b)`,
		`CREATE TABLE s.y1 PARTITION OF s.y FOR VALUES IN (1)`,
		`ALTER INDEX s.y1_a_key RENAME TO zk`,
		`ALTER INDEX s.y1_b_idx RENAME TO zi`,
		`CREATE INDEX y1_a_key ON s.y1 (c)`,
		`CREATE UNIQUE INDEX y1_b_idx ON s.y1 (c)`,
		`COMMENT ON INDEX s.y1_b_idx IS 'its own'`,
		`COMMENT ON INDEX s.zi IS 'a copy'`,
		`CREATE TABLE s.f (c integer REFERENCES s.y1 (c))`,
		// Like the copy.
		`CREATE TABLE s.y2 PARTITION OF s.y FOR VALUES IN (2)`,
		`ALTER INDEX s.y2_a_key RENAME TO zk2`,
		`CREATE UNIQUE INDEX y2_a_key ON s.y2 (a)`,
		`ALTER TABLE s.y2 REPLICA IDENTITY USING INDEX y2_a_key`,
		// Itself partitioned, its copy made anew for its storage parameters.
		`CREATE TABLE s.y3 (a integer NOT NULL, b integer, c integer) PARTITION BY LIST (a)`,
		`CREATE INDEX zi3 ON s.y3 (b) WITH (fillfactor = 50)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y3 FOR VALUES IN (3)`,
		`CREATE TABLE s.y31 PARTITION OF s.y3 FOR VALUES IN (3)`,
		`CREATE INDEX y3_b_idx ON s.y3 (c)`,
		`ALTER INDEX s.y31_b_idx RENAME TO zi31`,
		`CREATE INDEX y31_b_idx ON s.y31 (c, b)`,
		// The columns in another order: made apart, and attached.
		`CREATE TABLE s.y4 (c integer, b integer, a integer NOT NULL)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y4 FOR VALUES IN (4)`,
		`ALTER INDEX s.y4_a_key RENAME TO zk4`,
		`CREATE INDEX y4_a_key ON s.y4 (c)`,
		// Several copies, one named as the server names another.
		`CREATE TABLE s.w (a integer, b integer, CONSTRAINT wp PRIMARY KEY (a), CONSTRAINT wu UNIQUE (a, b), CONSTRAINT wv UNIQUE (a, b) DEFERRABLE) PARTITION BY LIST (a)`,
		`CREATE TABLE s.w1 PARTITION OF s.w FOR VALUES IN (1)`,
		`ALTER INDEX s.w1_a_b_key RENAME TO zz`,
		`ALTER INDEX s.w1_a_b_key1 RENAME TO aa`,
		`ALTER INDEX s.w1_pkey RENAME TO w1_a_b_key`,
		`CREATE INDEX w1_pkey ON s.w1 (b)`,
		`CREATE INDEX w1_a_b_key1 ON s.w1 (b, a)`,
		// On an expression.
		`CREATE TABLE s.e (a integer, b integer) PARTITION BY LIST (a)`,
		`CREATE INDEX ei ON s.e ((a + b))`,
		`CREATE TABLE s.e1 PARTITION OF s.e FOR VALUES IN (1)`,
		`ALTER INDEX s.e1_expr_idx RENAME TO ze`,
		`CREATE INDEX e1_expr_idx ON s.e1 ((a - b))`)
	state := func() []string {
		t.Helper()
		l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s, of %s: %s, replica %s, %s', pg_catalog.pg_get_indexdef(i.indexrelid),
				h.inhparent::pg_catalog.regclass, pg_catalog.pg_get_constraintdef(c.oid), i.indisreplident,
				pg_catalog.obj_description(i.indexrelid, 'pg_class')) COLLATE "C"
			FROM pg_catalog.pg_index i
			JOIN pg_catalog.pg_class r ON r.oid = i.indrelid
			LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = i.indexrelid
			LEFT JOIN pg_catalog.pg_constraint c ON c.conindid = i.indexrelid AND c.contype IN ('p', 'u')
			WHERE r.relnamespace = 's'::pg_catalog.regnamespace ORDER BY 1`)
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
	for _, name := range []string{"y2", "y4", "w1", "e1"} {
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
	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	l.recreate()
	if _, err := l.conn.Exec(l.ctx, r.String()); err != nil {
		t.Fatalf("database: %v\n%s", err, r)
	}
	if got := state(); !slices.Equal(got, want) {
		t.Errorf("database:\ngot  %q\nwant %q\n%s", got, want, r)
	}
}
