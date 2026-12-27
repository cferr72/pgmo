//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptRemadePartitionKeys: a partition itself partitioned, whose
// indexes made with its parent's are made anew for their storage parameters,
// keeps its own keys like one of them. ATTACH PARTITION takes such a key for the
// parent's index. The script of the database and the partition's own both replay.
func TestLiveScriptRemadePartitionKeys(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE TABLE s.y (a integer NOT NULL, b integer NOT NULL, CONSTRAINT yk UNIQUE (a), CONSTRAINT yk2 UNIQUE (a, b)) PARTITION BY LIST (a)`,
		// A key like the copy, with all it can have of its own.
		`CREATE TABLE s.y1 (a integer NOT NULL, b integer NOT NULL, CONSTRAINT y1c UNIQUE (a) WITH (fillfactor = 50)) PARTITION BY LIST (a)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y1 FOR VALUES IN (1, 2)`,
		`ALTER TABLE s.y1 ADD CONSTRAINT own UNIQUE (a) WITH (fillfactor = 70)`,
		`COMMENT ON CONSTRAINT own ON s.y1 IS 'its own'`,
		`COMMENT ON INDEX s.own IS 'its index'`,
		`ALTER TABLE ONLY s.y1 REPLICA IDENTITY USING INDEX own`,
		// The columns in another order; a key under the server's name for the
		// copy, and a primary key like the copy without parameters of its own.
		`CREATE TABLE s.y2 (b integer NOT NULL, a integer NOT NULL, CONSTRAINT y2c UNIQUE (a) WITH (fillfactor = 50), CONSTRAINT y2d UNIQUE (a, b)) PARTITION BY LIST (a)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y2 FOR VALUES IN (3, 4)`,
		`ALTER TABLE s.y2 ADD CONSTRAINT y2_a_key UNIQUE (a), ADD CONSTRAINT y2_own PRIMARY KEY (a, b)`)
	// ScriptTable does not make a table's partitions again: these are for the
	// database's script alone. One has a key of its own like its copies.
	leaves := []string{
		`CREATE TABLE s.y11 PARTITION OF s.y1 FOR VALUES IN (1)`,
		`CREATE TABLE s.y12 PARTITION OF s.y1 FOR VALUES IN (2)`,
		`ALTER TABLE s.y12 ADD CONSTRAINT leaf_own UNIQUE (a)`,
		`CREATE TABLE s.y21 PARTITION OF s.y2 FOR VALUES IN (3)`,
		`CREATE TABLE s.r (a integer CONSTRAINT rk REFERENCES s.y1 (a))`}
	state := l.keyState
	want := state()
	o := DefaultScriptOptions()
	o.Verb = ScriptDropAndCreate
	for _, name := range []string{"y1", "y2"} {
		script, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTable(l.ctx, "s", name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.conn.Exec(l.ctx, script); err != nil {
			t.Errorf("%s: %v\n%s", name, err, script)
			break
		}
		if got := state(); !slices.Equal(got, want) {
			t.Errorf("%s:\ngot  %q\nwant %q\n%s", name, got, want, script)
			break
		}
	}
	l.exec(l.conn, leaves...)
	want = state()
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

// TestLiveScriptRemadePartitionAttachedKeys: so does such a key attached to a
// plain index of the parent's, which the database's script makes after it.
func TestLiveScriptRemadePartitionAttachedKeys(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE TABLE s.y (a integer NOT NULL, CONSTRAINT yk UNIQUE (a)) PARTITION BY LIST (a)`,
		`CREATE TABLE s.y1 (a integer NOT NULL, CONSTRAINT y1c UNIQUE (a) WITH (fillfactor = 50)) PARTITION BY LIST (a)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y1 FOR VALUES IN (1, 2)`,
		`CREATE TABLE s.y11 PARTITION OF s.y1 FOR VALUES IN (1)`,
		// With all it can have of its own, and beside another that is not attached.
		`ALTER TABLE s.y1 ADD CONSTRAINT own UNIQUE (a) WITH (fillfactor = 70)`,
		`CREATE UNIQUE INDEX yi ON s.y (a)`,
		`ALTER TABLE s.y1 ADD CONSTRAINT own2 UNIQUE (a)`,
		`COMMENT ON CONSTRAINT own ON s.y1 IS 'its own'`,
		`COMMENT ON INDEX s.own IS 'its index'`,
		`ALTER TABLE ONLY s.y1 REPLICA IDENTITY USING INDEX own`,
		`CREATE TABLE s.r (a integer CONSTRAINT rk REFERENCES s.y1 (a))`,
		// The copy made anew has the name the server gives it.
		`CREATE TABLE s.z (a integer NOT NULL) PARTITION BY LIST (a)`,
		`CREATE UNIQUE INDEX za ON s.z (a)`,
		`CREATE TABLE s.z1 (a integer NOT NULL) PARTITION BY LIST (a)`,
		`CREATE UNIQUE INDEX z1_a_idx ON s.z1 (a) WITH (fillfactor = 50)`,
		`ALTER TABLE s.z ATTACH PARTITION s.z1 FOR VALUES IN (1)`,
		`ALTER TABLE s.z1 ADD CONSTRAINT zown PRIMARY KEY (a)`,
		`CREATE UNIQUE INDEX zi ON s.z (a)`)
	want := l.keyState()
	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	l.recreate()
	l.exec(l.conn, r.String())
	if got := l.keyState(); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q\n%s", got, want, r)
	}
}

// TestLiveScriptRemadePartitionExclusions: so does such a partition with
// exclusion constraints, which a server before 17.11 and 18.5 attaches none of:
// it makes the parent's again, beside one made anew.
func TestLiveScriptRemadePartitionExclusions(t *testing.T) {
	l := newLiveScripter(t)
	if !atLeast(int(l.s.Version()), PostgreSQL17) {
		t.Skip("exclusion constraints on partitioned tables need PostgreSQL 17")
	}
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE TABLE s.y (a integer NOT NULL, CONSTRAINT yk UNIQUE (a), CONSTRAINT ye EXCLUDE USING btree (a WITH =),
			CONSTRAINT ye2 EXCLUDE USING btree (a WITH =) DEFERRABLE) PARTITION BY LIST (a)`,
		`CREATE TABLE s.y1 (a integer NOT NULL, CONSTRAINT y1c UNIQUE (a) WITH (fillfactor = 50)) PARTITION BY LIST (a)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y1 FOR VALUES IN (1, 2)`,
		`ALTER TABLE s.y1 RENAME CONSTRAINT y1_a_excl TO copied`,
		`COMMENT ON CONSTRAINT copied ON s.y1 IS 'the copy'`,
		// One of its own, under the server's name for the copy.
		`ALTER TABLE s.y1 ADD CONSTRAINT y1_a_excl EXCLUDE USING btree (a WITH =)`)
	want := l.keyState()
	o := DefaultScriptOptions()
	o.Verb = ScriptDropAndCreate
	script, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTable(l.ctx, "s", "y1")
	if err != nil {
		t.Fatal(err)
	}
	l.exec(l.conn, script)
	if got := l.keyState(); !slices.Equal(got, want) {
		t.Errorf("table:\ngot  %q\nwant %q\n%s", got, want, script)
	}
	l.exec(l.conn, `CREATE TABLE s.y11 PARTITION OF s.y1 FOR VALUES IN (1)`)
	want = l.keyState()
	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	l.recreate()
	l.exec(l.conn, r.String())
	if got := l.keyState(); !slices.Equal(got, want) {
		t.Errorf("database:\ngot  %q\nwant %q\n%s", got, want, r)
	}
}

// keyState describes the indexes and columns of the tables in the schema s.
func (l *liveScripter) keyState() []string {
	l.t.Helper()
	l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
	rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s, of %s: %s, valid %s, replica %s, %s', pg_catalog.pg_get_indexdef(i.indexrelid),
			h.inhparent::pg_catalog.regclass, pg_catalog.pg_get_constraintdef(c.oid), i.indisvalid, i.indisreplident,
			pg_catalog.concat_ws('; ', pg_catalog.obj_description(c.oid, 'pg_constraint'), pg_catalog.obj_description(i.indexrelid, 'pg_class'))) COLLATE "C"
		FROM pg_catalog.pg_index i
		JOIN pg_catalog.pg_class r ON r.oid = i.indrelid
		LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = i.indexrelid
		LEFT JOIN pg_catalog.pg_constraint c ON c.conindid = i.indexrelid AND c.contype IN ('p', 'u', 'x')
		WHERE r.relnamespace = 's'::pg_catalog.regnamespace
		UNION ALL
		SELECT pg_catalog.format('%s.%s %s %s', a.attrelid::pg_catalog.regclass, a.attname, a.attnum, a.attnotnull) COLLATE "C"
		FROM pg_catalog.pg_attribute a
		JOIN pg_catalog.pg_class r ON r.oid = a.attrelid
		WHERE r.relnamespace = 's'::pg_catalog.regnamespace AND r.relkind IN ('r', 'p') AND a.attnum > 0
		ORDER BY 1`)
	if err != nil {
		l.t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		l.t.Fatal(err)
	}
	return got
}
