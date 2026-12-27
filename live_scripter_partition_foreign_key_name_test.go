//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptPartitionForeignKeyNames: the scripts of a partition and of the
// database leave its copies of its parent's foreign keys their names and
// comments.
func TestLiveScriptPartitionForeignKeyNames(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "A a"`,
		`CREATE TABLE public.r (id integer PRIMARY KEY)`,
		`CREATE TABLE public.r2 (id integer PRIMARY KEY)`,
		`CREATE TABLE public.p (k integer, CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE) PARTITION BY LIST (k)`,
		`CREATE TABLE public.same PARTITION OF public.p FOR VALUES IN (1)`,
		`COMMENT ON CONSTRAINT fk ON public.same IS 'same'`,
		// Attached with its key.
		`CREATE TABLE "A a"."T t" (k integer, CONSTRAINT "O o" FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE)`,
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
		// Beside a key of the partition's own like it, with a name before or
		// after it, or the parent's.
		`CREATE TABLE public.own PARTITION OF public.p FOR VALUES IN (7)`,
		`ALTER TABLE public.own RENAME CONSTRAINT fk TO copied`,
		`ALTER TABLE public.own ADD CONSTRAINT alike FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE`,
		`ALTER TABLE public.own ADD CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.r ON DELETE CASCADE`,
		`COMMENT ON CONSTRAINT alike ON public.own IS 'alike'`,
		// Two keys alike, of whose copies one or the other has a name of its own,
		// or each the other's.
		`CREATE TABLE public.two (k integer, CONSTRAINT a FOREIGN KEY (k) REFERENCES public.r, CONSTRAINT b FOREIGN KEY (k) REFERENCES public.r2) PARTITION BY LIST (k)`,
		`ALTER TABLE public.two ADD CONSTRAINT c FOREIGN KEY (k) REFERENCES public.r`,
		`CREATE TABLE public.two1 PARTITION OF public.two FOR VALUES IN (1)`,
		`CREATE TABLE public.two2 PARTITION OF public.two FOR VALUES IN (2)`,
		`CREATE TABLE public.two3 PARTITION OF public.two FOR VALUES IN (3)`,
		`ALTER TABLE public.two1 RENAME CONSTRAINT a TO x`,
		`COMMENT ON CONSTRAINT c ON public.two1 IS 'c'`,
		`ALTER TABLE public.two2 RENAME CONSTRAINT c TO x`,
		`COMMENT ON CONSTRAINT a ON public.two2 IS 'a'`,
		`ALTER TABLE public.two3 RENAME CONSTRAINT a TO x`,
		`ALTER TABLE public.two3 RENAME CONSTRAINT b TO a`,
		`ALTER TABLE public.two3 RENAME CONSTRAINT x TO b`,
		// A partitioned table's own key has the name of the one above.
		`CREATE TABLE public.up (k integer, CONSTRAINT x FOREIGN KEY (k) REFERENCES public.r) PARTITION BY LIST (k)`,
		`CREATE TABLE public.up1 (k integer, CONSTRAINT y FOREIGN KEY (k) REFERENCES public.r) PARTITION BY LIST (k)`,
		`ALTER TABLE public.up ATTACH PARTITION public.up1 FOR VALUES IN (1)`,
		`ALTER TABLE public.up1 ADD CONSTRAINT x FOREIGN KEY (k) REFERENCES public.r2`,
		`CREATE TABLE public.up11 PARTITION OF public.up1 FOR VALUES IN (1)`,
		`COMMENT ON CONSTRAINT x ON public.up11 IS 'x'`,
		`COMMENT ON CONSTRAINT y ON public.up11 IS 'y'`,
		// To a partitioned table, and to the table itself, whose name comes after.
		`CREATE TABLE public.zp (id integer PRIMARY KEY, up integer) PARTITION BY LIST (id)`,
		`CREATE TABLE public.zp1 PARTITION OF public.zp FOR VALUES IN (1)`,
		`ALTER TABLE public.zp ADD CONSTRAINT self FOREIGN KEY (up) REFERENCES public.zp`,
		`ALTER TABLE public.zp1 RENAME CONSTRAINT self TO own_self`,
		`CREATE TABLE public.h (k integer) PARTITION BY LIST (k)`,
		`CREATE TABLE public.h1 (k integer REFERENCES public.zp)`,
		`ALTER TABLE public.h ATTACH PARTITION public.h1 FOR VALUES IN (1)`,
		`ALTER TABLE public.h ADD CONSTRAINT fk FOREIGN KEY (k) REFERENCES public.zp`)
	// Those no other table's key references, nor other partitions are under.
	tables := []ObjectName{{"public", "same"}, {"A a", "T t"}, {"public", "leaf1"}, {"public", "leaf2"}, {"public", "leaf3"},
		{"public", "taken"}, {"public", "own"}, {"public", "two1"}, {"public", "two2"}, {"public", "two3"}, {"public", "up11"}, {"public", "h1"}}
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
		tables = append(tables, ObjectName{"public", "n1"}, ObjectName{"public", "v1"})
	}
	// Not which of two keys alike a copy is of: the server takes either.
	state := func() []string {
		t.Helper()
		l.exec(l.conn, `SET search_path = pg_catalog`) // as the script leaves it
		rows, err := l.conn.Query(l.ctx, `SELECT format('%s.%I %s, of %s: %s', c.conrelid::regclass, c.conname,
				pg_get_constraintdef(c.oid), up.conrelid::regclass, obj_description(c.oid, 'pg_constraint')) COLLATE "C"
			FROM pg_constraint c LEFT JOIN pg_constraint up ON up.oid = c.conparentid
			WHERE c.contype IN ('f', 'c') AND c.conrelid <> 0 AND c.conrelid >= 16384 AND up.conrelid IS DISTINCT FROM c.conrelid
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
	check := func(what, script string) {
		t.Helper()
		got := state()
		if !slices.Equal(got, want) {
			t.Log(script)
		}
		for _, s := range want {
			if !slices.Contains(got, s) {
				t.Errorf("%s: lost %s", what, s)
			}
		}
		for _, s := range got {
			if !slices.Contains(want, s) {
				t.Errorf("%s: made %s", what, s)
			}
		}
	}

	o := DefaultScriptOptions()
	r := l.scriptDatabase(o, ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	database := r.String()
	o.Verb = ScriptDropAndCreate
	for _, n := range tables {
		script, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTable(l.ctx, n.Schema, n.Name)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := l.conn.Begin(l.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(l.ctx, script); err != nil {
			t.Errorf("%s: %v\n%s", n.QualifiedName(), err, script)
		} else {
			check(n.QualifiedName(), script)
		}
		if err := tx.Rollback(l.ctx); err != nil {
			t.Fatal(err)
		}
	}

	l.recreate()
	l.exec(l.conn, database)
	check("database", database)
}
