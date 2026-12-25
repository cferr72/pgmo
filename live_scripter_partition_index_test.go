//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptPartitionIndexes: a database's script leaves a partition its
// own indexes, a key's too, beside its copies of those like them of the tables
// above.
func TestLiveScriptPartitionIndexes(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`, // sorts before its parent's
		// Own keys, two levels.
		`CREATE TABLE public.v (a integer NOT NULL) PARTITION BY LIST (a)`,
		`CREATE UNIQUE INDEX vi ON public.v (a)`,
		`CREATE TABLE public.v1 PARTITION OF public.v FOR VALUES IN (1)`,
		`ALTER TABLE public.v1 ADD CONSTRAINT v1own UNIQUE (a)`,
		`CREATE TABLE public.v2 PARTITION OF public.v FOR VALUES IN (2)`,
		`ALTER TABLE public.v2 ADD CONSTRAINT v2own PRIMARY KEY (a)`,
		`CREATE TABLE public.v3 PARTITION OF public.v FOR VALUES IN (3)`,
		`ALTER TABLE public.v3 ADD CONSTRAINT v3own UNIQUE (a) DEFERRABLE`,
		`CREATE TABLE public.v4 PARTITION OF public.v FOR VALUES IN (4, 5) PARTITION BY LIST (a)`,
		`CREATE TABLE public.v5 PARTITION OF public.v4 FOR VALUES IN (4)`,
		`ALTER TABLE public.v5 ADD CONSTRAINT v5own UNIQUE (a)`,
		// Own indexes: names before and after the parent's, one the server's
		// default for the copy, one in another order, an expression's.
		`CREATE TABLE public.m (a integer, b integer, c text) PARTITION BY LIST (a)`,
		`CREATE TABLE public.c1 PARTITION OF public.m FOR VALUES IN (1)`,
		`CREATE INDEX ON public.c1 (b)`,
		`CREATE INDEX ON public.c1 (lower(c))`,
		`CREATE TABLE public.n1 PARTITION OF public.m FOR VALUES IN (2)`,
		`CREATE INDEX ON public.m (b)`,
		`CREATE INDEX ON public.m (lower(c))`,
		`CREATE INDEX n1own ON public.n1 (b)`,
		`CREATE TABLE public.d1 PARTITION OF public.m FOR VALUES IN (3)`,
		`CREATE INDEX d1own ON public.d1 (b DESC)`,
		`CREATE TABLE "A a".far (c text, b integer, a integer)`, // columns at other places
		`ALTER TABLE public.m ATTACH PARTITION "A a".far FOR VALUES IN (4)`,
		`CREATE INDEX "O o" ON "A a".far (b)`,
		// The middle's index has parameters of its own, and is made anew.
		`CREATE TABLE public.q (a integer NOT NULL, b integer) PARTITION BY LIST (a)`,
		`CREATE TABLE public.q1 (a integer NOT NULL, b integer) PARTITION BY LIST (a)`,
		`CREATE INDEX q1b ON public.q1 (b) WITH (fillfactor = 50)`,
		`CREATE UNIQUE INDEX q1a ON public.q1 (a) WITH (fillfactor = 60)`,
		`ALTER TABLE public.q ATTACH PARTITION public.q1 FOR VALUES IN (1, 2)`,
		`CREATE INDEX qb ON public.q (b)`,
		`CREATE UNIQUE INDEX qa ON public.q (a)`,
		`CREATE INDEX q1own ON public.q1 (b)`,
		`CREATE TABLE public.a11 PARTITION OF public.q1 FOR VALUES IN (1)`,
		`CREATE INDEX a11own ON public.a11 (b)`,
		`ALTER TABLE public.a11 ADD CONSTRAINT a11key UNIQUE (a)`,
		// A key attached to one index above, and one beside the copy of another.
		`CREATE TABLE public.e (a integer NOT NULL, b integer NOT NULL) PARTITION BY LIST (a)`,
		`CREATE TABLE public.e1 PARTITION OF public.e FOR VALUES IN (1)`,
		`ALTER TABLE public.e1 ADD CONSTRAINT e1ab UNIQUE (a, b)`,
		`CREATE UNIQUE INDEX eab ON public.e (a, b)`, // sorts before the other
		`CREATE UNIQUE INDEX ez ON public.e (a)`,
		`ALTER TABLE public.e1 ADD CONSTRAINT e1a UNIQUE (a)`,
		// Keys with the name the server would give a copy: like that one, like
		// another, like none; in schemas before and after the parent's.
		`CREATE TABLE "A a".t (a integer NOT NULL, b integer NOT NULL, "C" integer) PARTITION BY LIST (a)`,
		`CREATE UNIQUE INDEX t_1 ON "A a".t (a, b)`,
		`CREATE UNIQUE INDEX t_2 ON "A a".t (a)`,
		`CREATE UNIQUE INDEX t_3 ON "A a".t (a, "C")`, // a name the script is not certain of
		`CREATE TABLE "A a".t1 PARTITION OF "A a".t FOR VALUES IN (1)`,
		`ALTER TABLE "A a".t1 ADD CONSTRAINT own UNIQUE (a)`,
		`ALTER INDEX "A a".t1_a_b_idx RENAME TO copied`,
		`ALTER TABLE "A a".t1 ADD CONSTRAINT t1_a_b_idx UNIQUE (a, b)`,
		`CREATE TABLE public.t2 PARTITION OF "A a".t FOR VALUES IN (2)`,
		`ALTER INDEX public.t2_a_idx RENAME TO copied`,
		`ALTER INDEX public.t2_a_b_idx RENAME TO copied2`,
		`ALTER TABLE public.t2 ADD CONSTRAINT t2_a_idx UNIQUE (a, b), ADD CONSTRAINT t2_a_b_idx UNIQUE (b)`,
		`CREATE TABLE public.t3 PARTITION OF "A a".t FOR VALUES IN (3)`,
		`ALTER INDEX public."t3_a_C_idx" RENAME TO copied3`,
		`ALTER TABLE public.t3 ADD CONSTRAINT "t3_a_C_idx" UNIQUE (a, "C")`,
		`CREATE TABLE public.t4 PARTITION OF "A a".t FOR VALUES IN (4, 5) PARTITION BY LIST (a)`,
		`ALTER INDEX public.t4_a_idx RENAME TO copied4`,
		`ALTER TABLE public.t4 ADD CONSTRAINT t4_a_idx UNIQUE (a)`,
		`CREATE TABLE public.t5 PARTITION OF public.t4 FOR VALUES IN (4)`,
		`CREATE TABLE public.u (a integer NOT NULL, b integer) PARTITION BY LIST (a)`,
		`CREATE UNIQUE INDEX u_1 ON public.u (a)`,
		`CREATE TABLE "A a".u1 PARTITION OF public.u FOR VALUES IN (1)`,
		`ALTER INDEX "A a".u1_a_idx RENAME TO copied5`,
		`ALTER TABLE "A a".u1 ADD CONSTRAINT u1_a_idx UNIQUE (b)`,
		// Of two alike above, the second's copy; and beside an attached key.
		`CREATE UNIQUE INDEX u_2 ON public.u (a)`,
		`CREATE TABLE public.u2 PARTITION OF public.u FOR VALUES IN (2)`,
		`ALTER INDEX public.u2_a_idx1 RENAME TO copied6`,
		`ALTER TABLE public.u2 ADD CONSTRAINT u2_a_idx1 UNIQUE (a)`,
		`CREATE TABLE public.x (a integer NOT NULL, b integer NOT NULL) PARTITION BY LIST (a)`,
		`CREATE TABLE public.x1 PARTITION OF public.x FOR VALUES IN (1)`,
		`ALTER TABLE public.x1 ADD CONSTRAINT x1ab UNIQUE (a, b)`,
		`CREATE UNIQUE INDEX xab ON public.x (a, b)`,
		`CREATE UNIQUE INDEX xa ON public.x (a)`,
		`ALTER INDEX public.x1_a_idx RENAME TO copied7`,
		`ALTER TABLE public.x1 ADD CONSTRAINT x1_a_idx UNIQUE (a)`)
	indexes := func() []string {
		t.Helper()
		l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s of %s: %s, %s', i.indexrelid::pg_catalog.regclass, h.inhparent::pg_catalog.regclass,
				pg_catalog.pg_get_indexdef(i.indexrelid), pg_catalog.pg_get_constraintdef(co.oid)) COLLATE "C"
			FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class c ON c.oid = i.indrelid
			LEFT JOIN pg_catalog.pg_inherits h ON h.inhrelid = i.indexrelid
			LEFT JOIN pg_catalog.pg_constraint co ON co.conindid = i.indexrelid AND co.conrelid = i.indrelid
			WHERE c.relnamespace::pg_catalog.regnamespace::pg_catalog.text IN ('public', '"A a"') ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := indexes()
	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	l.recreate()
	l.exec(l.conn, r.String())
	if got := indexes(); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q\n%s", got, want, r)
	}
}
