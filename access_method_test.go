package pgmo_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

const accessMethodMatch = "FROM pg_catalog.pg_am am\n"

var (
	accessMethodTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextArrayOID, pgtype.TextOID}
	rowAccessMethod1  = []any{uint32(403), "btree", true, "x", "i", []string{"pg_catalog", "bthandler"}, "b-tree"}
	rowAccessMethod2  = []any{uint32(70001), "My am", false, "", "t", []string{"app", "h"}, "it's"}
	wantAccessMethods = []pgmo.AccessMethod{
		{Origin: pgmo.Origin{IsSystem: true, Extension: "x"}, OID: 403, Name: "btree", Kind: pgmo.AccessMethodIndex,
			Handler: pgmo.ObjectName{Schema: "pg_catalog", Name: "bthandler"}, Comment: "b-tree"},
		{OID: 70001, Name: "My am", Kind: pgmo.AccessMethodTable, Handler: pgmo.ObjectName{Schema: "app", Name: "h"}, Comment: "it's"},
	}
)

// The listing and the by-name read fill every field, the filter and the name
// are in the query, and a missing method is told from a failed read.
func TestAccessMethods(t *testing.T) {
	no := false
	f := pgmotest.New(t)
	other := f.Database("appdb")
	other.On(accessMethodMatch, rowsOf(accessMethodTypes, rowAccessMethod1, rowAccessMethod2))
	d := f.Server().DatabaseRef("appdb")
	as, err := d.AccessMethods(t.Context(), pgmo.ObjectFilter{Name: []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: "a"}}, System: &no, ExtensionMember: &no})
	if err != nil || len(as) != 2 {
		t.Fatalf("%d, %v", len(as), err)
	}
	for i, a := range as {
		if a.Database() != d {
			t.Errorf("[%d].Database() = %v", i, a.Database())
		}
		a.SetDatabase(nil)
		if !reflect.DeepEqual(*a, wantAccessMethods[i]) {
			t.Errorf("[%d] = %+v, want %+v", i, *a, wantAccessMethods[i])
		}
	}
	q := lastQuery(other).Text
	for _, w := range []string{"am.amname = $1::pg_catalog.text", "AND NOT am.oid < 16384 AND NOT EXISTS", "d.objid = am.oid", "\nORDER BY am.amname"} {
		if !strings.Contains(q, w) {
			t.Errorf("no %q in\n%s", w, q)
		}
	}
	if n := reflect.TypeFor[pgmo.AccessMethod]().NumField(); n != 7 {
		t.Errorf("%d fields; this test checks 7 — add the new one", n)
	}
	if _, err := d.AccessMethodByName(t.Context(), "btree"); err != nil || lastQuery(other).Arg(0) != "btree" {
		t.Errorf("by name: %v", err)
	}

	f = pgmotest.New(t)
	f.On(accessMethodMatch, rowsOf(accessMethodTypes))
	if _, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).AccessMethodByName(t.Context(), "x"); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	f = pgmotest.New(t)
	f.On(accessMethodMatch, pgmotest.Fail(&pgconn.PgError{Code: "57014", Message: "canceled"}))
	if _, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).AccessMethodByName(t.Context(), "x"); err == nil || errors.Is(err, pgmo.ErrNotFound) ||
		!strings.HasPrefix(err.Error(), "pgmo: read access method x of database ") {
		t.Errorf("server error: %v", err)
	}
}

// CREATE ACCESS METHOD, its comment; DROP; an extension's member and a type
// pgmo does not know.
func TestScriptAccessMethod(t *testing.T) {
	for name, tc := range map[string]struct {
		row  []any
		verb pgmo.ScriptVerb
		want string
	}{
		"create": {rowAccessMethod2, pgmo.ScriptCreate, "CREATE ACCESS METHOD \"My am\" TYPE TABLE HANDLER app.h;\n\nCOMMENT ON ACCESS METHOD \"My am\" IS 'it''s';\n"},
		"drop":   {rowAccessMethod2, pgmo.ScriptDrop, "DROP ACCESS METHOD \"My am\";\n"},
		"member": {rowAccessMethod1, pgmo.ScriptCreate, "-- access method btree is a member of extension x: CREATE EXTENSION creates it and DROP EXTENSION drops it\n"},
		"other":  {[]any{uint32(70001), "z", false, "", "z", []string{"app", "h"}, ""}, pgmo.ScriptCreate, ""},
	} {
		f := pgmotest.New(t)
		f.On(accessMethodMatch, rowsOf(accessMethodTypes, tc.row))
		o := pgmo.DefaultScriptOptions()
		o.Verb = tc.verb
		got, err := pgmo.NewScripter(f.Server().DatabaseRef(pgmotest.DefaultDatabase), o).ScriptAccessMethod(t.Context(), "n")
		if got != tc.want || (tc.want == "") != errors.Is(err, pgmo.ErrUnsupported) {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, got, tc.want)
		}
	}
}
