//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptPartitionKeyNames: a partition's own key may have the name the
// server gives the partition's copy of one of its parent's, which CREATE TABLE
// makes first. The script of the database and the partition's own both replay.
func TestLiveScriptPartitionKeyNames(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		// Alike.
		`CREATE TABLE s.y (a integer NOT NULL, b integer, CONSTRAINT yk UNIQUE (a)) PARTITION BY LIST (a)`,
		`CREATE TABLE s.y1 PARTITION OF s.y FOR VALUES IN (1)`,
		`ALTER INDEX s.y1_a_key RENAME TO tmp`,
		`ALTER TABLE s.y1 ADD UNIQUE (a)`,
		`COMMENT ON CONSTRAINT y1_a_key ON s.y1 IS 'its own'`,
		`COMMENT ON CONSTRAINT tmp ON s.y1 IS 'a copy'`,
		`ALTER TABLE s.y1 REPLICA IDENTITY USING INDEX y1_a_key`,
		// On another column, which a foreign key references; and a second own
		// key like the first.
		`CREATE TABLE s.y2 PARTITION OF s.y FOR VALUES IN (2)`,
		`ALTER INDEX s.y2_a_key RENAME TO tmp2`,
		`ALTER TABLE s.y2 ADD CONSTRAINT first UNIQUE (b), ADD CONSTRAINT y2_a_key UNIQUE (b) WITH (fillfactor = 50) DEFERRABLE`,
		// A primary key, on an itself partitioned one.
		`CREATE TABLE s.y3 PARTITION OF s.y FOR VALUES IN (3) PARTITION BY LIST (a)`,
		`ALTER INDEX s.y3_a_key RENAME TO tmp3`,
		`ALTER TABLE s.y3 ADD CONSTRAINT y3_a_key PRIMARY KEY (a)`,
		// The columns in another order: made apart, and attached.
		`CREATE TABLE s.y4 (b integer, a integer NOT NULL)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y4 FOR VALUES IN (4)`,
		`ALTER INDEX s.y4_a_key RENAME TO tmp4`,
		`ALTER TABLE s.y4 ADD CONSTRAINT y4_a_key UNIQUE (b)`,
		// A copy under the server's name.
		`CREATE TABLE s.y5 PARTITION OF s.y FOR VALUES IN (5)`,
		`ALTER TABLE s.y5 ADD CONSTRAINT y5_own UNIQUE (b)`,
		// Several copies.
		`CREATE TABLE s.k (a integer, b integer, CONSTRAINT kk PRIMARY KEY (a), CONSTRAINT ku UNIQUE (a, b), CONSTRAINT kv UNIQUE (a, b) DEFERRABLE) PARTITION BY LIST (a)`,
		`CREATE TABLE s.k1 PARTITION OF s.k FOR VALUES IN (1)`,
		`ALTER INDEX s.k1_pkey RENAME TO x`,
		`ALTER INDEX s.k1_a_b_key RENAME TO k1_pkey_`,
		`ALTER INDEX s.k1_a_b_key1 RENAME TO kz`,
		`ALTER TABLE s.k1 ADD CONSTRAINT k1_pkey UNIQUE (b), ADD CONSTRAINT k1_a_b_key1 UNIQUE (b, a)`,
		// A copy named as the server names another.
		`CREATE TABLE s.w (a integer, b integer, CONSTRAINT wp PRIMARY KEY (a), CONSTRAINT wu UNIQUE (a, b)) PARTITION BY LIST (a)`,
		`CREATE TABLE s.w1 PARTITION OF s.w FOR VALUES IN (1)`,
		`ALTER INDEX s.w1_a_b_key RENAME TO zz`,
		`ALTER INDEX s.w1_pkey RENAME TO w1_a_b_key`,
		`ALTER TABLE s.w1 ADD CONSTRAINT w1_pkey UNIQUE (b)`,
		// A name to quote, and an index of no key.
		`CREATE TABLE s.q ("A" integer, b integer, CONSTRAINT qk UNIQUE ("A")) PARTITION BY LIST ("A")`,
		`CREATE INDEX qi ON s.q (b)`,
		`CREATE TABLE s.q1 PARTITION OF s.q FOR VALUES IN (1)`,
		`ALTER INDEX s."q1_A_key" RENAME TO "Q q"`,
		`ALTER INDEX s.q1_b_idx RENAME TO qb`,
		`ALTER TABLE s.q1 ADD CONSTRAINT "q1_A_key" UNIQUE ("A"), ADD CONSTRAINT q1_b_idx UNIQUE (b)`)
	state := func() []string {
		t.Helper()
		l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s, of %s: %s, replica %s, %s', pg_catalog.pg_get_indexdef(i.indexrelid),
				h.inhparent::pg_catalog.regclass, pg_catalog.pg_get_constraintdef(c.oid), i.indisreplident,
				pg_catalog.obj_description(c.oid, 'pg_constraint')) COLLATE "C"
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
	for _, name := range []string{"y1", "y2", "y3", "y4", "y5", "k1", "w1", "q1"} {
		script, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTable(l.ctx, "s", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.conn.Exec(l.ctx, script); err != nil {
			t.Errorf("%s: %v\n%s", name, err, script)
			continue
		}
		if got := state(); !slices.Equal(got, want) {
			t.Fatalf("%s:\ngot  %q\nwant %q\n%s", name, got, want, script)
		}
	}
	// What needs an own key follows its table.
	l.exec(l.conn, `CREATE TABLE s.a (b integer REFERENCES s.k1 (b))`)
	want = state()
	// Again over what is there, it changes nothing.
	o.Verb, o.IfNotExists = ScriptCreate, true
	script, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTable(l.ctx, "s", "k1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.conn.Exec(l.ctx, script); err == nil {
		t.Error("a second k1_pkey was added")
	}
	if got := state(); !slices.Equal(got, want) {
		t.Errorf("over what is there:\ngot  %q\nwant %q", got, want)
	}
	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	l.recreate()
	l.exec(l.conn, r.String())
	if got := state(); !slices.Equal(got, want) {
		t.Errorf("database:\ngot  %q\nwant %q\n%s", got, want, r)
	}
}
