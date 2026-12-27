//go:build livedb

package pgmo

import (
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/radix29/pgmo/pgsql"
)

// TestLiveScriptOverDefaultPrivileges: the DROP and CREATE script of an object
// leaves its privileges as they were, whatever the default privileges of the
// role running it grant or revoke on what it creates.
func TestLiveScriptOverDefaultPrivileges(t *testing.T) {
	l := newLiveScripter(t)
	own, ro := pgsql.QuoteIdent(l.own), pgsql.QuoteIdent(l.own2)
	l.exec(l.conn,
		`CREATE SCHEMA app`, `CREATE SCHEMA old`,
		// Made before the default privileges: PUBLIC holds EXECUTE and USAGE.
		`CREATE FUNCTION app.before() RETURNS integer LANGUAGE sql AS 'SELECT 1'`,
		`CREATE PROCEDURE app.pr() LANGUAGE sql AS 'SELECT 1'`,
		`CREATE AGGREGATE app.ag(integer) (SFUNC = int4pl, STYPE = integer)`,
		`CREATE TYPE app.ty AS (x integer)`,
		`CREATE DOMAIN app.dom AS integer`,
		`GRANT USAGE ON TYPE app.ty TO `+ro+` WITH GRANT OPTION`,
		`ALTER DEFAULT PRIVILEGES IN SCHEMA app GRANT SELECT ON TABLES TO `+ro,
		`ALTER DEFAULT PRIVILEGES IN SCHEMA app GRANT USAGE ON SEQUENCES TO `+ro,
		`ALTER DEFAULT PRIVILEGES IN SCHEMA app GRANT EXECUTE ON FUNCTIONS TO `+ro,
		`ALTER DEFAULT PRIVILEGES GRANT INSERT ON TABLES TO `+ro+` WITH GRANT OPTION`,
		`ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC`,
		`ALTER DEFAULT PRIVILEGES REVOKE USAGE ON TYPES FROM PUBLIC`,
		`ALTER DEFAULT PRIVILEGES GRANT USAGE ON SCHEMAS TO `+ro,
		`CREATE TABLE app.secret (id integer GENERATED ALWAYS AS IDENTITY, s serial)`,
		`REVOKE ALL ON app.secret, app.secret_id_seq, app.secret_s_seq FROM `+ro,
		`CREATE TABLE app.owned (a integer, b integer)`,
		`REVOKE INSERT ON app.owned FROM `+ro, `GRANT UPDATE (b) ON app.owned TO `+ro,
		`ALTER TABLE app.owned OWNER TO `+own, `REVOKE DELETE ON app.owned FROM `+own,
		`CREATE VIEW app.v AS SELECT 1 AS x`,
		`CREATE MATERIALIZED VIEW app.m AS SELECT 1 AS x`,
		`CREATE FOREIGN DATA WRAPPER w`, `CREATE SERVER srv FOREIGN DATA WRAPPER w`,
		`CREATE FOREIGN TABLE app.ft (a integer) SERVER srv`,
		`REVOKE ALL ON app.v, app.m, app.ft FROM `+ro,
		`CREATE SEQUENCE app.sq`, `REVOKE ALL ON app.sq FROM `+ro,
		`CREATE FUNCTION app.after() RETURNS integer LANGUAGE sql AS 'SELECT 1'`,
		`REVOKE ALL ON FUNCTION app.after() FROM `+ro)
	acls := func() []string {
		t.Helper()
		rows, err := l.conn.Query(l.ctx, `SELECT o.name || ' ' || pg_catalog.pg_get_userbyid(a.grantor) || ' ' ||
				a.grantee::pg_catalog.regrole::pg_catalog.text || ' ' || a.privilege_type || ' ' || a.is_grantable
			FROM (SELECT c.relname::pg_catalog.text, c.relnamespace, COALESCE(c.relacl, pg_catalog.acldefault(
						CASE c.relkind WHEN 'S' THEN 's' ELSE 'r' END::"char", c.relowner)) FROM pg_catalog.pg_class c
						WHERE c.relkind IN ('r', 'v', 'm', 'f', 'S')
				UNION ALL SELECT c.relname || '.' || t.attname, c.relnamespace, t.attacl
						FROM pg_catalog.pg_attribute t JOIN pg_catalog.pg_class c ON c.oid = t.attrelid
				UNION ALL SELECT p.proname, p.pronamespace, COALESCE(p.proacl, pg_catalog.acldefault('f', p.proowner)) FROM pg_catalog.pg_proc p
				UNION ALL SELECT y.typname, y.typnamespace, COALESCE(y.typacl, pg_catalog.acldefault('T', y.typowner)) FROM pg_catalog.pg_type y
						WHERE y.typname IN ('ty', 'dom')
				UNION ALL SELECT n.nspname, n.oid, COALESCE(n.nspacl, pg_catalog.acldefault('n', n.nspowner)) FROM pg_catalog.pg_namespace n
			) AS o(name, nsp, acl)
			JOIN pg_catalog.pg_namespace n ON n.oid = o.nsp
			CROSS JOIN LATERAL pg_catalog.aclexplode(o.acl) AS a
			WHERE n.nspname IN ('app', 'old') ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	want := acls()
	o := DefaultScriptOptions()
	o.Verb = ScriptDropAndCreate
	sc := NewScripter(l.s.DatabaseRef(l.db), o)
	for _, tc := range []struct {
		name   string
		script func() (string, error)
	}{
		{"table", func() (string, error) { return sc.ScriptTable(l.ctx, "app", "secret") }},
		{"table of another owner", func() (string, error) { return sc.ScriptTable(l.ctx, "app", "owned") }},
		{"view", func() (string, error) { return sc.ScriptView(l.ctx, "app", "v") }},
		{"materialized view", func() (string, error) { return sc.ScriptMaterializedView(l.ctx, "app", "m") }},
		{"foreign table", func() (string, error) { return sc.ScriptForeignTable(l.ctx, "app", "ft") }},
		{"sequence", func() (string, error) { return sc.ScriptSequence(l.ctx, "app", "sq") }},
		{"function made before", func() (string, error) { return sc.ScriptFunction(l.ctx, "app", "before", nil) }},
		{"function made after", func() (string, error) { return sc.ScriptFunction(l.ctx, "app", "after", nil) }},
		{"procedure", func() (string, error) { return sc.ScriptProcedure(l.ctx, "app", "pr", nil) }},
		{"aggregate", func() (string, error) { return sc.ScriptAggregate(l.ctx, "app", "ag", nil) }},
		{"type", func() (string, error) { return sc.ScriptType(l.ctx, "app", "ty") }},
		{"domain", func() (string, error) { return sc.ScriptDomain(l.ctx, "app", "dom") }},
		{"schema", func() (string, error) { return sc.ScriptSchema(l.ctx, "old") }},
	} {
		s, err := tc.script()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		l.exec(l.conn, s)
		if got := acls(); !slices.Equal(got, want) {
			t.Errorf("%s:\ngot  %q\nwant %q\n%s", tc.name, got, want, s)
			want = got // the next object's own difference only
		}
	}
}
