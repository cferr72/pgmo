//go:build livedb

package pgmo

import (
	"slices"
	"testing"
)

// TestLiveScriptDatabaseAttachedKeys: the database's script keeps the keys of a
// partition's own that are attached to plain indexes of the parent's, each on
// its own index. ATTACH PARTITION and CREATE INDEX take the first that fits.
func TestLiveScriptDatabaseAttachedKeys(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		// The columns in another order, beside the copy of the parent's key; the
		// second under the server's name for that, with all a key can have.
		`CREATE TABLE s.y (a integer NOT NULL, b integer, CONSTRAINT yk UNIQUE (a)) PARTITION BY LIST (a)`,
		`CREATE TABLE s.y1 (b integer, a integer NOT NULL, CONSTRAINT y1c UNIQUE (a)) PARTITION BY LIST (a)`,
		`CREATE TABLE s.y2 (b integer, a integer NOT NULL, CONSTRAINT y2c UNIQUE (a) WITH (fillfactor = 70))`,
		`ALTER TABLE s.y ATTACH PARTITION s.y1 FOR VALUES IN (1)`,
		`ALTER TABLE s.y ATTACH PARTITION s.y2 FOR VALUES IN (2)`,
		`CREATE TABLE s.y11 PARTITION OF s.y1 FOR VALUES IN (1)`,
		`ALTER TABLE s.y1 ADD CONSTRAINT own UNIQUE (a)`,
		`ALTER TABLE s.y2 ADD CONSTRAINT y2_a_key PRIMARY KEY (a) WITH (fillfactor = 60)`,
		`CREATE UNIQUE INDEX yi ON s.y (a)`,
		`ALTER TABLE s.y2 ADD CONSTRAINT a_free UNIQUE (a)`,
		`COMMENT ON CONSTRAINT y2_a_key ON s.y2 IS 'its own'`,
		`COMMENT ON CONSTRAINT y2c ON s.y2 IS 'a copy'`,
		`ALTER TABLE s.y2 REPLICA IDENTITY USING INDEX y2_a_key`,
		`CREATE TABLE s.f (a integer REFERENCES s.y2)`,
		`CREATE VIEW s.v AS SELECT a, b FROM s.y2 GROUP BY a`,
		// Two keys on two plain indexes, their names in the order of neither
		// those nor the other partition's; and more, attached to nothing.
		`CREATE TABLE s.p (a integer NOT NULL, b integer) PARTITION BY LIST (a)`,
		`CREATE UNIQUE INDEX pz ON s.p (a)`,
		`CREATE UNIQUE INDEX pa ON s.p (a)`,
		`CREATE TABLE s.p1 (a integer NOT NULL, b integer, CONSTRAINT z UNIQUE (a))`,
		`ALTER TABLE s.p1 ADD CONSTRAINT c UNIQUE (a)`,
		`CREATE TABLE s.p2 (a integer NOT NULL, b integer, CONSTRAINT d UNIQUE (a))`,
		`ALTER TABLE s.p2 ADD CONSTRAINT w UNIQUE (a)`,
		`ALTER TABLE s.p ATTACH PARTITION s.p1 FOR VALUES IN (1)`,
		`ALTER TABLE s.p ATTACH PARTITION s.p2 FOR VALUES IN (2)`,
		`ALTER TABLE s.p1 ADD CONSTRAINT a_free1 UNIQUE (a)`,
		`CREATE UNIQUE INDEX a_free2 ON s.p2 (a)`,
		// Indexes made anew, and one attached to nothing beside the key.
		`CREATE TABLE s.x (a integer NOT NULL, b integer, CONSTRAINT xk UNIQUE (a)) PARTITION BY LIST (a)`,
		`CREATE TABLE s.x1 (a integer NOT NULL, b integer, CONSTRAINT x1c UNIQUE (a) WITH (fillfactor = 50)) PARTITION BY LIST (a)`,
		`ALTER TABLE s.x ATTACH PARTITION s.x1 FOR VALUES IN (1)`,
		`ALTER TABLE s.x1 ADD CONSTRAINT x_own UNIQUE (a)`,
		`CREATE UNIQUE INDEX xi ON s.x (a)`,
		`ALTER TABLE s.x1 ADD CONSTRAINT a_free3 UNIQUE (a)`)
	want := l.keyState()
	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	l.recreate()
	l.exec(l.conn, r.String())
	if got := l.keyState(); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q\n%s", got, want, r)
	}
}
