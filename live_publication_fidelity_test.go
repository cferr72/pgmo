//go:build livedb

package pgmo

import (
	"os/exec"
	"testing"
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
	for _, d := range l.fidelityDiff(bin) {
		t.Errorf("difference: %s", d)
	}
}
