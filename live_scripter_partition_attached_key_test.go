//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptPartitionAttachedKeys: the script of a partition keeps a key of
// its own that is attached to a plain index of the parent's and like another
// attached index. ATTACH PARTITION gives each of the parent's indexes, the
// oldest first, the first that fits.
func TestLiveScriptPartitionAttachedKeys(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		// Like the copy of the parent's key; under the server's name for that;
		// itself partitioned, the copy with parameters of its own; and with the
		// columns in another order, and a key attached to nothing.
		`CREATE TABLE s.y (a integer NOT NULL, b integer, CONSTRAINT yk UNIQUE (a)) PARTITION BY LIST (a)`,
		`CREATE TABLE s.y1 (a integer NOT NULL, b integer, CONSTRAINT y1c UNIQUE (a))`,
		`CREATE TABLE s.y2 (a integer NOT NULL, b integer, CONSTRAINT y2c UNIQUE (a) WITH (fillfactor = 70))`,
		`CREATE TABLE s.y3 (a integer NOT NULL, b integer, CONSTRAINT y3c UNIQUE (a) WITH (fillfactor = 50)) PARTITION BY LIST (a)`,
		`CREATE TABLE s.y4 (b integer, a integer NOT NULL, CONSTRAINT y4c UNIQUE (a))`,
		`ALTER TABLE s.y ATTACH PARTITION s.y1 FOR VALUES IN (1)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y2 FOR VALUES IN (2)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y3 FOR VALUES IN (3)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y4 FOR VALUES IN (4)`,
		`ALTER TABLE s.y1 ADD CONSTRAINT own1 UNIQUE (a) WITH (fillfactor = 60)`,
		`ALTER TABLE s.y2 ADD CONSTRAINT y2_a_key UNIQUE (a)`,
		`ALTER TABLE s.y3 ADD CONSTRAINT own3 UNIQUE (a)`,
		`ALTER TABLE s.y4 ADD CONSTRAINT own4 UNIQUE (a)`,
		`CREATE UNIQUE INDEX yi ON s.y (a)`,
		`ALTER TABLE s.y3 ADD CONSTRAINT a_free3 UNIQUE (a)`,
		`ALTER TABLE s.y4 ADD CONSTRAINT a_free4 UNIQUE (a)`,
		`COMMENT ON CONSTRAINT own1 ON s.y1 IS 'its own'`,
		`COMMENT ON CONSTRAINT y1c ON s.y1 IS 'a copy'`,
		`ALTER TABLE s.y1 REPLICA IDENTITY USING INDEX own1`,
		// Beside a plain copy, the key on the later of two plain indexes; and
		// two keys, whose names sort the other way.
		`CREATE TABLE s.p (a integer NOT NULL, b integer) PARTITION BY LIST (a)`,
		`CREATE UNIQUE INDEX pi ON s.p (a)`,
		`CREATE UNIQUE INDEX pj ON s.p (a)`,
		`CREATE TABLE s.p1 (a integer NOT NULL, b integer)`,
		`CREATE UNIQUE INDEX p1_plain ON s.p1 (a) WITH (fillfactor = 80)`,
		`ALTER TABLE s.p1 ADD CONSTRAINT own5 UNIQUE (a)`,
		`ALTER TABLE s.p ATTACH PARTITION s.p1 FOR VALUES IN (1)`,
		`CREATE TABLE s.p2 (a integer NOT NULL, b integer, CONSTRAINT z UNIQUE (a))`,
		`ALTER TABLE s.p2 ADD CONSTRAINT c UNIQUE (a)`,
		`ALTER TABLE s.p ATTACH PARTITION s.p2 FOR VALUES IN (2)`,
		// A level below the top.
		`CREATE TABLE s.x (a integer NOT NULL, b integer, CONSTRAINT xk PRIMARY KEY (a)) PARTITION BY LIST (a)`,
		`CREATE TABLE s.xm PARTITION OF s.x FOR VALUES IN (1, 2) PARTITION BY LIST (a)`,
		`CREATE UNIQUE INDEX xi ON s.x (a)`,
		`ALTER INDEX s.xm_a_idx RENAME TO "Xm i"`,
		`CREATE TABLE s.x1 (a integer NOT NULL, b integer, CONSTRAINT z_pk PRIMARY KEY (a))`,
		`ALTER TABLE s.x1 ADD CONSTRAINT "own X" UNIQUE (a)`,
		`ALTER TABLE s.xm ATTACH PARTITION s.x1 FOR VALUES IN (1)`)
	if l.s.version.Major() >= 17 {
		// The server never attaches an exclusion constraint's index, but makes one.
		l.exec(l.conn, `ALTER TABLE s.y ADD CONSTRAINT ye EXCLUDE USING btree (a WITH =)`)
	}
	state := func() []string {
		t.Helper()
		l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s, of %s: %s, local %s, valid %s, replica %s, %s', pg_catalog.pg_get_indexdef(i.indexrelid),
				h.inhparent::pg_catalog.regclass, pg_catalog.pg_get_constraintdef(c.oid), c.conislocal, i.indisvalid, i.indisreplident,
				pg_catalog.obj_description(c.oid, 'pg_constraint')) COLLATE "C"
			FROM pg_catalog.pg_index i
			JOIN pg_catalog.pg_class r ON r.oid = i.indrelid
			LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = i.indexrelid
			LEFT JOIN pg_catalog.pg_constraint c ON c.conindid = i.indexrelid AND c.contype IN ('p', 'u', 'x')
			WHERE r.relnamespace = 's'::pg_catalog.regnamespace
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
	for _, name := range []string{"y1", "y2", "y3", "y4", "p1", "p2", "x1"} {
		script, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTable(l.ctx, "s", name)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := l.conn.Begin(l.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(l.ctx, script); err != nil {
			t.Errorf("%s: %v\n%s", name, err, script)
		} else if got := state(); !slices.Equal(got, want) {
			t.Errorf("%s:\ngot  %q\nwant %q\n%s", name, got, want, script)
		}
		if err := tx.Rollback(l.ctx); err != nil {
			t.Fatal(err)
		}
	}
}
