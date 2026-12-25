//go:build livedb

package pgmo

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptRestoresLinks: the DROP and CREATE script of an operator, a
// function, and a relation or its part leaves every loose operator family
// member and every DEPENDS ON EXTENSION as it was, and so does the ALTER script
// of what CREATE OR REPLACE takes them from.
func TestLiveScriptRestoresLinks(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "S s"`,
		`CREATE FUNCTION "S s".lt(integer, integer) RETURNS boolean LANGUAGE internal IMMUTABLE STRICT AS 'int4lt'`,
		`CREATE FUNCTION "S s"."C mp"(integer, bigint) RETURNS integer LANGUAGE sql IMMUTABLE AS 'SELECT 0'`,
		`CREATE FUNCTION "S s".op_owned(integer, integer) RETURNS integer LANGUAGE internal IMMUTABLE STRICT AS 'btint4cmp'`,
		`CREATE OPERATOR "S s".<<<# (FUNCTION = "S s".lt, LEFTARG = integer, RIGHTARG = integer)`,
		`CREATE OPERATOR FAMILY "S s"."F 1" USING btree`,
		`CREATE OPERATOR FAMILY "S s".f2 USING btree`,
		`ALTER OPERATOR FAMILY "S s"."F 1" USING btree ADD OPERATOR 1 "S s".<<<# (integer, integer),
			FUNCTION 1 (integer, bigint) "S s"."C mp"(integer, bigint)`,
		`ALTER OPERATOR FAMILY "S s".f2 USING btree ADD OPERATOR 5 "S s".<<<# (integer, integer), FUNCTION 1 (integer, bigint) "S s"."C mp"(integer, bigint)`,
		`CREATE FUNCTION "S s".trg() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN new; END'`,
		`CREATE PROCEDURE "S s".pr(INOUT a integer) LANGUAGE sql AS 'SELECT 1'`,
		`CREATE TABLE "S s"."T t" (a integer PRIMARY KEY, b integer)`,
		`CREATE INDEX "I x" ON "S s"."T t" (b)`,
		`CREATE TRIGGER "G g" BEFORE INSERT ON "S s"."T t" FOR EACH ROW EXECUTE FUNCTION "S s".trg()`,
		`CREATE VIEW "S s".v AS SELECT a FROM "S s"."T t"`,
		`CREATE TRIGGER vg INSTEAD OF INSERT ON "S s".v FOR EACH ROW EXECUTE FUNCTION "S s".trg()`,
		`CREATE MATERIALIZED VIEW "S s".m AS SELECT 1 AS a`,
		`CREATE INDEX mi ON "S s".m (a)`,
		`CREATE TABLE "S s".p (a integer, b integer) PARTITION BY LIST (a)`,
		`CREATE TABLE "S s".p1 PARTITION OF "S s".p FOR VALUES IN (1)`,
		`CREATE INDEX pi ON "S s".p (b)`,
		`CREATE INDEX own ON "S s".p1 (a)`,
		`ALTER FUNCTION "S s"."C mp"(integer, bigint) DEPENDS ON EXTENSION plpgsql`,
		`ALTER PROCEDURE "S s".pr(integer) DEPENDS ON EXTENSION plpgsql`,
		`ALTER INDEX "S s"."I x" DEPENDS ON EXTENSION plpgsql`,
		`ALTER INDEX "S s"."T t_pkey" DEPENDS ON EXTENSION plpgsql`,
		`ALTER TRIGGER "G g" ON "S s"."T t" DEPENDS ON EXTENSION plpgsql`,
		`ALTER TRIGGER vg ON "S s".v DEPENDS ON EXTENSION plpgsql`,
		`ALTER MATERIALIZED VIEW "S s".m DEPENDS ON EXTENSION plpgsql`,
		`ALTER INDEX "S s".mi DEPENDS ON EXTENSION plpgsql`,
		`ALTER INDEX "S s".own DEPENDS ON EXTENSION plpgsql`)
	links := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT pg_catalog.pg_describe_object(d.classid, d.objid, 0)
			FROM pg_catalog.pg_depend d WHERE d.deptype = 'x'
			UNION ALL SELECT pg_catalog.pg_describe_object('pg_catalog.pg_amop'::pg_catalog.regclass, m.oid, 0) FROM pg_catalog.pg_amop m WHERE m.oid >= 16384
			UNION ALL SELECT pg_catalog.pg_describe_object('pg_catalog.pg_amproc'::pg_catalog.regclass, m.oid, 0) FROM pg_catalog.pg_amproc m WHERE m.oid >= 16384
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
	want := links()
	if len(want) != 13 {
		t.Fatalf("fixture: %d links: %q", len(want), want)
	}
	i4, i8 := l.oid(`SELECT 'integer'::pg_catalog.regtype::pg_catalog.oid`), l.oid(`SELECT 'bigint'::pg_catalog.regtype::pg_catalog.oid`)
	for _, qualify := range []bool{true, false} {
		for _, verb := range []ScriptVerb{ScriptDropAndCreate, ScriptAlter} {
			o := DefaultScriptOptions()
			o.Verb, o.SchemaQualify = verb, qualify
			sc := NewScripter(l.s.DatabaseRef(l.db), o)
			for _, tc := range []struct {
				name     string
				restated int // under DROP and CREATE
				replaced int // under ALTER, -1 when that is a plain CREATE
				script   func() (string, error)
			}{
				{"view", 1, 1, func() (string, error) { return sc.ScriptView(l.ctx, "S s", "v") }},
				{"operator", 2, -1, func() (string, error) { return sc.ScriptOperator(l.ctx, "S s", "<<<#", i4, i4) }},
				{"function", 3, 1, func() (string, error) { return sc.ScriptFunction(l.ctx, "S s", "C mp", []OID{i4, i8}) }},
				{"procedure", 1, 1, func() (string, error) { return sc.ScriptProcedure(l.ctx, "S s", "pr", nil) }},
				{"trigger", 1, 1, func() (string, error) { return sc.ScriptTrigger(l.ctx, "S s", "T t", "G g") }},
				{"index", 1, -1, func() (string, error) { return sc.ScriptIndex(l.ctx, "S s", "T t", "I x") }},
				{"materialized view", 2, -1, func() (string, error) { return sc.ScriptMaterializedView(l.ctx, "S s", "m") }},
				{"partition", 1, -1, func() (string, error) { return sc.ScriptTable(l.ctx, "S s", "p1") }},
				{"a function with none", 0, 0, func() (string, error) { return sc.ScriptFunction(l.ctx, "S s", "op_owned", nil) }},
			} {
				s, err := tc.script()
				if err != nil {
					t.Fatalf("%s, %s: %v", tc.name, verb, err)
				}
				n := strings.Count(s, "DEPENDS ON EXTENSION") + strings.Count(s, "ALTER OPERATOR FAMILY")
				if verb == ScriptAlter && tc.replaced < 0 {
					if n != 0 {
						t.Errorf("%s: a CREATE restates %d links:\n%s", tc.name, n, s)
					}
					continue
				}
				if w := map[bool]int{true: tc.replaced, false: tc.restated}[verb == ScriptAlter]; n != w {
					t.Errorf("%s, %s: %d links restated, want %d:\n%s", tc.name, verb, n, w, s)
				}
				l.exec(l.conn, `SET search_path TO "S s"`, s, `RESET search_path`)
				if got := links(); !slices.Equal(got, want) {
					t.Errorf("%s, %s, qualify %v:\ngot  %q\nwant %q\n%s", tc.name, verb, qualify, got, want, s)
				}
			}
		}
	}
	// The table last: its view goes first.
	o := DefaultScriptOptions()
	o.Verb = ScriptDropAndCreate
	sc := NewScripter(l.s.DatabaseRef(l.db), o)
	l.exec(l.conn, `DROP VIEW "S s".v`)
	want = links()
	s, err := sc.ScriptTable(l.ctx, "S s", "T t")
	if err != nil {
		t.Fatal(err)
	}
	l.exec(l.conn, s)
	if got := links(); !slices.Equal(got, want) || len(got) != 12 {
		t.Errorf("table:\ngot  %q\nwant %q\n%s", got, want, s)
	}
}

// TestLiveScriptTableSubscriptions: the DROP and CREATE script of a table a
// subscription replicates into says that it stops, and how to start it again.
func TestLiveScriptTableSubscriptions(t *testing.T) {
	l := newLiveScripter(t)
	sub := `"` + l.role + ` Sub"`
	l.exec(l.conn, `CREATE TABLE public.t (a integer)`,
		`SET client_min_messages = error`,
		`CREATE SUBSCRIPTION `+sub+` CONNECTION 'dbname=none' PUBLICATION p WITH (connect = false, slot_name = NONE)`,
		`RESET client_min_messages`)
	t.Cleanup(func() { l.exec(l.conn, `DROP SUBSCRIPTION `+sub) })
	script := func(verb ScriptVerb) string {
		t.Helper()
		o := DefaultScriptOptions()
		o.Verb = verb
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptTable(l.ctx, "public", "t")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := script(ScriptDropAndCreate); strings.Contains(s, "WARNING") {
		t.Errorf("a table not replicated into:\n%s", s)
	}
	l.exec(l.conn, `INSERT INTO pg_catalog.pg_subscription_rel (srsubid, srrelid, srsubstate)
		SELECT s.oid, 'public.t'::pg_catalog.regclass, 'r' FROM pg_catalog.pg_subscription s JOIN pg_catalog.pg_database d ON d.oid = s.subdbid
		WHERE d.datname = pg_catalog.current_database()`)
	if s := script(ScriptDropAndCreate); !strings.HasPrefix(s, "-- WARNING: DROP TABLE public.t ends its replication") ||
		!strings.Contains(s, "ALTER SUBSCRIPTION "+sub+" REFRESH PUBLICATION\n\nDROP TABLE") {
		t.Errorf("a table replicated into:\n%s", s)
	}
	if s := script(ScriptCreate); strings.Contains(s, "SUBSCRIPTION") {
		t.Errorf("CREATE names the subscription:\n%s", s)
	}
}
