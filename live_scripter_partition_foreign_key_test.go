//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptPartitionForeignKeys: a database's script leaves a partition
// its own foreign key beside its copy of one like it of a table above.
func TestLiveScriptPartitionForeignKeys(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`, // sorts before its parent's
		`CREATE TABLE public.r (id integer PRIMARY KEY)`,
		`CREATE TABLE public.r2 (id integer PRIMARY KEY)`,
		`CREATE TABLE public.p (k integer, CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r) PARTITION BY LIST (k)`,
		`CREATE TABLE public.a1 PARTITION OF public.p FOR VALUES IN (1)`,
		`ALTER TABLE public.a1 ADD CONSTRAINT zz FOREIGN KEY (k) REFERENCES public.r`,
		`CREATE TABLE public.b2 PARTITION OF public.p FOR VALUES IN (2, 3, 4) PARTITION BY LIST (k)`,
		`CREATE TABLE public.a3 PARTITION OF public.b2 FOR VALUES IN (2)`,
		`ALTER TABLE public.b2 ADD CONSTRAINT zz FOREIGN KEY (k) REFERENCES public.r`,
		`CREATE TABLE "A a".a4 PARTITION OF public.b2 FOR VALUES IN (3)`,
		`ALTER TABLE "A a".a4 ADD CONSTRAINT own FOREIGN KEY (k) REFERENCES public.r`,
		// Like its grandparent's alone.
		`CREATE TABLE public.q (k integer, CONSTRAINT qk FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE DEFERRABLE) PARTITION BY LIST (k)`,
		`CREATE TABLE public.m PARTITION OF public.q FOR VALUES IN (1) PARTITION BY LIST (k)`,
		`CREATE TABLE public.c PARTITION OF public.m FOR VALUES IN (1)`,
		`ALTER TABLE public.c ADD CONSTRAINT deep FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE DEFERRABLE`,
		// Added before its parent's of the same name, whose copy got another.
		`CREATE TABLE public.s (k integer) PARTITION BY LIST (k)`,
		`CREATE TABLE public.c1 PARTITION OF public.s FOR VALUES IN (1)`,
		`ALTER TABLE public.c1 ADD CONSTRAINT sk FOREIGN KEY (k) REFERENCES public.r2`,
		`ALTER TABLE public.s ADD CONSTRAINT sk FOREIGN KEY (k) REFERENCES public.r`)
	keys := func() []string {
		t.Helper()
		l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s.%s %s local=%s of %s.%s: %s', c.relnamespace::pg_catalog.regnamespace, c.relname,
				co.conname, co.conislocal, pc.relname, pco.conname, pg_catalog.pg_get_constraintdef(co.oid)) COLLATE "C"
			FROM pg_catalog.pg_constraint co JOIN pg_catalog.pg_class c ON c.oid = co.conrelid
			LEFT JOIN pg_catalog.pg_constraint pco ON pco.oid = co.conparentid LEFT JOIN pg_catalog.pg_class pc ON pc.oid = pco.conrelid
			WHERE co.contype = 'f' ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := keys()
	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	l.recreate()
	l.exec(l.conn, r.String())
	if got := keys(); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q\n%s", got, want, r)
	}
}
