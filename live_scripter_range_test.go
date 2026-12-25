//go:build livedb

package pgmo

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// TestLiveScriptRangeConstructors: no script of a constructor function of a
// range or multirange type makes or drops it; after running each, DROP TYPE
// still drops them all.
func TestLiveScriptRangeConstructors(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA "S s"`,
		`CREATE TYPE "S s"."R r" AS RANGE (subtype = integer, multirange_type_name = "S s"."M m")`,
		`CREATE FUNCTION "S s".mine(integer) RETURNS integer LANGUAGE internal IMMUTABLE STRICT AS 'int4abs'`)
	rows, err := l.conn.Query(l.ctx, `SELECT proname, proargtypes::pg_catalog.oid[] FROM pg_catalog.pg_proc
		WHERE pronamespace = '"S s"'::pg_catalog.regnamespace AND proname <> 'mine' ORDER BY oid`)
	if err != nil {
		t.Fatal(err)
	}
	type constructor struct {
		Name string
		Args []OID
	}
	cs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[constructor])
	if err != nil || len(cs) != 5 {
		t.Fatalf("%d constructors, %v", len(cs), err)
	}
	for _, verb := range []ScriptVerb{ScriptCreate, ScriptDrop, ScriptDropAndCreate, ScriptAlter} {
		o := DefaultScriptOptions()
		o.Verb = verb
		sc := NewScripter(l.s.DatabaseRef(l.db), o)
		for _, c := range cs {
			s, err := sc.ScriptFunction(l.ctx, "S s", c.Name, c.Args)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(s, `-- function "S s"."`+c.Name+`"(`) || !strings.HasSuffix(s, ` is a constructor of type "S s"."`+c.Name+"\": created and dropped with it\n") {
				t.Errorf("%s of %s%v:\n%s", verb, c.Name, c.Args, s)
			}
			if _, err := l.conn.Exec(l.ctx, s); err != nil {
				t.Errorf("%s of %s%v: %v\n%s", verb, c.Name, c.Args, err, s)
			}
		}
		if s, err := sc.ScriptFunction(l.ctx, "S s", "mine", nil); err != nil || strings.HasPrefix(s, "--") {
			t.Errorf("%s of an internal function of the user's: %v\n%s", verb, err, s)
		}
	}
	l.exec(l.conn, `DROP TYPE "S s"."R r"`)
}
