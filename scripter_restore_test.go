package pgmo_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// The script of a function ends by putting back what its DROP or CREATE OR
// REPLACE takes along: its loose places in operator families under DROP and
// CREATE alone, DEPENDS ON EXTENSION under ALTER too. Each read asks for the
// function by its catalog and OID; the other verbs read neither.
func TestScriptFunctionRestores(t *testing.T) {
	const dependsMatch = "d.deptype = 'x'"
	family := "\nALTER OPERATOR FAMILY app.\"My f\" USING btree ADD\n    FUNCTION 4 (integer, integer) pg_catalog.btequalimage(oid);\n"
	depends := "\nALTER FUNCTION app.f(integer, app.mood[]) DEPENDS ON EXTENSION \"My ext\";\n"
	for _, tc := range []struct {
		verb            pgmo.ScriptVerb
		want            string
		family, depends bool
	}{
		{pgmo.ScriptDropAndCreate, "DROP FUNCTION app.f(integer, app.mood[]);\n\nCREATE FUNCTION app.f()\n" + family + depends, true, true},
		{pgmo.ScriptAlter, "CREATE OR REPLACE FUNCTION app.f()\n" + depends, false, true},
		{pgmo.ScriptCreate, "CREATE FUNCTION app.f()\n", false, false},
		{pgmo.ScriptDrop, "DROP FUNCTION app.f(integer, app.mood[]);\n", false, false},
	} {
		t.Run(tc.verb.String(), func(t *testing.T) {
			f := pgmotest.New(t)
			app := f.Database("appdb")
			row := append([]any(nil), rowFunction...)
			row[7] = "" // no extension's
			app.On(functionMatch, rowsOf(functionTypes, row))
			app.On(bodyMatch, rowsOf(routineBodyTypes, []any{"x", "CREATE OR REPLACE FUNCTION app.f()"}))
			app.On(familyOperatorMatch, rowsOf(familyOperatorTypes))
			app.On(familyFunctionMatch, rowsOf(familyFunctionTypes,
				[]any{uint32(70001), uint32(0), false, false, uint32(70022), int32(4), []string{"pg_catalog", "btequalimage"}, []string{"oid"}, uint32(23), "integer", uint32(23), "integer"}))
			app.On(operatorFamilyMatch, rowsOf(operatorFamilyTypes, rowOperatorFamily))
			app.On(dependsMatch, rowsOf([]uint32{pgtype.TextOID, pgtype.OIDOID, pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID},
				[]any{"pg_proc", uint32(41001), uint32(500), "", "function", "app.f(integer, app.mood[])", "My ext"}))
			got, err := pgmo.NewScripter(f.Server().DatabaseRef("appdb"), pgmo.ScriptOptions{Verb: tc.verb, SchemaQualify: true}).
				ScriptFunction(t.Context(), "app", "f", nil)
			want := strings.ReplaceAll(tc.want, "app.f()\n", "app.f();\n")
			if err != nil || got != want {
				t.Errorf("err %v, script\n%s\nwant\n%s", err, got, want)
			}
			var family, depends bool
			for _, q := range app.Queries() {
				of := strings.Contains(q.Text, "$1::pg_catalog.text = 'pg_proc'")
				on := strings.Contains(q.Text, dependsMatch)
				if family, depends = family || of, depends || on; of || on {
					if q.Arg(0) != "pg_proc" || q.Arg(1) != pgmo.OID(41001) && q.Arg(1) != uint32(41001) {
						t.Errorf("read by %v", q.Args)
					}
				}
			}
			if family != tc.family || depends != tc.depends {
				t.Errorf("families read %v, extensions %v", family, depends)
			}
		})
	}
}
