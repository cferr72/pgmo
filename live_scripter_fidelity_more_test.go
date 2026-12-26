//go:build livedb

package pgmo

import (
	"os/exec"
	"testing"
)

// TestLiveScriptFidelityMore is the fidelity oracle over objects and options
// the first fixture lacks.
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
		// Partitions' indexes made with their parent's, as the replica identity
		// and CLUSTER ON index; the table names sort before their parents', and
		// the first index's name is not the server's.
		`CREATE TABLE s.z_ri (k integer NOT NULL, v integer NOT NULL, CONSTRAINT "z'pk" PRIMARY KEY (k)) PARTITION BY LIST (k)`,
		`CREATE TABLE s.m_ri PARTITION OF s.z_ri FOR VALUES IN (1, 2) PARTITION BY LIST (k)`,
		`CREATE TABLE s."a$$ri" PARTITION OF s.m_ri FOR VALUES IN (1)`,
		`CREATE UNIQUE INDEX "z I" ON s.z_ri (v, k)`,
		`ALTER TABLE ONLY s.m_ri REPLICA IDENTITY USING INDEX m_ri_pkey`,
		`ALTER TABLE s."a$$ri" REPLICA IDENTITY USING INDEX "a$$ri_v_k_idx"`,
		`ALTER TABLE s."a$$ri" CLUSTER ON "a$$ri_pkey"`,
		// And those indexes' own names, parameters, statistics and comments;
		// two of each partition's are named in the other order.
		`CREATE TABLE s.nm (k integer NOT NULL, v integer) PARTITION BY LIST (k)`,
		`CREATE TABLE s.nm1 PARTITION OF s.nm FOR VALUES IN (1)`,
		`CREATE TABLE s.nm2 PARTITION OF s.nm FOR VALUES IN (2) PARTITION BY LIST (k)`,
		`CREATE TABLE s.nm3 PARTITION OF s.nm2 FOR VALUES IN (2)`,
		`CREATE INDEX nm_z ON s.nm (k) WITH (fillfactor = 70)`,
		`CREATE INDEX nm_a ON s.nm (k)`,
		`CREATE INDEX nm_x ON s.nm (k, (v + 1))`,
		`ALTER TABLE s.nm ADD CONSTRAINT nm_pk PRIMARY KEY (k)`,
		`ALTER INDEX s.nm1_pkey RENAME TO "nm1 PK"`,
		`COMMENT ON INDEX s."nm1 PK" IS 'an index''s'`,
		`COMMENT ON CONSTRAINT "nm1 PK" ON s.nm1 IS 'a constraint''s'`,
		`ALTER INDEX s.nm1_k_idx RESET (fillfactor)`,
		`ALTER INDEX s.nm1_k_idx1 SET (fillfactor = 60, deduplicate_items = off)`,
		`ALTER INDEX s.nm3_k_idx RENAME TO nm3_own`,
		`ALTER INDEX s.nm2_k_expr_idx ALTER COLUMN 2 SET STATISTICS 7`,
		`ALTER INDEX s.nm3_k_expr_idx ALTER COLUMN 2 SET STATISTICS 9`,
		// Partitioned partitions' indexes with parameters of their own, two
		// levels of them, two on one key, and the topmost ones attached to them.
		`CREATE TABLE s.rm (k integer NOT NULL, v integer DEFAULT 3 CHECK (v > 0)) PARTITION BY LIST (k)`,
		`CREATE TABLE s.rm1 PARTITION OF s.rm (v DEFAULT 4) FOR VALUES IN (1, 2) PARTITION BY LIST (k)`,
		`CREATE TABLE s.rm2 PARTITION OF s.rm1 DEFAULT PARTITION BY LIST (k)`,
		`CREATE TABLE s.a_rm3 PARTITION OF s.rm2 FOR VALUES IN (1)`,
		`ALTER TABLE s.rm2 ADD CONSTRAINT rm2_pk PRIMARY KEY (k) WITH (fillfactor = 44)`,
		`ALTER TABLE s.rm1 ADD CONSTRAINT rm1_pk PRIMARY KEY (k) WITH (fillfactor = 55)`,
		`ALTER TABLE s.rm ADD PRIMARY KEY (k)`,
		`CREATE INDEX rm1_z ON s.rm1 (v) WITH (fillfactor = 61)`,
		`CREATE INDEX rm_z ON s.rm (v) WITH (fillfactor = 71)`,
		`CREATE INDEX rm1_a ON s.rm1 (v)`,
		`CREATE INDEX rm_a ON s.rm (v) WITH (fillfactor = 72)`,
		`ALTER INDEX s.a_rm3_v_idx SET (fillfactor = 33)`,
		`COMMENT ON INDEX s.rm1_z IS 'z'`,
		`ALTER TABLE ONLY s.rm1 REPLICA IDENTITY USING INDEX rm1_pk`,
		`CREATE TABLE s.rmf (k integer REFERENCES s.rm (k), l integer REFERENCES s.rm1 (k))`,
		`CREATE TRIGGER rmt AFTER INSERT ON s.rm FOR EACH ROW EXECUTE FUNCTION s.trg()`,
		`ALTER TABLE s.rm1 DISABLE TRIGGER rmt`,
		`CREATE TABLE s.lc (k integer) PARTITION BY LIST (k)`,
		`CREATE TABLE s.lc1 PARTITION OF s.lc (CONSTRAINT lc_own UNIQUE (k)) FOR VALUES IN (1)`,
		`CREATE UNIQUE INDEX lc_u ON s.lc (k)`,
		`ALTER TABLE s.lc1 REPLICA IDENTITY NOTHING`,
		`ALTER TABLE s.lc1 CLUSTER ON lc_own`,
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
		`ALTER INDEX s.nm3_own DEPENDS ON EXTENSION btree_gist`,
		`ALTER TRIGGER ct ON s.t DEPENDS ON EXTENSION btree_gist`,
		`ALTER TRIGGER ft_t ON s.fp1 DEPENDS ON EXTENSION btree_gist`,
		// An identity sequence's persistence, not its table's.
		`CREATE UNLOGGED TABLE s.ul (a integer GENERATED ALWAYS AS IDENTITY)`,
		`ALTER SEQUENCE s.ul_a_seq SET LOGGED`,
		`CREATE TABLE s.lg (a integer GENERATED ALWAYS AS IDENTITY)`,
		`ALTER SEQUENCE s.lg_a_seq SET UNLOGGED`,
	)
	// Operator classes and families: one of the family's own, loose members
	// and cross-type ones, an ordering operator, a storage type, a class with
	// no members in a system family, one name in two access methods, and what
	// needs a class: an index, an exclusion constraint, a partition key, a range.
	l.exec(l.conn,
		`CREATE TYPE s.oc_m AS ENUM ('a', 'b')`,
		`CREATE FUNCTION s.oc_cmp(s.oc_m, integer) RETURNS integer LANGUAGE sql IMMUTABLE AS 'SELECT 0'`,
		`CREATE FUNCTION s.oc_lt(s.oc_m, integer) RETURNS boolean LANGUAGE sql IMMUTABLE AS 'SELECT true'`,
		`CREATE OPERATOR s.<<< (FUNCTION = s.oc_lt, LEFTARG = s.oc_m, RIGHTARG = integer)`,
		`CREATE OPERATOR FAMILY s."oc F" USING btree`,
		`COMMENT ON OPERATOR FAMILY s."oc F" USING btree IS 'a family''s'`,
		`ALTER OPERATOR FAMILY s."oc F" USING btree OWNER TO pg_monitor`,
		`CREATE OPERATOR CLASS s.oc_c FOR TYPE s.oc_m USING btree FAMILY s."oc F" AS
			OPERATOR 1 < (anyenum, anyenum), OPERATOR 1 s.<<< (s.oc_m, integer), FUNCTION 1 (s.oc_m, s.oc_m) enum_cmp(anyenum, anyenum), FUNCTION 1 (s.oc_m, integer) s.oc_cmp(s.oc_m, integer)`,
		`ALTER OPERATOR FAMILY s."oc F" USING btree ADD OPERATOR 2 <= (anyenum, anyenum), FUNCTION 4 (s.oc_m, s.oc_m) btequalimage(oid)`,
		`CREATE OPERATOR CLASS s.oc_int DEFAULT FOR TYPE s.oc_m USING hash AS OPERATOR 1 = (anyenum, anyenum), FUNCTION 1 hashenum(anyenum)`,
		`CREATE OPERATOR CLASS s.oc_int FOR TYPE integer USING btree AS OPERATOR 1 <, OPERATOR 2 <=, OPERATOR 3 =, OPERATOR 4 >=, OPERATOR 5 >, FUNCTION 1 btint4cmp(integer, integer)`,
		`COMMENT ON OPERATOR CLASS s.oc_int USING btree IS 'a class''s'`,
		`ALTER OPERATOR CLASS s.oc_int USING btree OWNER TO pg_monitor`,
		`CREATE OPERATOR CLASS s.oc_bare FOR TYPE integer USING hash FAMILY integer_ops AS STORAGE integer`,
		`CREATE OPERATOR CLASS s.oc_g FOR TYPE point USING gist AS STORAGE box,
			OPERATOR 1 <<, OPERATOR 6 ~=, OPERATOR 15 <-> FOR ORDER BY float_ops,
			FUNCTION 1 gist_point_consistent(internal, point, smallint, oid, internal), FUNCTION 2 gist_box_union(internal, internal),
			FUNCTION 3 gist_point_compress(internal), FUNCTION 5 gist_box_penalty(internal, internal, internal),
			FUNCTION 6 gist_box_picksplit(internal, internal), FUNCTION 7 gist_box_same(box, box, internal),
			FUNCTION 8 gist_point_distance(internal, point, smallint, oid, internal)`,
		`CREATE TABLE s.oc_t (p point, i integer, EXCLUDE USING gist (p s.oc_g WITH ~=))`,
		`CREATE INDEX oc_i ON s.oc_t (i s.oc_int DESC)`,
		`CREATE TABLE s.oc_p (i integer) PARTITION BY RANGE (i s.oc_int)`,
		`CREATE ACCESS METHOD "My hash" TYPE INDEX HANDLER hashhandler`,
		`COMMENT ON ACCESS METHOD "My hash" IS 'a method''s'`,
		`CREATE OPERATOR CLASS s.oc_my DEFAULT FOR TYPE integer USING "My hash" AS OPERATOR 1 =, FUNCTION 1 hashint4(integer)`,
		`CREATE INDEX oc_my_i ON s.oc_t USING "My hash" (i)`,
		`CREATE ACCESS METHOD heap2 TYPE TABLE HANDLER heap_tableam_handler`,
		`CREATE TABLE s.am_t (a integer) USING heap2`,
		`CREATE MATERIALIZED VIEW s.am_m USING heap2 AS SELECT 1 AS a`,
		`CREATE TYPE s.oc_r AS RANGE (SUBTYPE = integer, SUBTYPE_OPCLASS = s.oc_int)`,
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
	if l.num >= 190000 {
		l.exec(l.conn,
			`CREATE FUNCTION s.fdw_conn(oid, oid, internal) RETURNS text LANGUAGE c AS '$libdir/postgres_fdw', 'postgres_fdw_connection'`,
			`CREATE FOREIGN DATA WRAPPER fdw_c CONNECTION s.fdw_conn OPTIONS (a 'b')`,
			`CREATE AGGREGATE s.sup(integer) (SFUNC = int4pl, STYPE = integer, SUPPORT = int8inc_support, PARALLEL = SAFE)`,
		)
	}
	for _, d := range l.fidelityDiff(bin) {
		t.Errorf("difference: %s", d)
	}
}
