//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptPartitionConstraintNames: the scripts of a partition and of the
// database replay where a CHECK constraint or a foreign key of the partition has
// the name the server gives the copy of its parent's key. In the source, where
// the partition had it when it was attached, the copy got a number.
func TestLiveScriptPartitionConstraintNames(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE TABLE s.r (id integer PRIMARY KEY)`,
		// The parent's own CHECK has the name of a copy as well.
		`CREATE TABLE s.p (k integer, a integer, CONSTRAINT uq UNIQUE (k, a), CONSTRAINT above_k_a_key CHECK (a < 100)) PARTITION BY LIST (k)`,
		`CREATE TABLE s.above PARTITION OF s.p FOR VALUES IN (0)`,
		`CREATE TABLE s.chk (LIKE s.p INCLUDING CONSTRAINTS, CONSTRAINT chk_k_a_key CHECK (a > 0))`,
		`ALTER TABLE s.p ATTACH PARTITION s.chk FOR VALUES IN (1)`,
		`COMMENT ON CONSTRAINT chk_k_a_key ON s.chk IS 'its own'`,
		`COMMENT ON CONSTRAINT chk_k_a_key1 ON s.chk IS 'a copy'`,
		`CREATE TABLE s.fk (LIKE s.p INCLUDING CONSTRAINTS, CONSTRAINT fk_k_a_key FOREIGN KEY (a) REFERENCES s.r)`,
		`ALTER TABLE s.p ATTACH PARTITION s.fk FOR VALUES IN (2)`,
		`CREATE TABLE s.later (LIKE s.p INCLUDING CONSTRAINTS)`,
		`ALTER TABLE s.later ADD CONSTRAINT later_k_a_key CHECK (a > 0) NOT VALID`,
		`ALTER TABLE s.p ATTACH PARTITION s.later FOR VALUES IN (3)`,
		// Its columns in another order: ATTACH PARTITION makes the copy.
		`CREATE TABLE s.turned (a integer, k integer, CONSTRAINT above_k_a_key CHECK (a < 100), CONSTRAINT turned_k_a_key FOREIGN KEY (a) REFERENCES s.r)`,
		`ALTER TABLE s.p ATTACH PARTITION s.turned FOR VALUES IN (4)`,
		// Below another partition.
		`CREATE TABLE s.mid (LIKE s.p INCLUDING CONSTRAINTS, CONSTRAINT mid_k_a_key CHECK (a > 0)) PARTITION BY LIST (k)`,
		`ALTER TABLE s.p ATTACH PARTITION s.mid FOR VALUES IN (5)`,
		`CREATE TABLE s.leaf (LIKE s.mid INCLUDING CONSTRAINTS, CONSTRAINT leaf_k_a_key CHECK (a > 1))`,
		`ALTER TABLE s.mid ATTACH PARTITION s.leaf FOR VALUES IN (5)`,
		// A copy of the parent's foreign key has the name.
		`CREATE TABLE s.q (k integer, a integer, CONSTRAINT uq2 UNIQUE (k, a)) PARTITION BY LIST (k)`,
		`CREATE TABLE s.copy (k integer, a integer, CONSTRAINT copy_k_a_key FOREIGN KEY (a) REFERENCES s.r)`,
		`ALTER TABLE s.q ATTACH PARTITION s.copy FOR VALUES IN (1)`,
		`ALTER TABLE s.q ADD CONSTRAINT qfk FOREIGN KEY (a) REFERENCES s.r`,
		// A primary key; and a plain index, which is no constraint.
		`CREATE TABLE s.e (k integer, a integer, CONSTRAINT e_pk PRIMARY KEY (k)) PARTITION BY LIST (k)`,
		`CREATE INDEX e_i ON s.e (a)`,
		`CREATE TABLE s.prim (k integer NOT NULL, a integer, CONSTRAINT prim_pkey CHECK (a > 0), CONSTRAINT prim_a_idx CHECK (a > 1))`,
		`ALTER TABLE s.e ATTACH PARTITION s.prim FOR VALUES IN (1)`)
	state := func() []string {
		t.Helper()
		l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
		rows, err := l.conn.Query(l.ctx, `SELECT format('%s.%I %s, local %s, of %s: %s', c.conrelid::regclass, c.conname,
				pg_get_constraintdef(c.oid), c.conislocal, up.conrelid::regclass, obj_description(c.oid, 'pg_constraint')) COLLATE "C"
			FROM pg_constraint c LEFT JOIN pg_constraint up ON up.oid = c.conparentid
			WHERE c.contype IN ('f', 'c', 'u', 'p') AND c.connamespace = 's'::regnamespace AND up.conrelid IS DISTINCT FROM c.conrelid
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
	for _, name := range []string{"above", "chk", "fk", "later", "turned", "leaf", "copy", "prim"} {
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
	l.recreate()
	l.exec(l.conn, r.String())
	if got := state(); !slices.Equal(got, want) {
		t.Errorf("database:\ngot  %q\nwant %q\n%s", got, want, r)
	}
}
