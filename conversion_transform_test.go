package pgmo_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

const (
	conversionMatch = "FROM pg_catalog.pg_conversion cv\n"
	transformMatch  = "FROM pg_catalog.pg_transform tr\n"
)

var (
	conversionTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.TextArrayOID, pgtype.BoolOID, pgtype.TextOID}
	rowConversion1 = []any{uint32(4000), "pg_catalog", "c1", "postgres", true, "x", "LATIN1", "UTF8", []string{"pg_catalog", "f"}, false, ""}
	rowConversion2 = []any{uint32(70001), "S s", "My c", "ann", false, "", "UTF8", "LATIN1", []string{"app", "g"}, true, "it's"}

	transformTypes = []uint32{pgtype.OIDOID, pgtype.BoolOID, pgtype.TextOID, pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID,
		pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextOID}
	rowTransform1 = []any{uint32(70002), false, "x", uint32(23), "integer", "plperl", []string{"app", "f"}, []string{}, ""}
	rowTransform2 = []any{uint32(70003), false, "", uint32(70000), "app.mood", "My l", []string{"app", "f"}, []string{"app", "To"}, "it's"}
)

// The listings and the single reads fill every field, the filter and the key
// are in the query, and a missing object is ErrNotFound.
func TestConversionsAndTransforms(t *testing.T) {
	no := false
	f := pgmotest.New(t)
	other := f.Database("appdb")
	other.On(conversionMatch, rowsOf(conversionTypes, rowConversion1, rowConversion2))
	other.On(transformMatch, rowsOf(transformTypes, rowTransform1, rowTransform2))
	d := f.Server().DatabaseRef("appdb")
	user := pgmo.ObjectFilter{System: &no, ExtensionMember: &no}

	cs, err := d.Conversions(t.Context(), user)
	if err != nil || len(cs) != 2 || cs[0].Database() != d {
		t.Fatalf("%d conversions, %v", len(cs), err)
	}
	q := lastQuery(other).Text
	for i, want := range []pgmo.Conversion{
		{Origin: pgmo.Origin{IsSystem: true, Extension: "x"}, OID: 4000, Schema: "pg_catalog", Name: "c1", Owner: "postgres",
			Source: "LATIN1", Destination: "UTF8", Function: pgmo.ObjectName{Schema: "pg_catalog", Name: "f"}},
		{OID: 70001, Schema: "S s", Name: "My c", Owner: "ann", Source: "UTF8", Destination: "LATIN1",
			Function: pgmo.ObjectName{Schema: "app", Name: "g"}, Default: true, Comment: "it's"},
	} {
		cs[i].SetDatabase(nil)
		if !reflect.DeepEqual(*cs[i], want) {
			t.Errorf("conversion %d = %+v, want %+v", i, *cs[i], want)
		}
	}
	ts, err := d.Transforms(t.Context(), user)
	if err != nil || len(ts) != 2 || ts[0].Database() != d {
		t.Fatalf("%d transforms, %v", len(ts), err)
	}
	q += lastQuery(other).Text
	for i, want := range []pgmo.Transform{
		{Origin: pgmo.Origin{Extension: "x"}, OID: 70002, TypeOID: 23, Type: "integer", Language: "plperl", FromSQL: pgmo.ObjectName{Schema: "app", Name: "f"}},
		{OID: 70003, TypeOID: 70000, Type: "app.mood", Language: "My l", FromSQL: pgmo.ObjectName{Schema: "app", Name: "f"},
			ToSQL: pgmo.ObjectName{Schema: "app", Name: "To"}, Comment: "it's"},
	} {
		ts[i].SetDatabase(nil)
		if !reflect.DeepEqual(*ts[i], want) {
			t.Errorf("transform %d = %+v, want %+v", i, *ts[i], want)
		}
	}
	for _, w := range []string{"d.objid = cv.oid", "\nORDER BY n.nspname, cv.conname", "AND NOT tr.oid < 16384 AND NOT EXISTS", "d.objid = tr.oid"} {
		if !strings.Contains(q, w) {
			t.Errorf("no %q in\n%s", w, q)
		}
	}
	if _, err := d.ConversionByName(t.Context(), "S s", "My c"); err != nil || lastQuery(other).Arg(0) != "S s" || lastQuery(other).Arg(1) != "My c" {
		t.Errorf("conversion by name: %v", err)
	}
	if _, err := d.TransformByType(t.Context(), 23, "plperl"); err != nil || lastQuery(other).Arg(1) != "plperl" {
		t.Errorf("transform by type: %v", err)
	}
	if _, err := d.ConversionByName(t.Context(), "", "c"); !errors.Is(err, pgmo.ErrSchemaRequired) {
		t.Errorf("no schema: %v", err)
	}

	f = pgmotest.New(t)
	f.On(conversionMatch, rowsOf(conversionTypes))
	f.On(transformMatch, rowsOf(transformTypes))
	d = f.Server().DatabaseRef(pgmotest.DefaultDatabase)
	if _, err := d.ConversionByName(t.Context(), "s", "x"); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("missing conversion: %v", err)
	}
	if _, err := d.TransformByType(t.Context(), 23, "x"); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("missing transform: %v", err)
	}
}

// Each verb's statements, and the note for an extension's member.
func TestScriptConversionAndTransform(t *testing.T) {
	for name, tc := range map[string]struct {
		conversion, transform []any
		verb                  pgmo.ScriptVerb
		want                  string
	}{
		"conversion": {conversion: rowConversion2, want: `CREATE DEFAULT CONVERSION "S s"."My c" FOR 'UTF8' TO 'LATIN1' FROM app.g;

ALTER CONVERSION "S s"."My c" OWNER TO ann;

COMMENT ON CONVERSION "S s"."My c" IS 'it''s';
`},
		"conversion drop":   {conversion: rowConversion2, verb: pgmo.ScriptDrop, want: "DROP CONVERSION \"S s\".\"My c\";\n"},
		"conversion member": {conversion: rowConversion1, want: "-- conversion pg_catalog.c1 is a member of extension x: CREATE EXTENSION creates it and DROP EXTENSION drops it\n"},
		"transform": {transform: rowTransform2, want: `CREATE TRANSFORM FOR app.mood LANGUAGE "My l" (
    FROM SQL WITH FUNCTION app.f(internal),
    TO SQL WITH FUNCTION app."To"(internal)
);

COMMENT ON TRANSFORM FOR app.mood LANGUAGE "My l" IS 'it''s';
`},
		"transform drop":   {transform: rowTransform2, verb: pgmo.ScriptDrop, want: "DROP TRANSFORM FOR app.mood LANGUAGE \"My l\";\n"},
		"transform member": {transform: rowTransform1, want: "-- transform FOR integer LANGUAGE plperl is a member of extension x: CREATE EXTENSION creates it and DROP EXTENSION drops it\n"},
	} {
		f := pgmotest.New(t)
		o := pgmo.DefaultScriptOptions()
		o.Verb = tc.verb
		sc := pgmo.NewScripter(f.Server().DatabaseRef(pgmotest.DefaultDatabase), o)
		var got string
		var err error
		if tc.conversion != nil {
			f.On(conversionMatch, rowsOf(conversionTypes, tc.conversion))
			got, err = sc.ScriptConversion(t.Context(), "s", "n")
		} else {
			f.On(transformMatch, rowsOf(transformTypes, tc.transform))
			got, err = sc.ScriptTransform(t.Context(), 23, "n")
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, got, tc.want)
		}
	}
}
