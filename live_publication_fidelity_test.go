//go:build livedb

package pgmo

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptFidelityPublications is the fidelity oracle over conversions,
// transforms with functions using them, and publications of every shape.
func TestLiveScriptFidelityPublications(t *testing.T) {
	bin, err := exec.LookPath("pg_dump")
	if err != nil {
		t.Skip("no pg_dump on PATH")
	}
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "S s"`,
		`CREATE SCHEMA a`,
		`CREATE CONVERSION "S s"."My conv" FOR 'LATIN1' TO 'UTF8' FROM iso8859_1_to_utf8`,
		`CREATE DEFAULT CONVERSION "S s".d FOR 'UTF8' TO 'LATIN1' FROM utf8_to_iso8859_1`,
		`COMMENT ON CONVERSION "S s".d IS 'it''s'`,
		`CREATE TYPE a.mood AS ENUM ('ok')`,
		`CREATE TRANSFORM FOR a.mood LANGUAGE sql (FROM SQL WITH FUNCTION prsd_lextype(internal))`,
		`CREATE TRANSFORM FOR integer LANGUAGE sql (FROM SQL WITH FUNCTION prsd_lextype(internal), TO SQL WITH FUNCTION int4recv(internal))`,
		`COMMENT ON TRANSFORM FOR integer LANGUAGE sql IS 'it''s'`,
		`CREATE FUNCTION a.f(integer) RETURNS integer LANGUAGE sql TRANSFORM FOR TYPE integer AS 'SELECT 1'`,
		`CREATE FUNCTION a.pos(integer) RETURNS boolean IMMUTABLE LANGUAGE sql AS 'SELECT $1 > 0'`,
		`CREATE VIEW a.v AS SELECT a.f(1) AS a`,
		`CREATE TABLE "S s"."T t" (id integer PRIMARY KEY, "My col" text, g integer GENERATED ALWAYS AS (id * 2) STORED)`,
		`CREATE TABLE a.kid () INHERITS ("S s"."T t")`,
		`CREATE TABLE a.p (id integer) PARTITION BY LIST (id)`,
		`CREATE TABLE a.p1 PARTITION OF a.p FOR VALUES IN (1)`,
		`CREATE PUBLICATION nothing`,
		`CREATE PUBLICATION "All of it" FOR ALL TABLES WITH (publish = '')`,
		`COMMENT ON PUBLICATION "All of it" IS 'it''s'`,
		`CREATE PUBLICATION one FOR TABLE ONLY "S s"."T t" (id, "My col") WHERE (id > 0 AND "My col" <> 'it''s') WITH (publish = 'insert, truncate')`,
		`CREATE PUBLICATION tree FOR TABLE "S s"."T t", a.p WITH (publish_via_partition_root)`,
		`CREATE PUBLICATION mixed FOR TABLE a.p1, TABLES IN SCHEMA "S s", a`,
	)
	if l.num >= 180000 {
		l.exec(l.conn, `CREATE PUBLICATION gen FOR TABLE ONLY "S s"."T t" WITH (publish_generated_columns = stored)`)
	}
	if l.num >= 190000 {
		l.exec(l.conn,
			`CREATE SEQUENCE "S s".q`,
			`CREATE PUBLICATION seqs FOR ALL SEQUENCES`,
			`CREATE PUBLICATION every FOR ALL TABLES, ALL SEQUENCES`,
			`CREATE PUBLICATION exc FOR ALL TABLES EXCEPT (TABLE "S s"."T t", a.p)`,
			`CREATE PUBLICATION "Exc 2" FOR ALL TABLES EXCEPT (TABLE ONLY "S s"."T t"), ALL SEQUENCES WITH (publish = 'insert')`,
		)
		p := l.s.DatabaseRef(l.db).PublicationRef("exc")
		names := func(ts []*PublicationTable, err error) (out []string) {
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range ts {
				out = append(out, x.Name)
			}
			return out
		}
		if got := names(p.Tables(l.ctx)); len(got) != 0 {
			t.Errorf("the tables EXCEPT leaves out read as published: %q", got)
		}
		if got := names(p.ExceptTables(l.ctx)); !slices.Equal(got, []string{"T t", "kid", "p"}) {
			t.Errorf("ExceptTables = %q", got)
		}
	}
	for _, d := range l.fidelityDiff(bin) {
		t.Errorf("difference: %s", d)
	}
}

// TestLiveScriptTablePublications: DROP and CREATE of a table leaves it in the
// publications it was in, with its column list and row filter.
func TestLiveScriptTablePublications(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "S s"`,
		`CREATE FUNCTION "S s".pos(integer) RETURNS boolean IMMUTABLE LANGUAGE sql AS 'SELECT $1 > 0'`,
		`CREATE TABLE "S s"."T t" (id integer PRIMARY KEY, dropped integer, "My col" text, z integer)`,
		`ALTER TABLE "S s"."T t" DROP COLUMN dropped`,
		`CREATE TABLE "S s".kid () INHERITS ("S s"."T t")`,
		`CREATE TABLE "S s".p (id integer) PARTITION BY LIST (id)`,
		`CREATE TABLE "S s".p1 PARTITION OF "S s".p FOR VALUES IN (1)`,
		`CREATE TABLE "S s".plain (id integer)`,
		`CREATE PUBLICATION everything FOR ALL TABLES`,
		`CREATE PUBLICATION whole FOR TABLES IN SCHEMA "S s"`,
		`CREATE PUBLICATION "A pub" FOR TABLE ONLY "S s"."T t" (z, id) WHERE (id > 0 AND z <> 3), "S s".p1 WHERE (id = 1)`,
		`CREATE PUBLICATION b FOR TABLE ONLY "S s"."T t", ONLY "S s".kid, "S s".p`)
	extra := 0
	if l.num >= 190000 {
		l.exec(l.conn, `CREATE PUBLICATION x FOR ALL TABLES EXCEPT (TABLE ONLY "S s"."T t", ONLY "S s".kid, "S s".p), ALL SEQUENCES`)
		extra = 1 // one more publication names each table but the partition
	}
	members := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.format('%s %s %s %s', p.pubname, (pg_catalog.pg_identify_object(1259, pr.prrelid, 0)).identity,
				(SELECT pg_catalog.array_agg(a.attname ORDER BY a.attnum) FROM pg_catalog.pg_attribute a
					WHERE a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)),
				pg_catalog.pg_get_expr(pr.prqual, pr.prrelid))
			|| `+colSince(l.num, PostgreSQL19, "CASE WHEN pr.prexcept THEN ' except' ELSE '' END", "''")+`
			FROM pg_catalog.pg_publication_rel pr JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	script := func(verb ScriptVerb, qualify bool, name string) string {
		t.Helper()
		o := DefaultScriptOptions()
		o.Verb, o.SchemaQualify = verb, qualify
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTable(l.ctx, "S s", name)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	want := members()
	if len(want) != 5+3*extra {
		t.Fatalf("fixture: %q", want)
	}
	for _, qualify := range []bool{true, false} {
		path := "pg_catalog, pg_temp"
		if !qualify {
			path = `"S s", ` + path
		}
		l.exec(l.conn, "SET search_path = "+path)
		// A child or partition first: its parent's DROP is refused or takes it.
		for _, tc := range []struct {
			name string
			adds int
		}{{"kid", 1 + extra}, {"p1", 1}, {"plain", 0}} {
			s := script(ScriptDropAndCreate, qualify, tc.name)
			if _, err := l.conn.Exec(l.ctx, s); err != nil {
				t.Fatalf("%s: %v\n%s", tc.name, err, s)
			}
			if got := members(); !slices.Equal(got, want) || strings.Count(s, "ALTER PUBLICATION") != tc.adds {
				t.Errorf("%s:\ngot  %q\nwant %q\n%s", tc.name, got, want, s)
			}
			for _, verb := range []ScriptVerb{ScriptCreate, ScriptDrop, ScriptAlter} {
				if s := script(verb, qualify, tc.name); strings.Contains(s, "PUBLICATION") {
					t.Errorf("%s, %s names a publication:\n%s", tc.name, verb, s)
				}
			}
		}
		// The parents, their children scripted after them.
		for parent, child := range map[string]string{"T t": "kid", "p": "p1"} {
			again := script(ScriptDropAndCreate, qualify, child)
			_, again, _ = strings.Cut(again, ";\n") // but its DROP
			l.exec(l.conn, script(ScriptDrop, qualify, child))
			s := script(ScriptDropAndCreate, qualify, parent)
			l.exec(l.conn, s, again)
			if got := members(); !slices.Equal(got, want) {
				t.Errorf("%s:\ngot  %q\nwant %q\n%s", parent, got, want, s)
			}
		}
	}
}
