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
		// ATTACH PARTITION attaches or makes its copies, by release (attachesExclusions).
		l.exec(l.conn, `ALTER TABLE s.y ADD CONSTRAINT ye EXCLUDE USING btree (a WITH =)`)
	}
	l.checkPartitionScripts("y1", "y2", "y3", "y4", "p1", "p2", "x1")
}

// TestLiveScriptPartitionAttachedExclusions: so does one that also has exclusion
// constraints attached, which keep their parameters and tablespaces. A server
// before 17.11 and 18.5 attaches none and makes its own.
func TestLiveScriptPartitionAttachedExclusions(t *testing.T) {
	l := newLiveScripter(t)
	if !atLeast(int(l.s.Version()), PostgreSQL17) {
		t.Skip("exclusion constraints on partitioned tables need PostgreSQL 17")
	}
	tbsp := pgx.Identifier{l.tbsp}.Sanitize()
	l.exec(l.admin, "SET allow_in_place_tablespaces = on", "CREATE TABLESPACE "+tbsp+" LOCATION ''", "RESET allow_in_place_tablespaces")
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE TABLE s.y (a integer NOT NULL, CONSTRAINT yk UNIQUE (a), CONSTRAINT ye EXCLUDE USING btree (a WITH =) USING INDEX TABLESPACE `+tbsp+`) PARTITION BY LIST (a)`,
		`ALTER TABLE s.y ADD CONSTRAINT ye2 EXCLUDE USING btree (a WITH =)`)
	// Itself partitioned, and not. The first constraint is in the tablespace of
	// the parent's, the second is not; their names sort the other way.
	for _, p := range [][2]string{{"y1", " PARTITION BY LIST (a)"}, {"y2", ""}} {
		l.exec(l.conn,
			`CREATE TABLE s.`+p[0]+` (a integer NOT NULL)`+p[1],
			`ALTER TABLE s.`+p[0]+` ADD CONSTRAINT z_`+p[0]+` EXCLUDE USING btree (a WITH =) WITH (fillfactor = 60) USING INDEX TABLESPACE `+tbsp,
			`ALTER TABLE s.`+p[0]+` ADD CONSTRAINT c_`+p[0]+` EXCLUDE USING btree (a WITH =) WITH (fillfactor = 70)`,
			`ALTER TABLE s.y ATTACH PARTITION s.`+p[0]+` FOR VALUES IN (`+p[0][1:]+`)`,
			`ALTER TABLE s.`+p[0]+` ADD CONSTRAINT own_`+p[0]+` UNIQUE (a)`,
			`ALTER TABLE s.`+p[0]+` ADD CONSTRAINT a_free_`+p[0]+` EXCLUDE USING btree (a WITH =) WITH (fillfactor = 80)`,
			`COMMENT ON CONSTRAINT z_`+p[0]+` ON s.`+p[0]+` IS 'the first'`)
	}
	l.exec(l.conn, `ALTER INDEX s.c_y2 SET TABLESPACE `+tbsp, `CREATE UNIQUE INDEX yi ON s.y (a)`)
	l.checkPartitionScripts("y1", "y2")
}

// TestLiveScriptPartitionKeysBesideForeignKey: the scripts of a partition and of
// the database keep its own keys like the copy of its parent's, where its copy
// of its parent's foreign key has a name of its own: that one is added before
// ATTACH PARTITION, which takes for its copies the first key that fits.
func TestLiveScriptPartitionKeysBesideForeignKey(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE TABLE s.r (id integer PRIMARY KEY)`,
		`CREATE TABLE s.p (k integer NOT NULL, a integer NOT NULL, CONSTRAINT pk UNIQUE (k, a), CONSTRAINT fk FOREIGN KEY (a) REFERENCES s.r) PARTITION BY LIST (k)`,
		// Its own key's name sorts before the copy's; it is the one the server
		// gives the copy; and the partition is itself partitioned, the copy with
		// parameters of its own.
		`CREATE TABLE s.p1 PARTITION OF s.p FOR VALUES IN (1)`,
		`ALTER TABLE s.p1 ADD CONSTRAINT own1 UNIQUE (k, a) WITH (fillfactor = 60)`,
		`COMMENT ON CONSTRAINT own1 ON s.p1 IS 'its own'`,
		`COMMENT ON CONSTRAINT p1_k_a_key ON s.p1 IS 'a copy'`,
		`ALTER TABLE s.p1 REPLICA IDENTITY USING INDEX own1`,
		`CREATE TABLE s.p2 (k integer NOT NULL, a integer NOT NULL, CONSTRAINT z2 UNIQUE (k, a))`,
		`ALTER TABLE s.p ATTACH PARTITION s.p2 FOR VALUES IN (2)`,
		`ALTER TABLE s.p2 ADD CONSTRAINT p2_k_a_key UNIQUE (k, a), ADD CONSTRAINT unlike UNIQUE (a, k)`,
		`CREATE TABLE s.p3 (k integer NOT NULL, a integer NOT NULL, CONSTRAINT z3 UNIQUE (k, a) WITH (fillfactor = 50)) PARTITION BY LIST (k)`,
		`ALTER TABLE s.p ATTACH PARTITION s.p3 FOR VALUES IN (3)`,
		`ALTER TABLE s.p3 ADD CONSTRAINT own3 UNIQUE (k, a)`,
		`ALTER TABLE s.p1 RENAME CONSTRAINT fk TO fk1`,
		`ALTER TABLE s.p2 RENAME CONSTRAINT fk TO fk2`,
		`ALTER TABLE s.p3 RENAME CONSTRAINT fk TO fk3`)
	l.checkPartitionScripts("p1", "p2", "p3")
	want := l.attachedKeyState()
	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	l.recreate()
	l.exec(l.conn, r.String())
	if got := l.attachedKeyState(); !slices.Equal(got, want) {
		t.Errorf("database:\ngot  %q\nwant %q\n%s", got, want, r)
	}
}

// checkPartitionScripts replays the DROP and CREATE script of each partition in
// the schema s, which is to change nothing.
func (l *liveScripter) checkPartitionScripts(names ...string) {
	l.t.Helper()
	want := l.attachedKeyState()
	o := DefaultScriptOptions()
	o.Verb = ScriptDropAndCreate
	for _, name := range names {
		script, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTable(l.ctx, "s", name)
		if err != nil {
			l.t.Fatal(err)
		}
		tx, err := l.conn.Begin(l.ctx)
		if err != nil {
			l.t.Fatal(err)
		}
		if _, err := tx.Exec(l.ctx, script); err != nil {
			l.t.Errorf("%s: %v\n%s", name, err, script)
		} else if got := l.attachedKeyState(); !slices.Equal(got, want) {
			l.t.Errorf("%s:\ngot  %q\nwant %q\n%s", name, got, want, script)
		}
		if err := tx.Rollback(l.ctx); err != nil {
			l.t.Fatal(err)
		}
	}
}

// attachedKeyState describes the indexes and keys of the tables in the schema s.
func (l *liveScripter) attachedKeyState() []string {
	l.t.Helper()
	l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
	rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s in %s, of %s: %s, local %s, valid %s, replica %s, %s', pg_catalog.pg_get_indexdef(i.indexrelid),
			(SELECT ts.spcname FROM pg_catalog.pg_tablespace ts WHERE ts.oid = x.reltablespace),
			h.inhparent::pg_catalog.regclass, pg_catalog.pg_get_constraintdef(c.oid), c.conislocal, i.indisvalid, i.indisreplident,
			pg_catalog.obj_description(c.oid, 'pg_constraint')) COLLATE "C"
		FROM pg_catalog.pg_index i
		JOIN pg_catalog.pg_class r ON r.oid = i.indrelid
		JOIN pg_catalog.pg_class x ON x.oid = i.indexrelid
		LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = i.indexrelid
		LEFT JOIN pg_catalog.pg_constraint c ON c.conindid = i.indexrelid AND c.contype IN ('p', 'u', 'x')
		WHERE r.relnamespace = 's'::pg_catalog.regnamespace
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
