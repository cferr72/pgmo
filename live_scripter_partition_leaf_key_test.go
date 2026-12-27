//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptAttachedKeyBesideCopy: a partition's own key attached to one
// index of its parent's, and like the copy of another, stays attached to it: in
// the database's script the copy is made first, also where the parent's indexes
// are made anew.
func TestLiveScriptAttachedKeyBesideCopy(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE TABLE s.y (a integer NOT NULL, CONSTRAINT yk UNIQUE (a)) PARTITION BY LIST (a)`,
		// Parameters of its own: its copy of yk is made anew.
		`CREATE TABLE s.y1 (a integer NOT NULL, CONSTRAINT y1c UNIQUE (a) WITH (fillfactor = 50)) PARTITION BY LIST (a)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y1 FOR VALUES IN (1, 2, 3)`,
		`CREATE TABLE s.y11 PARTITION OF s.y1 FOR VALUES IN (1)`,
		`ALTER TABLE s.y11 ADD CONSTRAINT leafown UNIQUE (a)`,
		// Under the server's name for the copy, with what refers to it.
		`CREATE TABLE s.y12 PARTITION OF s.y1 FOR VALUES IN (2)`,
		`ALTER INDEX s.y12_a_key RENAME TO y12_copy`,
		`ALTER TABLE s.y12 ADD CONSTRAINT y12_a_key UNIQUE (a)`,
		`COMMENT ON CONSTRAINT y12_a_key ON s.y12 IS 'its own'`,
		`COMMENT ON CONSTRAINT y12_copy ON s.y12 IS 'a copy'`,
		`ALTER TABLE s.y12 REPLICA IDENTITY USING INDEX y12_a_key`,
		`CREATE TABLE s.a0ref (a integer REFERENCES s.y12 (a))`,
		// One level further down.
		`CREATE TABLE s.y13 PARTITION OF s.y1 FOR VALUES IN (3) PARTITION BY LIST (a)`,
		`CREATE TABLE s.y131 PARTITION OF s.y13 FOR VALUES IN (3)`,
		`ALTER TABLE s.y131 ADD CONSTRAINT leafown2 PRIMARY KEY (a)`,
		`CREATE UNIQUE INDEX y1i ON s.y1 (a)`,
		// Two plain indexes, the key attached to the one that sorts last.
		`CREATE TABLE s.p (a integer NOT NULL) PARTITION BY LIST (a)`,
		`CREATE TABLE s.p1 PARTITION OF s.p (CONSTRAINT p1own UNIQUE (a)) FOR VALUES IN (1)`,
		`CREATE UNIQUE INDEX pj ON s.p (a)`,
		`CREATE UNIQUE INDEX pi ON s.p (a)`,
		// Two partitions with a key attached to an index each, and one of them
		// with a key attached to nothing, whose order has to win.
		`CREATE TABLE s.q (a integer NOT NULL) PARTITION BY LIST (a)`,
		`CREATE TABLE s.q1 PARTITION OF s.q (CONSTRAINT q1k UNIQUE (a)) FOR VALUES IN (1)`,
		`CREATE UNIQUE INDEX qi ON s.q (a)`,
		`CREATE TABLE s.q2 PARTITION OF s.q FOR VALUES IN (2)`,
		`ALTER TABLE s.q2 ADD CONSTRAINT q2k UNIQUE (a)`,
		`CREATE UNIQUE INDEX qj ON s.q (a)`,
		`ALTER TABLE s.q2 ADD CONSTRAINT q2own UNIQUE (a)`)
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
	l.recreate()
	l.exec(l.conn, r.String())
	if got := state(); !slices.Equal(got, want) {
		t.Errorf("database:\ngot  %q\nwant %q\n%s", got, want, r)
	}
}
