//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo/pgsql"
)

// liveScripter is TestLiveScripter's fixture: a throwaway database holding
// one object of every scripted family, two roles they are owned by and
// granted to, a Server connected to postgres scripting the database through
// its pool (the render transaction on another database), and an admin
// connection to the database.
type liveScripter struct {
	t          *testing.T
	ctx        context.Context
	admin      *pgx.Conn // on postgres, for databases, roles, tablespaces
	conn       *pgx.Conn // on the throwaway database
	s          *Server
	db         string
	own, own2  string
	role, tbsp string
	num        int
}

func (l *liveScripter) exec(conn *pgx.Conn, stmts ...string) {
	l.t.Helper()
	for _, stmt := range stmts {
		if _, err := conn.Exec(l.ctx, stmt); err != nil {
			l.t.Fatalf("%s: %v", stmt, err)
		}
	}
}

func (l *liveScripter) oid(query string) OID {
	l.t.Helper()
	var o OID
	if err := l.conn.QueryRow(l.ctx, query).Scan(&o); err != nil {
		l.t.Fatalf("%s: %v", query, err)
	}
	return o
}

// connectDB (re)opens the admin connection to the throwaway database.
func (l *liveScripter) connectDB() {
	l.t.Helper()
	cfg, err := pgx.ParseConfig(*liveConnString)
	if err != nil {
		l.t.Fatal(err)
	}
	cfg.Database = l.db
	if l.conn, err = pgx.ConnectConfig(l.ctx, cfg); err != nil {
		l.t.Fatal(err)
	}
}

func newLiveScripter(t *testing.T) *liveScripter {
	pool, ctx, done := liveDBTimeout(t, 4*time.Minute)
	t.Cleanup(done)
	stamp := time.Now().UnixNano()
	l := &liveScripter{t: t, ctx: ctx,
		db:   fmt.Sprintf(`pgmo_live_script_%d "D"`, stamp),
		own:  fmt.Sprintf("pgmo_live_script_%d_own", stamp),
		own2: fmt.Sprintf("pgmo_live_script_%d Own'2", stamp),
		role: fmt.Sprintf("pgmo_live_script_%d_r", stamp),
		tbsp: fmt.Sprintf("pgmo_live_script_%d_ts", stamp),
	}
	q := pgsql.QuoteIdent
	cfg, err := pgx.ParseConfig(*liveConnString)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = "postgres"
	if l.admin, err = pgx.ConnectConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		bg := context.Background()
		for _, stmt := range []string{"DROP DATABASE IF EXISTS " + q(l.db) + " WITH (FORCE)",
			"DROP DATABASE IF EXISTS " + q(l.db+"2") + " WITH (FORCE)",
			"DROP TABLESPACE IF EXISTS " + q(l.tbsp),
			"DROP ROLE IF EXISTS " + q(l.role), "DROP ROLE IF EXISTS " + q(l.own), "DROP ROLE IF EXISTS " + q(l.own2)} {
			if _, err := pool.Exec(bg, stmt); err != nil {
				t.Errorf("%s: %v", stmt, err)
			}
		}
		l.admin.Close(bg)
	})
	l.exec(l.admin, "CREATE DATABASE "+q(l.db), "CREATE ROLE "+q(l.own), "CREATE ROLE "+q(l.own2))
	l.connectDB()
	t.Cleanup(func() { l.conn.Close(context.Background()) })
	if l.s, err = Connect(ctx, ConnectionOptions{ConnString: *liveConnString, Database: "postgres",
		ApplicationName: "pgmo - live scripter"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.s.Close)
	l.num = int(l.s.Version())
	return l
}

// fixture creates one object of every database-scoped family the
// Scripter scripts, with the options each script has to restate.
func (l *liveScripter) fixture() {
	own, own2 := pgsql.QuoteIdent(l.own), pgsql.QuoteIdent(l.own2)
	l.exec(l.conn,
		`CREATE SCHEMA "S s" AUTHORIZATION `+own,
		`COMMENT ON SCHEMA "S s" IS 'schema''s'`,
		`GRANT USAGE ON SCHEMA "S s" TO `+own2,
		`ALTER DEFAULT PRIVILEGES FOR ROLE `+own+` IN SCHEMA "S s" GRANT SELECT ON TABLES TO `+own2,
		`CREATE EXTENSION citext WITH SCHEMA "S s"`,
		`CREATE OPERATOR "S s".=~= (FUNCTION = int4eq, LEFTARG = integer, RIGHTARG = integer, NEGATOR = OPERATOR("S s".!~=))`,
		`CREATE EXTENSION btree_gist`,
		`CREATE COLLATION "S s".ci (provider = icu, locale = 'und-u-ks-level2', deterministic = false)`,
		`CREATE COLLATION "S s".cc (lc_collate = 'C', lc_ctype = 'POSIX')`,
		`CREATE TYPE "S s".mood AS ENUM ('sad', 'o''k', 'happy')`,
		`CREATE TYPE "S s".pair AS (a integer, "B" text COLLATE "C")`,
		`CREATE TYPE "S s".fr AS RANGE (subtype = float8, subtype_diff = float8mi)`,
		`CREATE TYPE "S s".shell`,
		`ALTER TYPE "S s".mood OWNER TO `+own,
		`COMMENT ON TYPE "S s".mood IS 'feelings'`,
		`REVOKE USAGE ON TYPE "S s".pair FROM PUBLIC`,
		`CREATE DOMAIN "S s".pos AS integer DEFAULT 1 NOT NULL CONSTRAINT pos_check CHECK (VALUE > 0)`,
		`ALTER DOMAIN "S s".pos ADD CONSTRAINT pos_small CHECK (VALUE < 1000000) NOT VALID`,
		`COMMENT ON DOMAIN "S s".pos IS 'positive'`,
		`CREATE SEQUENCE "S s".seq AS integer START 5 INCREMENT 2 MINVALUE 1 MAXVALUE 1000 CACHE 3 CYCLE`,
		`GRANT USAGE ON SEQUENCE "S s".seq TO `+own2,
		`CREATE FUNCTION "S s".add1(i integer) RETURNS integer LANGUAGE sql IMMUTABLE STRICT AS 'SELECT i + 1'`,
		`REVOKE ALL ON FUNCTION "S s".add1(integer) FROM PUBLIC`,
		`GRANT EXECUTE ON FUNCTION "S s".add1(integer) TO `+own2+` WITH GRANT OPTION`,
		`COMMENT ON FUNCTION "S s".add1(integer) IS 'adds one'`,
		`CREATE FUNCTION "S s".twice(a int) RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT a * 2; END`,
		`CREATE FUNCTION "S s".trg() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RETURN NEW; END$$`,
		`CREATE FUNCTION "S s".evtf() RETURNS event_trigger LANGUAGE plpgsql AS $$BEGIN END$$`,
		`CREATE FUNCTION "S s".pair_text("S s".pair) RETURNS text LANGUAGE sql AS 'SELECT $1::text'`,
		`CREATE PROCEDURE "S s".p(INOUT x integer) LANGUAGE plpgsql SET work_mem = '8MB' AS $$BEGIN x := x + 1; END$$`,
		`ALTER PROCEDURE "S s".p(integer) OWNER TO `+own,
		`CREATE AGGREGATE "S s".mysum(integer) (SFUNC = int4pl, STYPE = integer, INITCOND = '0', PARALLEL = SAFE)`,
		`CREATE AGGREGATE "S s".cnt(*) (SFUNC = int8inc, STYPE = bigint, INITCOND = '0')`,
		`CREATE AGGREGATE "S s".pct(float8 ORDER BY float8) (SFUNC = ordered_set_transition, STYPE = internal,
			FINALFUNC = percentile_cont_float8_final)`,
		`COMMENT ON AGGREGATE "S s".cnt(*) IS 'counts'`,
		`CREATE OPERATOR "S s".=== (FUNCTION = int4eq, LEFTARG = integer, RIGHTARG = integer,
			COMMUTATOR = OPERATOR("S s".===), RESTRICT = eqsel, JOIN = eqjoinsel, MERGES)`,
		`CREATE OPERATOR "S s".!! (FUNCTION = int4um, RIGHTARG = integer)`,
		`CREATE CAST ("S s".mood AS integer) WITH INOUT AS ASSIGNMENT`,
		`CREATE CAST ("S s".pair AS text) WITH FUNCTION "S s".pair_text("S s".pair)`,
		`COMMENT ON CAST ("S s".pair AS text) IS 'pair as text'`,
		`CREATE TEXT SEARCH PARSER "S s".prs (START = prsd_start, GETTOKEN = prsd_nexttoken, END = prsd_end,
			LEXTYPES = prsd_lextype, HEADLINE = prsd_headline)`,
		`CREATE TEXT SEARCH TEMPLATE "S s".tmpl (INIT = dsimple_init, LEXIZE = dsimple_lexize)`,
		`CREATE TEXT SEARCH DICTIONARY "S s".dict (TEMPLATE = snowball, language = 'english', stopwords = 'english')`,
		`CREATE TEXT SEARCH CONFIGURATION "S s".cfg (PARSER = "S s".prs)`,
		`ALTER TEXT SEARCH CONFIGURATION "S s".cfg ADD MAPPING FOR asciiword WITH "S s".dict, english_stem`,
		`ALTER TEXT SEARCH CONFIGURATION "S s".cfg ADD MAPPING FOR int WITH simple`,
		`CREATE LANGUAGE plx HANDLER plpgsql_call_handler INLINE plpgsql_inline_handler VALIDATOR plpgsql_validator`,
		`COMMENT ON LANGUAGE plx IS 'another plpgsql'`,
		`CREATE TABLE "S s".parent (id integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY, label text)`,
		`CREATE TABLE "S s".t (
			id integer GENERATED BY DEFAULT AS IDENTITY,
			name text COLLATE "C" NOT NULL DEFAULT 'x''y',
			m "S s".mood,
			p "S s".pos,
			n numeric(10,2) CHECK (n >= 0),
			g integer GENERATED ALWAYS AS (id * 2) STORED,
			r int4range,
			parent_id integer,
			CONSTRAINT t_pk PRIMARY KEY (id),
			CONSTRAINT t_name_uq UNIQUE (name),
			CONSTRAINT t_excl EXCLUDE USING gist (r WITH &&),
			CONSTRAINT t_fk FOREIGN KEY (parent_id) REFERENCES "S s".parent (id) ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED
		) WITH (fillfactor = 70)`,
		`ALTER TABLE "S s".t ADD CONSTRAINT t_nv CHECK (id < 1000000) NOT VALID`,
		`ALTER TABLE "S s".t ALTER COLUMN name SET STATISTICS 500`,
		`CREATE INDEX t_lower ON "S s".t (lower(name)) INCLUDE (m) WHERE n > 0`,
		`CREATE INDEX t_cl ON "S s".t (p) WITH (fillfactor = 50)`,
		`ALTER TABLE "S s".t CLUSTER ON t_cl`,
		`ALTER TABLE "S s".t ENABLE ROW LEVEL SECURITY`,
		`ALTER TABLE "S s".t FORCE ROW LEVEL SECURITY`,
		`CREATE POLICY pol ON "S s".t AS RESTRICTIVE FOR SELECT TO `+own+`, `+own2+` USING (name <> 'secret')`,
		`CREATE POLICY pol2 ON "S s".t USING (true) WITH CHECK (n > 0)`,
		`CREATE TRIGGER trg BEFORE INSERT OR UPDATE OF name ON "S s".t FOR EACH ROW WHEN (NEW.name IS NOT NULL)
			EXECUTE FUNCTION "S s".trg('a\b', 'x')`,
		`ALTER TABLE "S s".t DISABLE TRIGGER trg`,
		`COMMENT ON TABLE "S s".t IS 'the table'`,
		`COMMENT ON COLUMN "S s".t.name IS 'its name'`,
		`COMMENT ON CONSTRAINT t_fk ON "S s".t IS 'to parent'`,
		`COMMENT ON INDEX "S s".t_lower IS 'by lower name'`,
		`COMMENT ON TRIGGER trg ON "S s".t IS 'fires'`,
		`COMMENT ON POLICY pol ON "S s".t IS 'hides'`,
		`ALTER TABLE "S s".t OWNER TO `+own,
		`GRANT SELECT, INSERT ON "S s".t TO `+own2,
		`GRANT UPDATE (name) ON "S s".t TO `+own2+` WITH GRANT OPTION`,
		`REVOKE TRUNCATE ON "S s".t FROM `+own,
		`CREATE RULE "t neg" AS ON UPDATE TO "S s".t WHERE new.n < 0 DO ALSO UPDATE "S s".parent SET label = 'neg' WHERE id = new.parent_id`,
		`CREATE RULE t_del AS ON DELETE TO "S s".t WHERE old.name = 'keep' DO INSTEAD NOTHING`,
		`ALTER TABLE "S s".t DISABLE RULE t_del`,
		`COMMENT ON RULE "t neg" ON "S s".t IS 'rule''s'`,
		`CREATE STATISTICS "S s"."St 1" (ndistinct, mcv) ON name, n FROM "S s".t`,
		`ALTER STATISTICS "S s"."St 1" SET STATISTICS 300`,
		`ALTER STATISTICS "S s"."St 1" OWNER TO `+own2,
		`COMMENT ON STATISTICS "S s"."St 1" IS 'stats'`,
		`CREATE STATISTICS public.t_expr ON (n * 2), p FROM "S s".t`,
		`CREATE UNLOGGED TABLE "S s".u (a int)`,
		`CREATE TABLE "S s".meas (at date NOT NULL, v int, CONSTRAINT meas_v CHECK (v > 0)) PARTITION BY RANGE (at)`,
		`CREATE INDEX meas_at ON "S s".meas (at)`,
		`CREATE TABLE "S s".meas_2026 PARTITION OF "S s".meas FOR VALUES FROM ('2026-01-01') TO ('2027-01-01')`,
		`CREATE TABLE "S s".base (k int NOT NULL, note text)`,
		`CREATE TABLE "S s".child (extra text) INHERITS ("S s".base)`,
		`CREATE VIEW "S s".v WITH (security_barrier = true) AS SELECT id, name FROM "S s".t WHERE n > 0 WITH LOCAL CHECK OPTION`,
		`ALTER VIEW "S s".v ALTER COLUMN name SET DEFAULT 'dflt'`,
		`COMMENT ON COLUMN "S s".v.id IS 'view id'`,
		`CREATE RULE v_ins AS ON INSERT TO "S s".v DO INSTEAD INSERT INTO "S s".t (name) VALUES (new.name)`,
		`CREATE MATERIALIZED VIEW "S s".mv AS SELECT id, "S s".add1(id) AS a FROM "S s".t WITH NO DATA`,
		`CREATE UNIQUE INDEX mv_id ON "S s".mv (id)`,
		`CREATE STATISTICS "S s".mv_st ON id, a FROM "S s".mv`,
		`CREATE FOREIGN DATA WRAPPER fdw OPTIONS (debug 'true')`,
		`CREATE SERVER srv TYPE 'x' VERSION '1' FOREIGN DATA WRAPPER fdw OPTIONS (host 'h')`,
		`GRANT USAGE ON FOREIGN SERVER srv TO `+own2,
		`CREATE USER MAPPING FOR `+own+` SERVER srv OPTIONS (user 'u')`,
		`CREATE USER MAPPING FOR PUBLIC SERVER srv`,
		`CREATE FOREIGN TABLE "S s".ft (a integer OPTIONS (col 'c') NOT NULL, b text CHECK (b <> '')) SERVER srv OPTIONS (tbl 't')`,
		`CREATE EVENT TRIGGER evt ON ddl_command_end WHEN TAG IN ('CREATE TABLE', 'ALTER TABLE') EXECUTE FUNCTION "S s".evtf()`,
		`ALTER EVENT TRIGGER evt DISABLE`,
	)
}

// scripted is one object's script, by what names it.
type scripted struct {
	what   string
	script func(*Scripter) (string, error)
}

// objects are the fixture's objects in creation order, each with the call
// scripting it.
func (l *liveScripter) objects() []scripted {
	s := func(what string, f func(sc *Scripter) (string, error)) scripted { return scripted{what, f} }
	ctx := l.ctx
	// Type OIDs change when the database is replayed: read at each call.
	mood := func() OID { return l.oid(`SELECT '"S s".mood'::pg_catalog.regtype::pg_catalog.oid`) }
	pair := func() OID { return l.oid(`SELECT '"S s".pair'::pg_catalog.regtype::pg_catalog.oid`) }
	return []scripted{
		s("schema", func(sc *Scripter) (string, error) { return sc.ScriptSchema(ctx, "S s") }),
		s("extension citext", func(sc *Scripter) (string, error) { return sc.ScriptExtension(ctx, "citext") }),
		s("extension btree_gist", func(sc *Scripter) (string, error) { return sc.ScriptExtension(ctx, "btree_gist") }),
		s("collation ci", func(sc *Scripter) (string, error) { return sc.ScriptCollation(ctx, "S s", "ci") }),
		s("collation cc", func(sc *Scripter) (string, error) { return sc.ScriptCollation(ctx, "S s", "cc") }),
		s("type mood", func(sc *Scripter) (string, error) { return sc.ScriptType(ctx, "S s", "mood") }),
		s("type pair", func(sc *Scripter) (string, error) { return sc.ScriptType(ctx, "S s", "pair") }),
		s("type fr", func(sc *Scripter) (string, error) { return sc.ScriptType(ctx, "S s", "fr") }),
		s("type fr_multirange", func(sc *Scripter) (string, error) { return sc.ScriptType(ctx, "S s", "fr_multirange") }),
		s("type shell", func(sc *Scripter) (string, error) { return sc.ScriptType(ctx, "S s", "shell") }),
		s("domain", func(sc *Scripter) (string, error) { return sc.ScriptDomain(ctx, "S s", "pos") }),
		s("sequence", func(sc *Scripter) (string, error) { return sc.ScriptSequence(ctx, "S s", "seq") }),
		s("function add1", func(sc *Scripter) (string, error) { return sc.ScriptFunction(ctx, "S s", "add1", nil) }),
		s("function twice", func(sc *Scripter) (string, error) { return sc.ScriptFunction(ctx, "S s", "twice", nil) }),
		s("function trg", func(sc *Scripter) (string, error) { return sc.ScriptFunction(ctx, "S s", "trg", nil) }),
		s("function evtf", func(sc *Scripter) (string, error) { return sc.ScriptFunction(ctx, "S s", "evtf", nil) }),
		s("function pair_text", func(sc *Scripter) (string, error) { return sc.ScriptFunction(ctx, "S s", "pair_text", nil) }),
		s("procedure", func(sc *Scripter) (string, error) { return sc.ScriptProcedure(ctx, "S s", "p", nil) }),
		s("aggregate mysum", func(sc *Scripter) (string, error) { return sc.ScriptAggregate(ctx, "S s", "mysum", nil) }),
		s("aggregate cnt", func(sc *Scripter) (string, error) { return sc.ScriptAggregate(ctx, "S s", "cnt", nil) }),
		s("aggregate pct", func(sc *Scripter) (string, error) { return sc.ScriptAggregate(ctx, "S s", "pct", nil) }),
		s("operator ===", func(sc *Scripter) (string, error) { return sc.ScriptOperator(ctx, "S s", "===", 23, 23) }),
		s("operator !!", func(sc *Scripter) (string, error) { return sc.ScriptOperator(ctx, "S s", "!!", 0, 23) }),
		s("cast mood", func(sc *Scripter) (string, error) { return sc.ScriptCast(ctx, mood(), 23) }),
		s("cast pair", func(sc *Scripter) (string, error) { return sc.ScriptCast(ctx, pair(), 25) }),
		s("ts parser", func(sc *Scripter) (string, error) { return sc.ScriptTextSearchParser(ctx, "S s", "prs") }),
		s("ts template", func(sc *Scripter) (string, error) { return sc.ScriptTextSearchTemplate(ctx, "S s", "tmpl") }),
		s("ts dictionary", func(sc *Scripter) (string, error) { return sc.ScriptTextSearchDictionary(ctx, "S s", "dict") }),
		s("ts configuration", func(sc *Scripter) (string, error) {
			return sc.ScriptTextSearchConfiguration(ctx, "S s", "cfg")
		}),
		s("language", func(sc *Scripter) (string, error) { return sc.ScriptLanguage(ctx, "plx") }),
		s("table parent", func(sc *Scripter) (string, error) { return sc.ScriptTable(ctx, "S s", "parent") }),
		s("table t", func(sc *Scripter) (string, error) { return sc.ScriptTable(ctx, "S s", "t") }),
		s("identity sequence", func(sc *Scripter) (string, error) { return sc.ScriptSequence(ctx, "S s", "t_id_seq") }),
		s("table u", func(sc *Scripter) (string, error) { return sc.ScriptTable(ctx, "S s", "u") }),
		s("table meas", func(sc *Scripter) (string, error) { return sc.ScriptTable(ctx, "S s", "meas") }),
		s("table meas_2026", func(sc *Scripter) (string, error) { return sc.ScriptTable(ctx, "S s", "meas_2026") }),
		s("table base", func(sc *Scripter) (string, error) { return sc.ScriptTable(ctx, "S s", "base") }),
		s("table child", func(sc *Scripter) (string, error) { return sc.ScriptTable(ctx, "S s", "child") }),
		s("view", func(sc *Scripter) (string, error) { return sc.ScriptView(ctx, "S s", "v") }),
		s("materialized view", func(sc *Scripter) (string, error) { return sc.ScriptMaterializedView(ctx, "S s", "mv") }),
		s("fdw", func(sc *Scripter) (string, error) { return sc.ScriptForeignDataWrapper(ctx, "fdw") }),
		s("server", func(sc *Scripter) (string, error) { return sc.ScriptForeignServer(ctx, "srv") }),
		s("user mapping", func(sc *Scripter) (string, error) { return sc.ScriptUserMapping(ctx, "srv", l.own) }),
		s("public user mapping", func(sc *Scripter) (string, error) { return sc.ScriptUserMapping(ctx, "srv", "") }),
		s("foreign table", func(sc *Scripter) (string, error) { return sc.ScriptForeignTable(ctx, "S s", "ft") }),
		s("event trigger", func(sc *Scripter) (string, error) { return sc.ScriptEventTrigger(ctx, "evt") }),
	}
}

// scriptAll scripts every object with opts.
func (l *liveScripter) scriptAll(objs []scripted, opts ScriptOptions) []string {
	l.t.Helper()
	sc := NewScripter(l.s.DatabaseRef(l.db), opts)
	out := make([]string, len(objs))
	for i, o := range objs {
		var err error
		if out[i], err = o.script(sc); err != nil {
			l.t.Fatalf("script %s: %v", o.what, err)
		}
	}
	return out
}

// recreate drops the throwaway database and creates it empty.
func (l *liveScripter) recreate() {
	l.t.Helper()
	l.conn.Close(l.ctx)
	q := pgsql.QuoteIdent(l.db)
	l.exec(l.admin, "DROP DATABASE "+q+" WITH (FORCE)", "CREATE DATABASE "+q)
	l.connectDB()
	// The drop ended the Server's pooled sessions on the database: a
	// Server of its own from here.
	s, err := Connect(l.ctx, ConnectionOptions{ConnString: *liveConnString, Database: "postgres",
		ApplicationName: "pgmo - live scripter"})
	if err != nil {
		l.t.Fatal(err)
	}
	l.t.Cleanup(s.Close)
	l.s = s
}

// TestLiveScripter scripts one object of every family, runs the scripts
// into the database emptied, and scripts them again: every script must run
// and come back unchanged — the objects are restated whole, as pgmo reads
// them. Then the DROP scripts, run in reverse, leave nothing; DROP AND
// CREATE runs on the objects in place. The Server scripting is connected to
// postgres, so every read goes through the render transaction on another
// database.
func TestLiveScripter(t *testing.T) {
	l := newLiveScripter(t)
	l.fixture()
	objs := l.objects()
	before := l.scriptAll(objs, DefaultScriptOptions())
	t.Logf("table t:\n%s", before[slicesIndex(objs, "table t")])

	l.recreate()
	l.exec(l.conn, strings.Join(before, "\n"))
	after := l.scriptAll(objs, DefaultScriptOptions())
	for i := range objs {
		if after[i] != before[i] {
			t.Errorf("%s: script after replay differs:\nbefore:\n%s\nafter:\n%s", objs[i].what, before[i], after[i])
		}
	}

	// DROP AND CREATE with IF EXISTS replays over the objects in place.
	dc := DefaultScriptOptions()
	dc.Verb, dc.IfExists, dc.Cascade = ScriptDropAndCreate, true, true
	again := l.scriptAll(objs, dc)
	for i, s := range again {
		if !strings.HasPrefix(s, "DROP ") && !strings.HasPrefix(s, "-- ") {
			t.Errorf("%s: DROP AND CREATE does not start with the DROP:\n%s", objs[i].what, s)
		}
	}
	// Run in order, each object's DROP … CASCADE takes what depends on it
	// with it — the schema's its contents — and the scripts after it put
	// them back.
	for _, s := range again {
		l.exec(l.conn, s)
	}
	for i, s := range l.scriptAll(objs, DefaultScriptOptions()) {
		if s != before[i] {
			t.Errorf("%s: script after DROP AND CREATE differs:\nbefore:\n%s\nafter:\n%s", objs[i].what, before[i], s)
		}
	}

	// DROP, run in reverse, drops everything the scripts created.
	drop := DefaultScriptOptions()
	drop.Verb = ScriptDrop
	drops := l.scriptAll(objs, drop)
	for i := len(drops) - 1; i >= 0; i-- {
		if !strings.HasPrefix(drops[i], "DROP ") && !strings.Contains(drops[i], "\nDROP ") {
			continue // an extension member or an identity sequence: a note alone
		}
		l.exec(l.conn, drops[i])
	}
	var left int
	if err := l.conn.QueryRow(l.ctx, `SELECT pg_catalog.count(*) FROM pg_catalog.pg_namespace WHERE nspname = 'S s'`).Scan(&left); err != nil || left != 0 {
		t.Errorf("after the DROP scripts: schema left %d, %v", left, err)
	}
}

func slicesIndex(objs []scripted, what string) int {
	for i, o := range objs {
		if o.what == what {
			return i
		}
	}
	return -1
}

// TestLiveScripterServerObjects round-trips a role, a tablespace and a
// database the same way: scripted, dropped, the script run, scripted again
// unchanged.
func TestLiveScripterServerObjects(t *testing.T) {
	l := newLiveScripter(t)
	q := pgsql.QuoteIdent
	l.exec(l.admin,
		"CREATE ROLE "+q(l.role)+" LOGIN CREATEDB CONNECTION LIMIT 3 VALID UNTIL '2100-01-01 00:00:00+00'",
		"ALTER ROLE "+q(l.role)+" SET work_mem = '16MB'",
		"ALTER ROLE "+q(l.role)+" SET search_path = 'a', \"B b\"",
		"ALTER ROLE "+q(l.role)+" IN DATABASE "+q(l.db)+" SET statement_timeout = '5s'",
		"GRANT "+q(l.own)+" TO "+q(l.role)+" WITH ADMIN OPTION",
		"GRANT "+q(l.role)+" TO "+q(l.own2),
		"COMMENT ON ROLE "+q(l.role)+" IS 'scripted role'",
		"SET allow_in_place_tablespaces = on",
		"CREATE TABLESPACE "+q(l.tbsp)+" LOCATION '' WITH (random_page_cost = 1.5)",
		"RESET allow_in_place_tablespaces",
		"ALTER TABLESPACE "+q(l.tbsp)+" OWNER TO "+q(l.own),
		"GRANT CREATE ON TABLESPACE "+q(l.tbsp)+" TO "+q(l.own2),
		"COMMENT ON TABLESPACE "+q(l.tbsp)+" IS 'in place'",
		"CREATE DATABASE "+q(l.db+"2")+" ENCODING 'UTF8' TEMPLATE template0 CONNECTION LIMIT 7 TABLESPACE "+q(l.tbsp),
		"ALTER DATABASE "+q(l.db+"2")+" SET work_mem = '32MB'",
		"ALTER DATABASE "+q(l.db+"2")+" OWNER TO "+q(l.own),
		"COMMENT ON DATABASE "+q(l.db+"2")+" IS 'second'",
		"REVOKE ALL ON DATABASE "+q(l.db+"2")+" FROM PUBLIC",
		"GRANT CONNECT ON DATABASE "+q(l.db+"2")+" TO "+q(l.own2)+" WITH GRANT OPTION",
	)
	if l.num >= 160000 {
		// The same role again, from another grantor and without ADMIN: the
		// member holds both grants' options.
		l.exec(l.admin,
			"GRANT "+q(l.own)+" TO "+q(l.own2)+" WITH ADMIN OPTION",
			"SET ROLE "+q(l.own2),
			"GRANT "+q(l.own)+" TO "+q(l.role)+" WITH ADMIN FALSE",
			"RESET ROLE",
		)
	}
	ssc := NewServerScripter(l.s, DefaultScriptOptions())
	dsc := NewScripter(l.s.DatabaseRef(l.db+"2"), DefaultScriptOptions())
	scriptRole := func() string {
		s, err := ssc.ScriptRole(l.ctx, l.role)
		if err != nil {
			t.Fatalf("ScriptRole: %v", err)
		}
		return s
	}
	scriptTablespace := func() string {
		s, err := ssc.ScriptTablespace(l.ctx, l.tbsp)
		if err != nil {
			t.Fatalf("ScriptTablespace: %v", err)
		}
		return s
	}
	scriptDatabase := func() string {
		s, err := dsc.ScriptDatabase(l.ctx)
		if err != nil {
			t.Fatalf("ScriptDatabase: %v", err)
		}
		return s
	}
	role, tbsp, db := scriptRole(), scriptTablespace(), scriptDatabase()
	for _, want := range []string{"REVOKE ALL ON DATABASE " + q(l.db+"2") + " FROM PUBLIC;",
		"GRANT CONNECT ON DATABASE " + q(l.db+"2") + " TO " + q(l.own2) + " WITH GRANT OPTION;"} {
		if !strings.Contains(db, want) {
			t.Errorf("the database's script lacks %q", want)
		}
	}
	t.Logf("role:\n%s\ntablespace:\n%s\ndatabase:\n%s", role, tbsp, db)

	// Each statement on its own: CREATE DATABASE and CREATE TABLESPACE refuse
	// a transaction block, which a multi-statement string is.
	run := func(script string) {
		t.Helper()
		for _, stmt := range splitScript(script) {
			l.exec(l.admin, stmt)
		}
	}
	l.exec(l.admin, "DROP DATABASE "+q(l.db+"2"))
	l.exec(l.admin, "DROP TABLESPACE "+q(l.tbsp))
	l.exec(l.admin, "DROP ROLE "+q(l.role))
	run(role)
	l.exec(l.admin, "SET allow_in_place_tablespaces = on")
	run(tbsp)
	l.exec(l.admin, "RESET allow_in_place_tablespaces")
	run(db)
	var admin bool
	if err := l.admin.QueryRow(l.ctx, "SELECT pg_catalog.pg_has_role($1, $2, 'MEMBER WITH ADMIN OPTION')", l.role, l.own).Scan(&admin); err != nil || !admin {
		t.Errorf("ADMIN OPTION after replay = %v, %v", admin, err)
	}
	if got := scriptRole(); got != role {
		t.Errorf("role after replay:\n%s\nwant\n%s", got, role)
	}
	if got := scriptTablespace(); got != tbsp {
		t.Errorf("tablespace after replay:\n%s\nwant\n%s", got, tbsp)
	}
	if got := scriptDatabase(); got != db {
		t.Errorf("database after replay:\n%s\nwant\n%s", got, db)
	}
}

// TestLiveScripterTemplateDatabase runs a template's DROP and DROP AND CREATE
// scripts, with and without IfExists, as the owner, who is no superuser. The
// DROP written with IfExists runs again on the database already gone.
func TestLiveScripterTemplateDatabase(t *testing.T) {
	l := newLiveScripter(t)
	q := pgsql.QuoteIdent
	name := l.db + "2"
	t.Cleanup(func() {
		if _, err := l.admin.Exec(context.Background(), "RESET ROLE"); err != nil {
			t.Error(err)
		}
		if _, err := l.admin.Exec(context.Background(), "ALTER DATABASE "+q(name)+" IS_TEMPLATE false"); err != nil && !IsUndefinedObject(err) {
			t.Error(err)
		}
	})
	l.exec(l.admin,
		"ALTER ROLE "+q(l.own)+" CREATEDB",
		"CREATE DATABASE "+q(name)+" TEMPLATE template0 OWNER "+q(l.own)+" IS_TEMPLATE true",
		"SET ROLE "+q(l.own),
	)
	script := func(verb ScriptVerb, ifExists bool) string {
		t.Helper()
		o := DefaultScriptOptions()
		o.Verb, o.IfExists = verb, ifExists
		s, err := NewScripter(l.s.DatabaseRef(name), o).ScriptDatabase(l.ctx)
		if err != nil {
			t.Fatalf("ScriptDatabase: %v", err)
		}
		return s
	}
	run := func(script string) {
		t.Helper()
		for _, stmt := range splitScript(script) {
			l.exec(l.admin, stmt)
		}
	}
	oid := func() (oid uint32) {
		t.Helper()
		if err := l.admin.QueryRow(l.ctx, "SELECT coalesce(max(oid::int8), 0)::oid FROM pg_catalog.pg_database WHERE datname = $1", name).Scan(&oid); err != nil {
			t.Fatal(err)
		}
		return oid
	}
	create := script(ScriptCreate, false)
	for _, ifExists := range []bool{false, true} {
		before := oid()
		run(script(ScriptDropAndCreate, ifExists))
		if after := oid(); after == 0 || after == before {
			t.Errorf("IfExists %v: oid %d before DROP AND CREATE, %d after", ifExists, before, after)
		}
		if got := script(ScriptCreate, false); got != create {
			t.Errorf("IfExists %v: after DROP AND CREATE:\n%s\nwant\n%s", ifExists, got, create)
		}
		drop := script(ScriptDrop, ifExists)
		run(drop)
		if left := oid(); left != 0 {
			t.Errorf("IfExists %v: the DROP script left the database", ifExists)
		}
		if ifExists {
			run(drop)
		}
		run(create)
	}
}

// splitScript splits a Scripter's script into its statements, dropping
// notes: each item is separated by a blank line and ends in ";".
func splitScript(script string) []string {
	var out []string
	for _, item := range strings.Split(script, "\n\n") {
		item = strings.TrimSpace(item)
		if item == "" || strings.HasPrefix(item, "-- ") {
			continue
		}
		out = append(out, item)
	}
	return out
}

// TestLiveScripterInTransaction scripts a table created inside the caller's
// InTransaction, uncommitted: the render read is a savepoint of that
// transaction, sees the table, and leaves the transaction's search_path as
// it was. A database other than the transaction's is refused.
func TestLiveScripterInTransaction(t *testing.T) {
	l := newLiveScripter(t)
	s, err := Connect(l.ctx, ConnectionOptions{ConnString: *liveConnString, Database: l.db, ApplicationName: "pgmo - live scripter tx"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	sc := NewScripter(s.DatabaseRef(l.db), DefaultScriptOptions())
	other := NewScripter(s.DatabaseRef("postgres"), DefaultScriptOptions())
	err = s.InTransaction(l.ctx, func(ctx context.Context) error {
		for _, stmt := range []string{"SET LOCAL search_path = public", "CREATE SCHEMA tx", "CREATE TABLE tx.t (a int DEFAULT 1)"} {
			if _, err := s.exec(ctx, stmt); err != nil {
				return err
			}
		}
		got, err := sc.ScriptTable(ctx, "tx", "t")
		if err != nil {
			return err
		}
		if !strings.Contains(got, "CREATE TABLE tx.t") {
			t.Errorf("script = %s", got)
		}
		var path string
		if err := s.on(ctx).QueryRow(ctx, "SELECT pg_catalog.current_setting('search_path')").Scan(&path); err != nil {
			return err
		}
		if path != "public" {
			t.Errorf("search_path after the script = %q, want public", path)
		}
		if _, err := other.ScriptSchema(ctx, "public"); !errors.Is(err, ErrUnsupported) {
			t.Errorf("script in another database inside InTransaction: %v, want ErrUnsupported", err)
		}
		return errors.New("roll back")
	})
	if err == nil || err.Error() != "roll back" {
		t.Errorf("InTransaction = %v", err)
	}
}

// TestLiveScripterAlterView runs the ScriptAlter script of a view with a
// trigger and a rule in place, twice: it replaces them with the view, and the
// view scripts back unchanged.
func TestLiveScripterAlterView(t *testing.T) {
	l := newLiveScripter(t)
	l.fixture()
	l.exec(l.conn,
		`CREATE FUNCTION "S s".av_f() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NEW; END'`,
		`CREATE VIEW "S s".av AS SELECT 1 AS a`,
		`CREATE TRIGGER "Av t" INSTEAD OF INSERT ON "S s".av FOR EACH ROW EXECUTE FUNCTION "S s".av_f()`,
		`COMMENT ON TRIGGER "Av t" ON "S s".av IS 'trigger'`,
		`CREATE RULE av_del AS ON DELETE TO "S s".av DO INSTEAD NOTHING`,
	)
	script := func(verb ScriptVerb) string {
		t.Helper()
		o := DefaultScriptOptions()
		o.Verb = verb
		s, err := NewScripter(l.s.DatabaseRef(l.db), o).ScriptView(l.ctx, "S s", "av")
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	before := script(ScriptCreate)
	for range 2 {
		l.exec(l.conn, script(ScriptAlter))
		if after := script(ScriptCreate); after != before {
			t.Errorf("script after ALTER differs:\nbefore:\n%s\nafter:\n%s", before, after)
		}
	}
}

// TestLiveScripterRulesAndStatistics scripts a rule and a statistics object
// alone (P5.2): each script restates the server's definition, its
// state, owner and comment; DROP AND CREATE runs in place and scripts the
// object back unchanged; ScriptAlter writes CREATE OR REPLACE RULE; with
// SchemaQualify off the statistics object's name is written bare.
func TestLiveScripterRulesAndStatistics(t *testing.T) {
	l := newLiveScripter(t)
	l.fixture()
	sc := NewScripter(l.s.DatabaseRef(l.db), DefaultScriptOptions())
	ctx := l.ctx
	objs := []scripted{
		{"rule t neg", func(sc *Scripter) (string, error) { return sc.ScriptRule(ctx, "S s", "t", "t neg") }},
		{"rule t_del", func(sc *Scripter) (string, error) { return sc.ScriptRule(ctx, "S s", "t", "t_del") }},
		{"rule v_ins", func(sc *Scripter) (string, error) { return sc.ScriptRule(ctx, "S s", "v", "v_ins") }},
		{"statistics St 1", func(sc *Scripter) (string, error) { return sc.ScriptStatisticsObject(ctx, "S s", "St 1") }},
		{"statistics t_expr", func(sc *Scripter) (string, error) { return sc.ScriptStatisticsObject(ctx, "public", "t_expr") }},
		{"statistics mv_st", func(sc *Scripter) (string, error) { return sc.ScriptStatisticsObject(ctx, "S s", "mv_st") }},
	}
	before := l.scriptAll(objs, DefaultScriptOptions())
	for i, want := range []string{
		"CREATE RULE \"t neg\" AS\n    ON UPDATE TO \"S s\".t\n   WHERE (new.n < (0)::numeric) DO  UPDATE \"S s\".parent SET label = 'neg'::text\n  WHERE (parent.id = new.parent_id);\n\n" +
			"COMMENT ON RULE \"t neg\" ON \"S s\".t IS 'rule''s';\n",
		"ALTER TABLE \"S s\".t DISABLE RULE t_del;\n",
		"ON INSERT TO \"S s\".v DO INSTEAD  INSERT INTO \"S s\".t (name)",
		"CREATE STATISTICS \"S s\".\"St 1\" (ndistinct, mcv) ON name, n FROM \"S s\".t;\n\n" +
			"ALTER STATISTICS \"S s\".\"St 1\" SET STATISTICS 300;\n\n" +
			"ALTER STATISTICS \"S s\".\"St 1\" OWNER TO " + pgsql.QuoteIdent(l.own2) + ";\n\n" +
			"COMMENT ON STATISTICS \"S s\".\"St 1\" IS 'stats';\n",
		"CREATE STATISTICS public.t_expr ON p, (n * 2::numeric) FROM \"S s\".t;\n",
		"CREATE STATISTICS \"S s\".mv_st ON id, a FROM \"S s\".mv;\n",
	} {
		if !strings.Contains(before[i], want) {
			t.Errorf("%s: script lacks %q:\n%s", objs[i].what, want, before[i])
		}
	}

	// A table's, a view's and a materialized view's own scripts carry them.
	for _, c := range []struct {
		script func() (string, error)
		want   []string
	}{
		{func() (string, error) { return sc.ScriptTable(ctx, "S s", "t") },
			[]string{"CREATE RULE \"t neg\"", "CREATE RULE t_del", "DISABLE RULE t_del", `COMMENT ON RULE "t neg"`,
				`CREATE STATISTICS "S s"."St 1"`, "CREATE STATISTICS public.t_expr", `COMMENT ON STATISTICS "S s"."St 1"`}},
		{func() (string, error) { return sc.ScriptView(ctx, "S s", "v") }, []string{"CREATE RULE v_ins"}},
		{func() (string, error) { return sc.ScriptMaterializedView(ctx, "S s", "mv") }, []string{`CREATE STATISTICS "S s".mv_st`}},
	} {
		got, err := c.script()
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("script lacks %q:\n%s", w, got)
			}
		}
	}

	// DROP AND CREATE in place, then scripted back unchanged.
	dc := DefaultScriptOptions()
	dc.Verb, dc.IfExists = ScriptDropAndCreate, true
	for i, s := range l.scriptAll(objs, dc) {
		if !strings.HasPrefix(s, "DROP ") {
			t.Errorf("%s: DROP AND CREATE does not start with the DROP:\n%s", objs[i].what, s)
		}
		l.exec(l.conn, s)
	}
	for i, s := range l.scriptAll(objs, DefaultScriptOptions()) {
		if s != before[i] {
			t.Errorf("%s: script after DROP AND CREATE differs:\nbefore:\n%s\nafter:\n%s", objs[i].what, before[i], s)
		}
	}

	// ScriptAlter replaces a rule in place.
	alter := DefaultScriptOptions()
	alter.Verb = ScriptAlter
	s, err := NewScripter(sc.Database(), alter).ScriptRule(ctx, "S s", "v", "v_ins")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s, "CREATE OR REPLACE RULE v_ins AS") {
		t.Errorf("ScriptAlter rule:\n%s", s)
	}
	l.exec(l.conn, s)

	// Bare names, IF NOT EXISTS: run over the object in place.
	bare := ScriptOptions{IfNotExists: true}
	if s, err = NewScripter(sc.Database(), bare).ScriptStatisticsObject(ctx, "S s", "St 1"); err != nil {
		t.Fatal(err)
	}
	if want := "CREATE STATISTICS IF NOT EXISTS \"St 1\" (ndistinct, mcv) ON name, n FROM t;\n"; !strings.HasPrefix(s, want) {
		t.Errorf("bare statistics script:\n%s\nwant prefix %q", s, want)
	}
	l.exec(l.conn, `SET search_path = "S s"`, s, "RESET search_path")

	// The _RETURN rule is the view's, never a rule of its own.
	if _, err := sc.ScriptRule(ctx, "S s", "v", "_RETURN"); !errors.Is(err, ErrNotFound) {
		t.Errorf("ScriptRule(_RETURN) = %v, want ErrNotFound", err)
	}
}

// loopFixture adds to fixture what a whole-database script has to order or
// repair (P5.3): a default and a CHECK constraint calling functions
// that read their own table, two tables whose foreign keys name each
// other, a base type and its I/O functions, a serial column's sequence, a
// SQL function whose string body names a table created after it, a SQL-body
// function reading a view, a view and a function reading each other (with a
// materialized view and a trigger on the view, and a column default), a
// domain whose CHECK calls a function taking it (with a table of its
// array), a changed public schema, and an index on an operator class.
func (l *liveScripter) loopFixture() {
	l.exec(l.conn,
		`CREATE FUNCTION "S s".next_a() RETURNS integer LANGUAGE sql STABLE BEGIN ATOMIC SELECT pg_catalog.count(*)::integer FROM "S s".u; END`,
		`ALTER TABLE "S s".u ALTER COLUMN a SET DEFAULT "S s".next_a()`,
		`CREATE FUNCTION "S s".k_ok(k integer) RETURNS boolean LANGUAGE sql STABLE BEGIN ATOMIC SELECT k >= 0 OR EXISTS (SELECT FROM "S s".base); END`,
		`ALTER TABLE "S s".base ADD CONSTRAINT base_k_ok CHECK ("S s".k_ok(k))`,
		`COMMENT ON CONSTRAINT base_k_ok ON "S s".base IS 'k is fine'`,
		`CREATE TABLE "S s".a1 (id integer PRIMARY KEY, b integer)`,
		`CREATE TABLE "S s".b1 (id integer PRIMARY KEY, a integer REFERENCES "S s".a1)`,
		`ALTER TABLE "S s".a1 ADD CONSTRAINT a1_b FOREIGN KEY (b) REFERENCES "S s".b1`,
		`CREATE TYPE "S s".bt`,
		`CREATE FUNCTION "S s".bt_in(cstring) RETURNS "S s".bt LANGUAGE internal IMMUTABLE STRICT AS 'int4in'`,
		`CREATE FUNCTION "S s".bt_out("S s".bt) RETURNS cstring LANGUAGE internal IMMUTABLE STRICT AS 'int4out'`,
		`CREATE TYPE "S s".bt (INPUT = "S s".bt_in, OUTPUT = "S s".bt_out, LIKE = integer)`,
		`CREATE TABLE "S s".uses_bt (v "S s".bt)`,
		`CREATE TABLE "S s".ser (id serial PRIMARY KEY, note text)`,
		`CREATE TABLE "S s".zlate (z integer)`,
		`CREATE FUNCTION "S s".aearly() RETURNS bigint LANGUAGE sql AS 'SELECT pg_catalog.count(*) FROM "S s".zlate'`,
		`CREATE FUNCTION "S s".v_count() RETURNS bigint LANGUAGE sql BEGIN ATOMIC SELECT pg_catalog.count(*) FROM "S s".v; END`,
		`CREATE VIEW "S s".vv AS SELECT "S s".v_count() AS n`,
		`CREATE VIEW "S s".lv AS SELECT 1::numeric(6,2) AS "N", 'x'::text COLLATE "C" AS t, ARRAY[1] AS arr`,
		`CREATE FUNCTION "S s".lv_n() RETURNS bigint LANGUAGE sql BEGIN ATOMIC SELECT pg_catalog.count(*) FROM "S s".lv WHERE "N" > 0; END`,
		`CREATE OR REPLACE VIEW "S s".lv WITH (security_barrier=true) AS
			SELECT 2::numeric(6,2) AS "N", 'y'::text COLLATE "C" AS t, ARRAY[1] AS arr WHERE "S s".lv_n() >= 0`,
		`ALTER VIEW "S s".lv ALTER COLUMN "N" SET DEFAULT "S s".lv_n()`,
		`COMMENT ON VIEW "S s".lv IS 'a loop''s'`,
		`COMMENT ON COLUMN "S s".lv."N" IS 'a loop''s column'`,
		`GRANT SELECT ON "S s".lv TO PUBLIC`,
		`CREATE MATERIALIZED VIEW "S s".alv AS SELECT t FROM "S s".lv WITH NO DATA`,
		`CREATE FUNCTION "S s".lv_ins() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN NEW; END'`,
		`CREATE TRIGGER lv_ins INSTEAD OF INSERT ON "S s".lv FOR EACH ROW EXECUTE FUNCTION "S s".lv_ins()`,
		`CREATE DOMAIN "S s".ld AS integer CONSTRAINT ld_low CHECK (VALUE > -5)`,
		`CREATE FUNCTION "S s".ld_ok("S s".ld) RETURNS boolean LANGUAGE sql IMMUTABLE AS 'SELECT $1::integer < 100'`,
		`ALTER DOMAIN "S s".ld ADD CONSTRAINT "ld Ok" CHECK ("S s".ld_ok(VALUE))`,
		`ALTER DOMAIN "S s".ld ADD CONSTRAINT ld_nv CHECK ("S s".ld_ok(VALUE)) NOT VALID`,
		`COMMENT ON CONSTRAINT "ld Ok" ON DOMAIN "S s".ld IS 'a loop''s check'`,
		`CREATE TABLE "S s".ald (v "S s".ld[])`,
		`COMMENT ON SCHEMA public IS 'changed'`,
		`CREATE OPERATOR CLASS "S s".int_hash FOR TYPE integer USING hash AS OPERATOR 1 =, FUNCTION 1 hashint4(integer)`,
		`CREATE TABLE "S s".oc (a integer)`,
		`CREATE INDEX oc_a ON "S s".oc USING hash (a "S s".int_hash)`,
	)
}

// scriptDatabase scripts the throwaway database whole with opts.
func (l *liveScripter) scriptDatabase(opts ScriptOptions, o ObjectScriptOptions) *DatabaseObjectScript {
	l.t.Helper()
	r, err := NewScripter(l.s.DatabaseRef(l.db), opts).ScriptDatabaseObjectList(l.ctx, o)
	if err != nil {
		l.t.Fatalf("ScriptDatabaseObjectList: %v", err)
	}
	return r
}

// byLabel is a database script's objects' SQL by label, the notes left out.
func byLabel(t *testing.T, r *DatabaseObjectScript) (map[string]string, []string) {
	t.Helper()
	m := map[string]string{}
	var labels []string
	for _, o := range r.Objects {
		if o.Note != "" {
			continue
		}
		if _, dup := m[o.Label]; dup {
			t.Errorf("%s scripted twice", o.Label)
		}
		m[o.Label] = o.SQL
		labels = append(labels, o.Label)
	}
	return m, labels
}

// TestLiveScriptDatabaseObjects scripts the fixture database whole
// (P5.3), replays the script into the database emptied — one
// multi-statement string, so every object must come after what it needs —
// and scripts it again: the same objects, in the same order, with the same
// SQL. The loops are repaired (no Warning), nothing is a note, and the
// script written with SchemaQualify off replays to the same database too.
func TestLiveScriptDatabaseObjects(t *testing.T) {
	l := newLiveScripter(t)
	l.fixture()
	l.loopFixture()
	methods := func() {
		l.exec(l.conn,
			`CREATE ACCESS METHOD "My hash" TYPE INDEX HANDLER hashhandler`,
			`COMMENT ON ACCESS METHOD "My hash" IS 'a method''s'`,
			`CREATE OPERATOR CLASS "S s".int_my FOR TYPE integer USING "My hash" AS OPERATOR 1 =, FUNCTION 1 hashint4(integer)`,
			`CREATE INDEX oc_my ON "S s".oc USING "My hash" (a "S s".int_my)`,
			`CREATE TRANSFORM FOR integer LANGUAGE sql (FROM SQL WITH FUNCTION prsd_lextype(internal), TO SQL WITH FUNCTION int4recv(internal))`,
			`CREATE FUNCTION "S s".trf(integer) RETURNS integer LANGUAGE sql TRANSFORM FOR TYPE integer AS 'SELECT 1'`,
			`CREATE VIEW "S s".trv AS SELECT "S s".trf(1) AS a`,
		)
	}
	methods()

	var calls []int
	total := -1
	before := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{Progress: func(done, n int) {
		calls = append(calls, done)
		total = n
	}})
	script := before.String()
	t.Logf("script:\n%s", script)
	if len(before.Warnings) != 0 {
		t.Errorf("warnings: %q", before.Warnings)
	}
	if total != len(before.Objects) || len(calls) != total+1 || calls[0] != 0 || calls[len(calls)-1] != total {
		t.Errorf("progress %v of %d, %d objects", calls, total, len(before.Objects))
	}
	idx := func(label string) int {
		return slices.IndexFunc(before.Objects, func(o ScriptedObject) bool { return o.Label == label })
	}
	var notes []string
	for _, o := range before.Objects {
		if o.Note != "" {
			notes = append(notes, o.Label+": "+o.Note)
		}
	}
	if len(notes) != 0 {
		t.Errorf("notes = %q", notes)
	}
	for _, c := range []struct{ first, then string }{
		{"shell type \"S s\".bt", "function \"S s\".bt_in(cstring)"},
		{"function \"S s\".bt_out(\"S s\".bt)", "type \"S s\".bt"},
		{"type \"S s\".bt", "table \"S s\".uses_bt"},
		{"transform FOR integer LANGUAGE sql", "function \"S s\".trf(integer)"},
		{"table \"S s\".u", "function \"S s\".next_a()"},
		{"function \"S s\".next_a()", "default of \"S s\".u.a"},
		{"table \"S s\".base", "function \"S s\".k_ok(integer)"},
		{"function \"S s\".k_ok(integer)", "constraint base_k_ok on \"S s\".base"},
		{"sequence \"S s\".ser_id_seq", "table \"S s\".ser"},
		{"table \"S s\".ser", "sequence \"S s\".ser_id_seq owned by"},
		{"table \"S s\".a1", "foreign key a1_b on \"S s\".a1"},
		{"table \"S s\".b1", "foreign key a1_b on \"S s\".a1"},
		{"view \"S s\".v", "function \"S s\".v_count()"},
		{"function \"S s\".v_count()", "view \"S s\".vv"},
		{"dummy view \"S s\".lv", "function \"S s\".lv_n()"},
		{"function \"S s\".lv_n()", "view \"S s\".lv"},
		{"view \"S s\".lv", "materialized view \"S s\".alv"},
		{"view \"S s\".lv", "trigger lv_ins on \"S s\".lv"},
		{"domain \"S s\".ld", "function \"S s\".ld_ok(\"S s\".ld)"},
		{"function \"S s\".ld_ok(\"S s\".ld)", "constraint \"ld Ok\" on domain \"S s\".ld, constraint ld_nv on domain \"S s\".ld"},
		{"constraint \"ld Ok\" on domain \"S s\".ld, constraint ld_nv on domain \"S s\".ld", "table \"S s\".ald"},
		{"schema \"S s\"", "extension citext"},
		{"table \"S s\".t", "event trigger evt"},
		{"access method \"My hash\"", "operator family \"S s\".int_my USING \"My hash\""},
		{"operator class \"S s\".int_my USING \"My hash\"", "index \"S s\".oc_my"},
		{"operator family \"S s\".int_hash USING hash", "operator class \"S s\".int_hash USING hash"},
		{"operator class \"S s\".int_hash USING hash", "index \"S s\".oc_a"},
	} {
		if i, j := idx(c.first), idx(c.then); i < 0 || j < 0 || i >= j {
			t.Errorf("%s at %d, %s at %d: want the first before", c.first, i, c.then, j)
		}
	}
	if !strings.Contains(script, "CREATE SCHEMA IF NOT EXISTS public;") || !strings.Contains(script, "COMMENT ON SCHEMA public IS 'changed';") {
		t.Error("the changed public schema is not restated")
	}
	if strings.Contains(script, "DEFAULT \"S s\".next_a()\n") || strings.Contains(script, "CHECK (\"S s\".k_ok(k)),\n") {
		t.Error("the default or CHECK constraint in a loop is still in CREATE TABLE")
	}
	beforeSQL, beforeOrder := byLabel(t, before)

	// Kinds: only tables, ordered as among the rest.
	tables := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{Kinds: []ScriptedKind{ScriptedTable}})
	var wantTables []string
	for _, lb := range beforeOrder {
		if strings.HasPrefix(lb, "table ") {
			wantTables = append(wantTables, lb)
		}
	}
	if _, got := byLabel(t, tables); !slices.Equal(got, wantTables) {
		t.Errorf("Kinds table: %q, want %q", got, wantTables)
	}

	replay := func(script string) {
		t.Helper()
		l.recreate()
		l.exec(l.conn, script)
		after := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
		afterSQL, afterOrder := byLabel(t, after)
		// What is noted is not in the replay, and nothing else is missing.
		if !slices.Equal(afterOrder, beforeOrder) {
			t.Errorf("order after replay:\n%q\nwant\n%q", afterOrder, beforeOrder)
		}
		for lb, sql := range beforeSQL {
			if afterSQL[lb] != sql {
				t.Errorf("%s after replay:\n%s\nwant\n%s", lb, afterSQL[lb], sql)
			}
		}
	}
	replay(script)

	// SchemaQualify off: each object under its schema's search_path.
	bare := DefaultScriptOptions()
	bare.SchemaQualify = false
	l.recreate()
	l.fixture()
	l.loopFixture()
	methods()
	bareScript := l.scriptDatabase(bare, ObjectScriptOptions{}).String()
	if !strings.Contains(bareScript, "SELECT pg_catalog.set_config('search_path', '\"S s\", pg_catalog, pg_temp', false);\n\nCREATE TABLE t (") {
		t.Errorf("bare script does not set the path before CREATE TABLE t")
	}
	replay(bareScript)

	// Only CREATE.
	drop := DefaultScriptOptions()
	drop.Verb = ScriptDrop
	// The shell its fixture's NEGATOR made is refused alone.
	if _, err := NewScripter(l.s.DatabaseRef(l.db), DefaultScriptOptions()).ScriptOperator(l.ctx, "S s", "!~=", 23, 23); !errors.Is(err, ErrUnsupported) {
		t.Errorf("ScriptOperator of a shell: %v, want ErrUnsupported", err)
	}
	if _, err := NewScripter(l.s.DatabaseRef(l.db), drop).ScriptDatabaseObjects(l.ctx, ObjectScriptOptions{}); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("ScriptDrop: %v, want ErrInvalidRequest", err)
	}
}
