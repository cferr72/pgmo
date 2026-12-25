//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptAttachedPartitionKeys: a partition made apart and attached keeps
// its own keys like an index attached to one of its parent's. ATTACH PARTITION
// takes such a key for the parent's index. The script of the database and the
// partition's own both replay.
func TestLiveScriptAttachedPartitionKeys(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE TABLE s.y (a integer NOT NULL, b integer, CONSTRAINT yk UNIQUE (a)) PARTITION BY LIST (a)`,
		// The columns in another order, and a key like the copy.
		`CREATE TABLE s.y1 (b integer, a integer NOT NULL)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y1 FOR VALUES IN (1)`,
		`ALTER TABLE s.y1 ADD CONSTRAINT own UNIQUE (a)`,
		`COMMENT ON CONSTRAINT own ON s.y1 IS 'its own'`,
		`COMMENT ON CONSTRAINT y1_a_key ON s.y1 IS 'a copy'`,
		`ALTER TABLE s.y1 REPLICA IDENTITY USING INDEX own`,
		// Under the server's name for the copy; and a second one.
		`CREATE TABLE s.y2 (b integer, a integer NOT NULL)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y2 FOR VALUES IN (2)`,
		`ALTER INDEX s.y2_a_key RENAME TO tmp2`,
		`ALTER TABLE s.y2 ADD CONSTRAINT y2_a_key UNIQUE (a), ADD CONSTRAINT y2_more UNIQUE (a) WITH (fillfactor = 50) DEFERRABLE`,
		// Under the name the server gives the copy when a key not like it has
		// the default one.
		`CREATE TABLE s.y3 (b integer, a integer NOT NULL, CONSTRAINT y3_a_key UNIQUE (b))`,
		`ALTER TABLE s.y ATTACH PARTITION s.y3 FOR VALUES IN (3)`,
		`ALTER INDEX s.y3_a_key1 RENAME TO tmp3`,
		`ALTER TABLE s.y3 ADD CONSTRAINT y3_a_key1 UNIQUE (a)`,
		// A primary key, on an itself partitioned one.
		`CREATE TABLE s.y4 (b integer, a integer NOT NULL) PARTITION BY LIST (a)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y4 FOR VALUES IN (4, 5)`,
		`ALTER TABLE s.y4 ADD CONSTRAINT "Y4 own" PRIMARY KEY (a)`,
		// A key attached to a plain index, one like it that sorts before it, and
		// one like neither.
		`CREATE TABLE s.p (a integer NOT NULL, b integer) PARTITION BY LIST (a)`,
		`CREATE UNIQUE INDEX pi ON s.p (a)`,
		`CREATE TABLE s.p1 (a integer NOT NULL, b integer, CONSTRAINT z_attached UNIQUE (a))`,
		`ALTER TABLE s.p ATTACH PARTITION s.p1 FOR VALUES IN (1)`,
		`ALTER TABLE s.p1 ADD CONSTRAINT a_own UNIQUE (a), ADD CONSTRAINT b_own UNIQUE (b)`,
		// The same with the columns in another order.
		`CREATE TABLE s.p2 (b integer, a integer NOT NULL, CONSTRAINT z_attached2 UNIQUE (a))`,
		`ALTER TABLE s.p ATTACH PARTITION s.p2 FOR VALUES IN (2)`,
		`ALTER TABLE s.p2 ADD CONSTRAINT a_own2 UNIQUE (a)`)
	state := func() []string {
		t.Helper()
		l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s, of %s: %s, valid %s, replica %s, %s', pg_catalog.pg_get_indexdef(i.indexrelid),
				h.inhparent::pg_catalog.regclass, pg_catalog.pg_get_constraintdef(c.oid), i.indisvalid, i.indisreplident,
				pg_catalog.obj_description(c.oid, 'pg_constraint')) COLLATE "C"
			FROM pg_catalog.pg_index i
			JOIN pg_catalog.pg_class r ON r.oid = i.indrelid
			LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = i.indexrelid
			LEFT JOIN pg_catalog.pg_constraint c ON c.conindid = i.indexrelid AND c.contype IN ('p', 'u')
			WHERE r.relnamespace = 's'::pg_catalog.regnamespace
			UNION ALL
			SELECT pg_catalog.format('%s.%s %s %s', a.attrelid::pg_catalog.regclass, a.attname, a.attnum, a.attnotnull) COLLATE "C"
			FROM pg_catalog.pg_attribute a
			JOIN pg_catalog.pg_class r ON r.oid = a.attrelid
			WHERE r.relnamespace = 's'::pg_catalog.regnamespace AND r.relkind IN ('r', 'p') AND a.attnum > 0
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
	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	o := DefaultScriptOptions()
	o.Verb = ScriptDropAndCreate
	for _, name := range []string{"y1", "y2", "y3", "y4", "p1", "p2"} {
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
	l.recreate()
	l.exec(l.conn, r.String())
	if got := state(); !slices.Equal(got, want) {
		t.Errorf("database:\ngot  %q\nwant %q\n%s", got, want, r)
	}
}
