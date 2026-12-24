//go:build livedb

package pgmo

import (
	"os/exec"
	"testing"
)

// TestLiveScriptFidelityMore is the fidelity oracle over objects and options
// the first fixture lacks, with no gap allowed.
func TestLiveScriptFidelityMore(t *testing.T) {
	bin, err := exec.LookPath("pg_dump")
	if err != nil {
		t.Skip("no pg_dump on PATH")
	}
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE EXTENSION btree_gist`,
		// Foreign tables.
		`CREATE FOREIGN DATA WRAPPER fdw`,
		`CREATE SERVER srv FOREIGN DATA WRAPPER fdw`,
		`CREATE FOREIGN TABLE s.ft (a integer, b integer) SERVER srv`,
		`CREATE STATISTICS s.ft_st ON a, b FROM s.ft`,
		`COMMENT ON STATISTICS s.ft_st IS 'on a foreign table'`,
		`CREATE FUNCTION s.trg() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RETURN NULL; END$$`,
		`CREATE TABLE s.fp (k integer, v text) PARTITION BY LIST (k)`,
		`CREATE FOREIGN TABLE s.fp1 PARTITION OF s.fp FOR VALUES IN (1) SERVER srv`,
		`CREATE TRIGGER ft_t AFTER INSERT ON s.fp FOR EACH ROW EXECUTE FUNCTION s.trg()`,
		`ALTER TABLE s.fp1 DISABLE TRIGGER ft_t`,
		`CREATE TRIGGER own AFTER INSERT ON s.fp1 FOR EACH ROW EXECUTE FUNCTION s.trg()`,
		`ALTER TABLE s.fp1 ENABLE REPLICA TRIGGER own`,
		// A range type over its own shell.
		`CREATE TYPE s.canon_r`,
		`CREATE FUNCTION s.canon(s.canon_r) RETURNS s.canon_r LANGUAGE internal IMMUTABLE STRICT AS 'int4range_canonical'`,
		`CREATE TYPE s.canon_r AS RANGE (SUBTYPE = integer, CANONICAL = s.canon)`,
		`CREATE TABLE s.canon_t (x s.canon_r)`,
		// Triggers.
		`CREATE TABLE s.t (a integer, b integer, c text)`,
		`CREATE TRIGGER tt AFTER UPDATE ON s.t REFERENCING OLD TABLE AS o NEW TABLE AS "N" FOR EACH STATEMENT EXECUTE FUNCTION s.trg()`,
		`CREATE CONSTRAINT TRIGGER ct AFTER INSERT ON s.t FROM s.fp DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION s.trg()`,
		`ALTER TABLE s.t ENABLE REPLICA TRIGGER tt`,
		`CREATE RULE r AS ON INSERT TO s.t DO ALSO (NOTIFY x; SELECT 1)`,
		`ALTER TABLE s.t ENABLE ALWAYS RULE r`,
		// Columns dropped, renamed, added.
		`ALTER TABLE s.t DROP COLUMN b, ADD COLUMN d integer DEFAULT 5, ADD COLUMN "E e" text[] DEFAULT ARRAY['a','b']`,
		// Constraints and indexes.
		`CREATE TABLE s.k (a integer, b integer, c text, r int4range,
			CONSTRAINT k_nn UNIQUE NULLS NOT DISTINCT (a) INCLUDE (c) WITH (fillfactor = 60) DEFERRABLE,
			CONSTRAINT k_ex EXCLUDE USING gist (a WITH =, r WITH &&) WHERE (a > 0) DEFERRABLE INITIALLY DEFERRED,
			CONSTRAINT k_ck CHECK (a < b) NO INHERIT,
			PRIMARY KEY (b))`,
		`CREATE TABLE s.fk (b integer, c integer, FOREIGN KEY (b) REFERENCES s.k (b) MATCH FULL ON UPDATE SET NULL ON DELETE SET DEFAULT (b))`,
		`ALTER TABLE s.fk ADD CONSTRAINT nv FOREIGN KEY (c) REFERENCES s.k (b) NOT VALID`,
		`CREATE UNIQUE INDEX k_u ON s.k (a DESC NULLS LAST, c COLLATE "C" text_pattern_ops)`,
		`CREATE INDEX k_brin ON s.k USING brin (a) WITH (pages_per_range = 4)`,
		`INSERT INTO s.fk VALUES (NULL, NULL), (NULL, NULL)`,
		// A partitioned table's primary key, foreign key and check.
		`CREATE TABLE s.pp (k integer PRIMARY KEY, v integer REFERENCES s.k (b), CHECK (v > 0)) PARTITION BY HASH (k)`,
		`CREATE TABLE s.pp0 PARTITION OF s.pp (CONSTRAINT own CHECK (v < 100)) FOR VALUES WITH (MODULUS 2, REMAINDER 0)`,
		`CREATE TABLE s.pp1 PARTITION OF s.pp FOR VALUES WITH (MODULUS 2, REMAINDER 1) WITH (fillfactor = 50)`,
		`CREATE INDEX pp1_own ON s.pp1 (v)`,
		`CREATE TABLE s.ppd (a integer, b text) PARTITION BY RANGE (a, lower(b) COLLATE "C" text_pattern_ops)`,
		`CREATE TABLE s.ppd_def PARTITION OF s.ppd DEFAULT`,
		`CREATE TABLE s.ppd1 PARTITION OF s.ppd FOR VALUES FROM (MINVALUE, MINVALUE) TO (1, 'x')`,
		`ALTER TABLE s.pp1 ENABLE ROW LEVEL SECURITY`,
		`CREATE POLICY p ON s.pp1 FOR INSERT WITH CHECK (v > 0)`,
		// Inheritance from two parents.
		`CREATE TABLE s.p1 (a integer CHECK (a > 0), x text)`,
		`CREATE TABLE s.p2 (a integer, y text DEFAULT 'y')`,
		`CREATE TABLE s.ch (z integer, CONSTRAINT zc CHECK (z > 0)) INHERITS (s.p2, s.p1)`,
		// Views.
		`CREATE VIEW s.v (one, "Two") WITH (security_invoker, check_option = cascaded) AS SELECT a, d FROM s.t`,
		`COMMENT ON VIEW s.v IS E'a\nmultiline\\comment'`,
		`GRANT SELECT ("Two") ON s.v TO pg_monitor`,
		`CREATE TRIGGER vt INSTEAD OF UPDATE ON s.v FOR EACH ROW EXECUTE FUNCTION s.trg()`,
		`CREATE RECURSIVE VIEW s.rv (n) AS VALUES (1) UNION ALL SELECT n + 1 FROM rv WHERE n < 5`,
		`CREATE MATERIALIZED VIEW s.mv WITH (fillfactor = 80) AS SELECT a, d FROM s.t`,
		`CREATE INDEX mv_a ON s.mv (a)`,
		`CREATE INDEX mv_x ON s.mv ((a + 1))`,
		`ALTER INDEX s.mv_x ALTER COLUMN 1 SET STATISTICS 50`,
		`ALTER MATERIALIZED VIEW s.mv CLUSTER ON mv_a`,
		`GRANT SELECT ON s.mv TO pg_monitor`,
		// Routines.
		`CREATE FUNCTION s.f(a integer, VARIADIC b text[] DEFAULT '{x,y''z}') RETURNS TABLE (n integer, "M" text)
			LANGUAGE sql STABLE SECURITY DEFINER LEAKPROOF PARALLEL SAFE COST 7 ROWS 13
			SET search_path = s, "$user", public SET "app.x" = 'it''s' AS $_$SELECT 1, '$$'::text$_$`,
		`CREATE FUNCTION s.g(INOUT a anyelement, OUT b anyarray) LANGUAGE plpgsql CALLED ON NULL INPUT AS $$BEGIN b := ARRAY[a]; END$$`,
		`CREATE PROCEDURE s.pr(OUT b integer, IN a integer DEFAULT 1) LANGUAGE sql SECURITY DEFINER BEGIN ATOMIC INSERT INTO s.t (a) VALUES (1); SELECT 1; END`,
		`REVOKE EXECUTE ON PROCEDURE s.pr FROM PUBLIC`,
		`COMMENT ON PROCEDURE s.pr IS 'proc'`,
		`CREATE AGGREGATE s.mavg(integer) (SFUNC = int4_avg_accum, STYPE = bigint[], SSPACE = 16, FINALFUNC = int8_avg, INITCOND = '{0,0}',
			COMBINEFUNC = int4_avg_combine, MSFUNC = int4_avg_accum, MINVFUNC = int4_avg_accum_inv, MSTYPE = bigint[], MFINALFUNC = int8_avg,
			MINITCOND = '{0,0}', PARALLEL = RESTRICTED)`,
		`CREATE AGGREGATE s.mx(integer) (SFUNC = int4larger, STYPE = integer, SORTOP = >, FINALFUNC_MODIFY = READ_WRITE)`,
		`CREATE AGGREGATE s.hr(VARIADIC "any" ORDER BY VARIADIC "any") (SFUNC = ordered_set_transition_multi, STYPE = internal, FINALFUNC = rank_final, FINALFUNC_EXTRA, HYPOTHETICAL)`,
		`GRANT EXECUTE ON FUNCTION s.mx(integer) TO pg_monitor`,
		// Types.
		`CREATE TYPE s.tr AS RANGE (SUBTYPE = text, SUBTYPE_OPCLASS = text_pattern_ops, COLLATION = "C", MULTIRANGE_TYPE_NAME = s.trm)`,
		`CREATE TYPE s.e AS ENUM ()`,
		`ALTER TYPE s.e ADD VALUE 'b'`,
		`ALTER TYPE s.e ADD VALUE 'a' BEFORE 'b'`,
		`CREATE TYPE s.empty AS ()`,
		`CREATE DOMAIN s.dt AS varchar(10)[] COLLATE "C" DEFAULT '{}' CHECK (cardinality(VALUE) < 5)`,
		`GRANT USAGE ON DOMAIN s.dt TO pg_monitor`,
		`CREATE TABLE s.uses (a s.dt, b s.trm, c s.e[] DEFAULT '{a}', d varchar(3)[][], e interval hour to second(2), f bit varying(3), g numeric(5,-2), h timestamp(3) with time zone, "i" "char", j bpchar)`,
		// Sequences.
		`CREATE UNLOGGED SEQUENCE s.us AS smallint INCREMENT -1`,
		`CREATE SEQUENCE s.owned OWNED BY s.uses.g`,
		`COMMENT ON SEQUENCE s.owned IS 'o'`,
		// Defaults, event triggers.
		`ALTER DEFAULT PRIVILEGES REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC`,
		`ALTER DEFAULT PRIVILEGES IN SCHEMA s GRANT USAGE ON TYPES TO pg_monitor WITH GRANT OPTION`,
		`ALTER DEFAULT PRIVILEGES GRANT USAGE ON SCHEMAS TO pg_monitor`,
		`CREATE FUNCTION s.ev() RETURNS event_trigger LANGUAGE plpgsql AS $$BEGIN END$$`,
		`CREATE EVENT TRIGGER ev ON sql_drop EXECUTE FUNCTION s.ev()`,
		`ALTER EVENT TRIGGER ev ENABLE ALWAYS`,
		`COMMENT ON EVENT TRIGGER ev IS 'e'`,
		`GRANT CREATE ON SCHEMA public TO pg_monitor`,
		`COMMENT ON EXTENSION btree_gist IS 'mine'`,
		// Column facts.
		`CREATE TABLE s.cols (a text, b text, c text NOT NULL) WITH (autovacuum_enabled = off, toast.autovacuum_enabled = off)`,
	)
	l.exec(l.conn,
		// Privileges changed on what CREATE DATABASE and CREATE EXTENSION made.
		`REVOKE USAGE ON SCHEMA public FROM PUBLIC`,
		`GRANT EXECUTE ON FUNCTION pg_catalog.pg_read_file(text) TO pg_monitor`,
		`REVOKE EXECUTE ON FUNCTION pg_catalog.pg_sleep(float8) FROM PUBLIC`,
		`REVOKE SELECT ON pg_catalog.pg_proc FROM PUBLIC`,
		`GRANT SELECT (rolpassword) ON pg_catalog.pg_authid TO pg_monitor WITH GRANT OPTION`,
		`REVOKE USAGE ON LANGUAGE plpgsql FROM PUBLIC`,
		`REVOKE EXECUTE ON FUNCTION public.cash_dist(money, money) FROM PUBLIC`,
		`GRANT USAGE ON TYPE public.gbtreekey4 TO pg_monitor WITH GRANT OPTION`,
		// Objects dropped with an extension they are no member of.
		`CREATE FUNCTION s.dep() RETURNS integer LANGUAGE sql AS 'SELECT 1'`,
		`ALTER FUNCTION s.dep() DEPENDS ON EXTENSION btree_gist`,
		`CREATE PROCEDURE s.depp() LANGUAGE sql AS ''`,
		`ALTER PROCEDURE s.depp() DEPENDS ON EXTENSION btree_gist`,
		`ALTER MATERIALIZED VIEW s.mv DEPENDS ON EXTENSION btree_gist`,
		`ALTER INDEX s.k_brin DEPENDS ON EXTENSION btree_gist`,
		`ALTER INDEX s.pp_pkey DEPENDS ON EXTENSION btree_gist`,
		`ALTER TRIGGER ct ON s.t DEPENDS ON EXTENSION btree_gist`,
		`ALTER TRIGGER ft_t ON s.fp1 DEPENDS ON EXTENSION btree_gist`,
		// An identity sequence's persistence, not its table's.
		`CREATE UNLOGGED TABLE s.ul (a integer GENERATED ALWAYS AS IDENTITY)`,
		`ALTER SEQUENCE s.ul_a_seq SET LOGGED`,
		`CREATE TABLE s.lg (a integer GENERATED ALWAYS AS IDENTITY)`,
		`ALTER SEQUENCE s.lg_a_seq SET UNLOGGED`,
	)
	// An index a failed CREATE INDEX CONCURRENTLY left.
	if _, err := l.conn.Exec(l.ctx, `CREATE UNIQUE INDEX CONCURRENTLY fk_bad ON s.fk ((1))`); err == nil {
		t.Fatal("the duplicate key did not fail")
	}
	if l.num >= 180000 {
		l.exec(l.conn,
			`CREATE TABLE s.tmp (id integer, during daterange, PRIMARY KEY (id, during WITHOUT OVERLAPS))`,
			`CREATE TABLE s.tfk (id integer, during daterange, FOREIGN KEY (id, PERIOD during) REFERENCES s.tmp (id, PERIOD during))`,
			`ALTER TABLE s.fk ADD CONSTRAINT ne FOREIGN KEY (c) REFERENCES s.k (b) NOT ENFORCED`,
			`ALTER TABLE s.t ADD CONSTRAINT nec CHECK (a > 0) NOT ENFORCED`,
			`ALTER TABLE s.t ADD COLUMN vg integer GENERATED ALWAYS AS (a + 1)`,
		)
	}
	for _, d := range l.fidelityDiff(bin) {
		t.Errorf("difference: %s", d)
	}
}
