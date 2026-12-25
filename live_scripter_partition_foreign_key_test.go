//go:build livedb

package pgmo

import (
	"slices"
	"strings"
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

// TestLiveScriptConstraintPartitionForeignKeys: DROP and CREATE of a partitioned
// table's foreign key leaves partitions their own keys like it, as they were,
// beside their copies of it.
func TestLiveScriptConstraintPartitionForeignKeys(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`,
		`CREATE TABLE public.r (id integer PRIMARY KEY)`,
		`CREATE TABLE public.p (k integer, CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r) PARTITION BY LIST (k)`,
		`CREATE TABLE public.a1 PARTITION OF public.p FOR VALUES IN (1)`,
		`ALTER TABLE public.a1 ADD CONSTRAINT zz FOREIGN KEY (k) REFERENCES public.r`,
		`COMMENT ON CONSTRAINT zz ON public.a1 IS 'its own'`,
		`ALTER TABLE public.a1 ADD CONSTRAINT unlike FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE`,
		`CREATE TABLE public.b2 PARTITION OF public.p FOR VALUES IN (2, 3) PARTITION BY LIST (k)`,
		`CREATE TABLE public.a3 PARTITION OF public.b2 FOR VALUES IN (2)`,
		`ALTER TABLE public.b2 ADD CONSTRAINT zz FOREIGN KEY (k) REFERENCES public.r`,
		`CREATE TABLE "A a"."L l" PARTITION OF public.b2 FOR VALUES IN (3)`,
		`ALTER TABLE "A a"."L l" ADD CONSTRAINT "O o" FOREIGN KEY (k) REFERENCES public.r`,
		`CREATE TABLE public.nv PARTITION OF public.p FOR VALUES IN (4)`,
		`ALTER TABLE public.nv ADD CONSTRAINT zz FOREIGN KEY (k) REFERENCES public.r NOT VALID`,
		// Deferred keys, on a partition with its columns at other places.
		`CREATE TABLE public.d (x integer, k integer, CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r DEFERRABLE INITIALLY DEFERRED) PARTITION BY LIST (k)`,
		`CREATE TABLE public.d1 (k integer, x integer)`,
		`ALTER TABLE public.d ATTACH PARTITION public.d1 FOR VALUES IN (1)`,
		`ALTER TABLE public.d1 ADD CONSTRAINT zz FOREIGN KEY (k) REFERENCES public.r DEFERRABLE INITIALLY DEFERRED`,
		`CREATE TABLE public.e (k integer, CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r DEFERRABLE) PARTITION BY LIST (k)`,
		`CREATE TABLE public.e1 PARTITION OF public.e FOR VALUES IN (1)`,
		`ALTER TABLE public.e1 ADD CONSTRAINT zz FOREIGN KEY (k) REFERENCES public.r DEFERRABLE`,
		// To a partitioned table.
		`CREATE TABLE public.rp (id integer PRIMARY KEY) PARTITION BY LIST (id)`,
		`CREATE TABLE public.rp1 PARTITION OF public.rp FOR VALUES IN (1)`,
		`CREATE TABLE public.h (k integer, CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.rp) PARTITION BY LIST (k)`,
		`CREATE TABLE public.h1 PARTITION OF public.h FOR VALUES IN (1)`,
		`ALTER TABLE public.h1 ADD CONSTRAINT zz FOREIGN KEY (k) REFERENCES public.rp`)
	tables := []string{"p", "d", "e", "h"}
	if l.num >= 180000 {
		l.exec(l.conn,
			`CREATE TABLE public.n (k integer, CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r NOT ENFORCED) PARTITION BY LIST (k)`,
			`CREATE TABLE public.n1 PARTITION OF public.n FOR VALUES IN (1)`,
			`ALTER TABLE public.n1 ADD CONSTRAINT zz FOREIGN KEY (k) REFERENCES public.r NOT ENFORCED`)
		tables = append(tables, "n")
	}
	keys := func() []string {
		t.Helper()
		// Not the copies for the partitions of a referenced table, whose names
		// are the server's.
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s %s of %s: %s, %s', co.conrelid::pg_catalog.regclass, co.conname,
				pco.conrelid::pg_catalog.regclass, pg_catalog.pg_get_constraintdef(co.oid), pg_catalog.obj_description(co.oid, 'pg_constraint')) COLLATE "C"
			FROM pg_catalog.pg_constraint co LEFT JOIN pg_catalog.pg_constraint pco ON pco.oid = co.conparentid
			WHERE co.contype = 'f' AND pco.conrelid IS DISTINCT FROM co.conrelid ORDER BY 1`)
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
	for _, table := range tables {
		o := DefaultScriptOptions()
		o.Verb = ScriptDropAndCreate
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptConstraint(l.ctx, "public", table, "fk")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(s, "unlike") {
			t.Errorf("%s: a key not like it in\n%s", table, s)
		}
		if _, err := l.conn.Exec(l.ctx, s); err != nil {
			t.Fatalf("%s: %v\n%s", table, err, s)
		}
		if got := keys(); !slices.Equal(got, want) {
			t.Errorf("%s:\ngot  %q\nwant %q\n%s", table, got, want, s)
		}
	}
}
