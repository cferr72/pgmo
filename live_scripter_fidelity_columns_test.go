//go:build livedb

package pgmo

import (
	"os/exec"
	"strings"
	"testing"
)

// TestLiveScriptFidelityColumns is the fidelity oracle over what PostgreSQL's
// own regression database showed the other fixtures lack: a partition's columns
// in an order of its own, a child's NOT NULL and generated columns, two keys
// alike, and a procedure's overloads.
func TestLiveScriptFidelityColumns(t *testing.T) {
	bin, err := exec.LookPath("pg_dump")
	if err != nil {
		t.Skip("no pg_dump on PATH")
	}
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE FUNCTION s.trg() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RETURN NULL; END$$`,
		// Partitions in another order, one partitioned, one below it, with
		// what a partition takes from its parent and what it has of its own.
		`CREATE TABLE s.ref (r integer PRIMARY KEY)`,
		`CREATE TABLE s.o (a integer NOT NULL, b text DEFAULT 'p', g integer GENERATED ALWAYS AS (a * 2) STORED, r integer REFERENCES s.ref,
			CONSTRAINT o_ck CHECK (a > 0), CONSTRAINT o_pk PRIMARY KEY (a)) PARTITION BY RANGE (a)`,
		`CREATE INDEX o_b ON s.o (b)`,
		`CREATE TRIGGER o_t AFTER INSERT ON s.o FOR EACH ROW EXECUTE FUNCTION s.trg()`,
		`CREATE TABLE s."o 1" (r integer, g integer GENERATED ALWAYS AS (a * 2) STORED, b text COLLATE "C" DEFAULT 'own', a integer NOT NULL,
			CONSTRAINT o_ck CHECK (a > 0), CONSTRAINT mine CHECK (b <> ''))`,
		`ALTER TABLE s."o 1" ALTER COLUMN b SET STORAGE EXTERNAL`,
		`ALTER TABLE s."o 1" ALTER COLUMN b TYPE text COLLATE "default"`,
		`ALTER TABLE s.o ATTACH PARTITION s."o 1" FOR VALUES FROM (1) TO (10)`,
		`COMMENT ON COLUMN s."o 1".b IS 'own'`,
		`COMMENT ON INDEX s."o 1_b_idx" IS 'an index''s'`,
		`CREATE TABLE s.o2 (r integer, b text, g integer GENERATED ALWAYS AS (a * 2) STORED, a integer NOT NULL, CONSTRAINT o_ck CHECK (a > 0)) PARTITION BY RANGE (a)`,
		`ALTER TABLE s.o ATTACH PARTITION s.o2 FOR VALUES FROM (10) TO (20)`,
		`CREATE UNLOGGED TABLE s.o21 (a integer NOT NULL, r integer, b text, g integer GENERATED ALWAYS AS (a * 2) STORED, CONSTRAINT o_ck CHECK (a > 0)) WITH (fillfactor = 50)`,
		`ALTER TABLE s.o2 ATTACH PARTITION s.o21 DEFAULT`,
		`CREATE TABLE s.o3 PARTITION OF s.o DEFAULT`,
		`ALTER TABLE s.o ADD CONSTRAINT o_nv CHECK (a < 1000) NOT VALID`,
		// An inheritance child's own column repeating a generated one.
		`CREATE TABLE s.gp (a integer, b integer GENERATED ALWAYS AS (a * 2) STORED)`,
		`CREATE TABLE s.gc (a integer, b integer GENERATED ALWAYS AS (a * 2) STORED)`,
		`ALTER TABLE s.gc INHERIT s.gp`,
		// A foreign partition in another order.
		`CREATE FOREIGN DATA WRAPPER w`, `CREATE SERVER srv FOREIGN DATA WRAPPER w`,
		`CREATE TABLE s.fo (a integer NOT NULL, b text, g integer GENERATED ALWAYS AS (a * 2) STORED, CONSTRAINT fo_ck CHECK (a > 0)) PARTITION BY RANGE (a)`,
		`CREATE TRIGGER fo_t AFTER INSERT ON s.fo FOR EACH ROW EXECUTE FUNCTION s.trg()`,
		`CREATE FOREIGN TABLE s."fo 1" (g integer GENERATED ALWAYS AS (a * 2) STORED, b text OPTIONS (column_name 'B') DEFAULT 'own', a integer NOT NULL,
			CONSTRAINT fo_ck CHECK (a > 0), CONSTRAINT mine CHECK (b <> '')) SERVER srv OPTIONS (t 'x')`,
		`ALTER TABLE s.fo ATTACH PARTITION s."fo 1" FOR VALUES FROM (1) TO (10)`,
		`ALTER FOREIGN TABLE s."fo 1" DISABLE TRIGGER fo_t`,
		`COMMENT ON COLUMN s."fo 1".b IS 'own'`,
		`ALTER TABLE s.fo ADD CONSTRAINT fo_nv CHECK (a < 1000) NOT VALID`,
		// Two keys on the same columns.
		`CREATE TABLE s.dup (a integer, b integer, CONSTRAINT dup_pk PRIMARY KEY (a), CONSTRAINT dup_x EXCLUDE USING btree (b WITH =))`,
		`ALTER TABLE s.dup ADD CONSTRAINT dup_u UNIQUE (a) WITH (fillfactor = 50)`,
		`ALTER TABLE s.dup ADD CONSTRAINT dup_u2 UNIQUE (a) INCLUDE (b)`,
		`ALTER TABLE s.dup ADD CONSTRAINT dup_x2 EXCLUDE USING btree (b WITH =)`,
		`COMMENT ON CONSTRAINT dup_u ON s.dup IS 'the second'`,
		`ALTER TABLE s.dup REPLICA IDENTITY USING INDEX dup_u2`,
		// Overloads a list of types alone does not tell apart.
		`CREATE PROCEDURE s.p(OUT a integer, IN b integer, IN c integer) LANGUAGE plpgsql AS $$BEGIN a := 1; END$$`,
		`CREATE PROCEDURE s.p(IN a integer, IN b integer, IN c integer) LANGUAGE plpgsql AS $$BEGIN END$$`,
		`COMMENT ON PROCEDURE s.p(OUT integer, IN integer, IN integer) IS 'out'`,
		`REVOKE EXECUTE ON PROCEDURE s.p(IN integer, IN integer, IN integer) FROM PUBLIC`,
	)
	if l.num >= 170000 {
		l.exec(l.conn, `CREATE TABLE s.idp (a integer GENERATED ALWAYS AS IDENTITY, k integer) PARTITION BY LIST (k)`,
			`CREATE TABLE s.idp1 (k integer, a integer NOT NULL)`,
			`ALTER TABLE s.idp ATTACH PARTITION s.idp1 FOR VALUES IN (1)`)
	} else {
		l.exec(l.conn, `CREATE TABLE s.idp (a integer, k integer) PARTITION BY LIST (k)`,
			`CREATE TABLE s.idp1 (k integer, a integer GENERATED ALWAYS AS IDENTITY (START 7))`,
			`ALTER TABLE s.idp ATTACH PARTITION s.idp1 FOR VALUES IN (1)`)
	}
	if l.num >= 180000 {
		l.exec(l.conn,
			// NOT NULL constraints: a partition's under names of their own, a
			// child's of its own beside a key, one validated where the parent's
			// is not.
			`CREATE TABLE s.np (a integer NOT NULL, b integer NOT NULL) PARTITION BY LIST (a)`,
			`CREATE TABLE s.np1 (a integer NOT NULL, b integer CONSTRAINT two NOT NULL)`,
			`ALTER TABLE s.np ATTACH PARTITION s.np1 FOR VALUES IN (1)`,
			`CREATE TABLE s.ni (a integer PRIMARY KEY)`,
			`CREATE TABLE s.ni1 (PRIMARY KEY (a), CONSTRAINT a_nn NOT NULL a) INHERITS (s.ni)`,
			`CREATE TABLE s.nv (a integer)`,
			`CREATE TABLE s.nv1 () INHERITS (s.nv)`,
			`CREATE TABLE s.nw (a integer NOT NULL)`,
			`CREATE TABLE s.nv2 () INHERITS (s.nv, s.nw)`,
			`ALTER TABLE s.nv ADD NOT NULL a NOT VALID`,
			`ALTER TABLE s.nv1 VALIDATE CONSTRAINT nv_a_not_null`,
			`COMMENT ON CONSTRAINT nv_a_not_null ON s.nv1 IS 'valid'`)
	}
	for _, d := range l.fidelityDiff(bin) {
		t.Errorf("difference: %s", d)
	}
	script, err := NewScripter(l.s.DatabaseRef(l.db), DefaultScriptOptions()).ScriptTable(l.ctx, "s", "o 1")
	if err != nil || !strings.Contains(script, `ALTER TABLE s.o ATTACH PARTITION s."o 1" FOR VALUES FROM (1) TO (10);`) {
		t.Errorf("ScriptTable of a reordered partition: %v\n%s", err, script)
	}
}
