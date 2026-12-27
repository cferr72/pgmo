//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptConstraintForeignKeyCopyNames: a partitioned table's foreign key
// made again leaves its partitions' copies their names and comments.
func TestLiveScriptConstraintForeignKeyCopyNames(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`,
		`CREATE TABLE public.r (id integer PRIMARY KEY)`,
		`CREATE TABLE public.r2 (id integer PRIMARY KEY)`,
		`CREATE TABLE public.p (k integer, CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE) PARTITION BY LIST (k)`,
		`CREATE TABLE public.same PARTITION OF public.p FOR VALUES IN (1)`,
		`COMMENT ON CONSTRAINT fk ON public.same IS 'same'`,
		// Attached with its key.
		`CREATE TABLE "A a"."T t" (x integer, k integer, CONSTRAINT "O o" FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE)`,
		`ALTER TABLE "A a"."T t" DROP COLUMN x`,
		`ALTER TABLE public.p ATTACH PARTITION "A a"."T t" FOR VALUES IN (2)`,
		`COMMENT ON CONSTRAINT "O o" ON "A a"."T t" IS 'it''s attached'`,
		// Copies of a renamed copy, under its name, the key's and another.
		`CREATE TABLE public.mid PARTITION OF public.p FOR VALUES IN (3, 4, 5) PARTITION BY LIST (k)`,
		`CREATE TABLE public.leaf1 PARTITION OF public.mid FOR VALUES IN (3)`,
		`CREATE TABLE public.leaf2 PARTITION OF public.mid FOR VALUES IN (4)`,
		`CREATE TABLE public.leaf3 PARTITION OF public.mid FOR VALUES IN (5)`,
		`ALTER TABLE public.mid RENAME CONSTRAINT fk TO midk`,
		`ALTER TABLE public.leaf2 RENAME CONSTRAINT fk TO midk`,
		`ALTER TABLE public.leaf3 RENAME CONSTRAINT fk TO deep`,
		`COMMENT ON CONSTRAINT fk ON public.leaf1 IS 'leaf1'`,
		`COMMENT ON CONSTRAINT midk ON public.leaf2 IS 'leaf2'`,
		// The key's name is another constraint's.
		`CREATE TABLE public.taken (k integer, CONSTRAINT fk CHECK (k > 0), CONSTRAINT mine FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE)`,
		`ALTER TABLE public.p ATTACH PARTITION public.taken FOR VALUES IN (6)`,
		// Beside a key of the partition's own like it, and another key.
		`CREATE TABLE public.own PARTITION OF public.p FOR VALUES IN (7)`,
		`ALTER TABLE public.own RENAME CONSTRAINT fk TO zcopy`,
		`ALTER TABLE public.own ADD CONSTRAINT alike FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE`,
		`ALTER TABLE public.p ADD CONSTRAINT unlike FOREIGN KEY (k) REFERENCES public.r2`,
		`ALTER TABLE public.same RENAME CONSTRAINT unlike TO other`,
		// To a partitioned table, for whose partitions the server makes keys of
		// its own.
		`CREATE TABLE public.rp (id integer PRIMARY KEY) PARTITION BY LIST (id)`,
		`CREATE TABLE public.rp1 PARTITION OF public.rp FOR VALUES IN (1)`,
		`CREATE TABLE public.h (k integer) PARTITION BY LIST (k)`,
		`CREATE TABLE public.h1 (k integer REFERENCES public.rp)`,
		`ALTER TABLE public.h ATTACH PARTITION public.h1 FOR VALUES IN (1)`,
		`ALTER TABLE public.h ADD CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.rp`,
		`INSERT INTO public.r SELECT generate_series(1, 7)`,
		`INSERT INTO public.r2 SELECT generate_series(1, 7)`,
		`INSERT INTO public.p SELECT generate_series(1, 7)`)
	tables := []string{"p", "h"}
	if l.num >= 180000 {
		l.exec(l.conn,
			`CREATE TABLE public.n (k integer, CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r NOT ENFORCED) PARTITION BY LIST (k)`,
			`CREATE TABLE public.n1 PARTITION OF public.n FOR VALUES IN (1)`,
			`ALTER TABLE public.n1 RENAME CONSTRAINT fk TO nk`,
			`CREATE TABLE public.v (k integer) PARTITION BY LIST (k)`,
			`CREATE TABLE public.v1 PARTITION OF public.v FOR VALUES IN (99)`,
			`INSERT INTO public.v VALUES (99)`,
			`ALTER TABLE public.v ADD CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r NOT VALID`,
			`ALTER TABLE public.v1 RENAME CONSTRAINT fk TO vk`)
		tables = append(tables, "n", "v")
	}
	keys := func() []string {
		t.Helper()
		// Not the copies for the partitions of a referenced table, whose names
		// are the server's.
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s %s of %s %s: %s, local=%s %s, %s', co.conrelid::pg_catalog.regclass, co.conname,
				pco.conrelid::pg_catalog.regclass, pco.conname, pg_catalog.pg_get_constraintdef(co.oid), co.conislocal, co.coninhcount,
				pg_catalog.obj_description(co.oid, 'pg_constraint')) COLLATE "C"
			FROM pg_catalog.pg_constraint co LEFT JOIN pg_catalog.pg_constraint pco ON pco.oid = co.conparentid
			WHERE co.contype IN ('f', 'c') AND co.conrelid <> 0 AND co.connamespace <> 'information_schema'::pg_catalog.regnamespace
				AND pco.conrelid IS DISTINCT FROM co.conrelid ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	script := func(table string, verb ScriptVerb) string {
		t.Helper()
		o := DefaultScriptOptions()
		o.Verb = verb
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptConstraint(l.ctx, "public", table, "fk")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	want := keys()
	for _, table := range tables {
		remake, create, drop := script(table, ScriptDropAndCreate), script(table, ScriptCreate), script(table, ScriptDrop)
		if _, err := l.conn.Exec(l.ctx, remake); err != nil {
			t.Errorf("%s: %v\n%s", table, err, remake)
			continue
		}
		if got := keys(); !slices.Equal(got, want) {
			t.Errorf("%s remade:\ngot  %q\nwant %q\n%s", table, got, want, remake)
		}
		l.exec(l.conn, drop)
		if _, err := l.conn.Exec(l.ctx, create); err != nil {
			t.Errorf("%s: %v\n%s", table, err, create)
			continue
		}
		if table == "p" {
			want = keys() // own's two keys may change places: no script of a CREATE alone tells them apart
			continue
		}
		if got := keys(); !slices.Equal(got, want) {
			t.Errorf("%s created:\ngot  %q\nwant %q\n%s", table, got, want, create)
		}
	}
}
