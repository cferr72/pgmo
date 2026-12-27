//go:build livedb

package pgmo

import (
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptCopyNames: the script of a database replays where a relation
// has the name the server gives another table's index made with its parent's.
func TestLiveScriptCopyNames(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn, `CREATE SCHEMA s`)
	// Each partition's copy of the key is renamed, and its name taken.
	for i, taker := range []string{
		`CREATE TABLE s.a0 (b integer); CREATE INDEX y0_a_key ON s.a0 (b)`,
		`CREATE TABLE s.z1 (b integer CONSTRAINT y1_a_key UNIQUE)`,
		`CREATE TABLE s.y2_a_key (b integer)`,
		`CREATE VIEW s.y3_a_key AS SELECT 1 AS x`,
		`CREATE MATERIALIZED VIEW s.y4_a_key AS SELECT 1 AS x`,
		`CREATE TABLE s.z5 (b integer GENERATED ALWAYS AS IDENTITY (SEQUENCE NAME s.y5_a_key))`,
		`CREATE SEQUENCE s.y6_a_key`,
		// The first is made before the partition, whose index then gets a number.
		`CREATE TABLE s.a7 (b integer CONSTRAINT y7_a_key UNIQUE); CREATE TABLE s.z7 (b integer CONSTRAINT y7_a_key1 UNIQUE)`,
		`CREATE MATERIALIZED VIEW s.z8 AS SELECT 1 AS b; CREATE INDEX y8_a_key ON s.z8 (b)`,
	} {
		parent, part := fmt.Sprintf("s.p%d", i), fmt.Sprintf("s.y%d", i)
		l.exec(l.conn, `CREATE TABLE `+parent+` (a integer UNIQUE, b integer) PARTITION BY LIST (a)`,
			`CREATE TABLE `+part+` PARTITION OF `+parent+` FOR VALUES IN (1)`,
			`ALTER INDEX `+part+`_a_key RENAME TO `+fmt.Sprintf("own%d", i))
		l.exec(l.conn, taker)
	}
	l.exec(l.conn,
		// Each partition has a key named as the other's copy.
		`CREATE TABLE s.v (a integer UNIQUE, b integer) PARTITION BY LIST (a)`,
		`CREATE TABLE s.w (a integer UNIQUE, b integer) PARTITION BY LIST (a)`,
		`CREATE TABLE s.v1 PARTITION OF s.v FOR VALUES IN (1)`,
		`CREATE TABLE s.w1 PARTITION OF s.w FOR VALUES IN (1)`,
		`ALTER INDEX s.v1_a_key RENAME TO ownv`,
		`ALTER INDEX s.w1_a_key RENAME TO ownw`,
		`ALTER TABLE s.v1 ADD CONSTRAINT w1_a_key UNIQUE (b)`,
		`ALTER TABLE s.w1 ADD CONSTRAINT v1_a_key UNIQUE (b)`,
		// On an expression.
		`CREATE TABLE s.e (a integer, b integer) PARTITION BY LIST (a)`,
		`CREATE INDEX ei ON s.e ((a + b))`,
		`CREATE TABLE s.e1 PARTITION OF s.e FOR VALUES IN (1)`,
		`ALTER INDEX s.e1_expr_idx RENAME TO owne`,
		`CREATE VIEW s.e1_expr_idx AS SELECT 1 AS x`,
		// Two partitions' copies with one default name: the second has it, the
		// first another, and a table the one the server gave the second.
		`CREATE TABLE s.g (a_b integer UNIQUE) PARTITION BY LIST (a_b)`,
		`CREATE TABLE s.h (b integer UNIQUE) PARTITION BY LIST (b)`,
		`CREATE TABLE s.g1 PARTITION OF s.g FOR VALUES IN (1)`,
		`CREATE TABLE s.g1_a PARTITION OF s.h FOR VALUES IN (1)`,
		`ALTER INDEX s.g1_a_b_key RENAME TO owng`,
		`ALTER INDEX s.g1_a_b_key1 RENAME TO g1_a_b_key`,
		`CREATE TABLE s.g1_a_b_key1 (b integer)`,
		// One partition's, on an expression and on a column of that name.
		`CREATE TABLE s.k (a integer, expr integer) PARTITION BY LIST (a)`,
		`CREATE INDEX k1i ON s.k ((a + 1))`,
		`CREATE INDEX k2i ON s.k (expr)`,
		`CREATE TABLE s.k1 PARTITION OF s.k FOR VALUES IN (1)`,
		`ALTER INDEX s.k1_expr_idx RENAME TO ownk`,
		`ALTER INDEX s.k1_expr_idx1 RENAME TO k1_expr_idx`)
	state := func() []string {
		t.Helper()
		l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s %s: %s, of %s', c.relkind, c.relname,
				pg_catalog.pg_get_indexdef(i.indexrelid), h.inhparent::pg_catalog.regclass) COLLATE "C"
			FROM pg_catalog.pg_class c
			LEFT JOIN pg_catalog.pg_index i ON i.indexrelid = c.oid
			LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = c.oid
			WHERE c.relnamespace = 's'::pg_catalog.regnamespace ORDER BY 1`)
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
	l.recreate()
	if _, err := l.conn.Exec(l.ctx, r.String()); err != nil {
		t.Fatalf("%v\n%s", err, r)
	}
	if got := state(); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q\n%s", got, want, r)
	}
}

// TestLiveScriptTableCopyNames: a partition's script gives its index the name it
// has where the server may give that first to another of the partition's, on an
// expression.
func TestLiveScriptTableCopyNames(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn, `CREATE SCHEMA s`,
		`CREATE TABLE s.k (a integer, expr integer) PARTITION BY LIST (a)`,
		`CREATE INDEX k1i ON s.k ((a + 1))`,
		`CREATE INDEX k2i ON s.k (expr)`,
		`CREATE TABLE s.k1 PARTITION OF s.k FOR VALUES IN (1)`,
		`ALTER INDEX s.k1_expr_idx RENAME TO ownk`,
		`ALTER INDEX s.k1_expr_idx1 RENAME TO k1_expr_idx`)
	l.checkPartitionScripts("k1")
}
