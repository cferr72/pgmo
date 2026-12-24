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

// The column types of the four reads, in SELECT order, as the server sends
// them.
var (
	operatorFamilyTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID,
		pgtype.BoolOID, pgtype.TextOID, pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextOID}
	operatorClassTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID,
		pgtype.BoolOID, pgtype.TextOID, pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.OIDOID, pgtype.TextOID, pgtype.BoolOID,
		pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID}
	memberOwnerTypes    = []uint32{pgtype.OIDOID, pgtype.OIDOID, pgtype.BoolOID, pgtype.BoolOID}
	familyOperatorTypes = append(memberOwnerTypes[:4:4], pgtype.OIDOID, pgtype.Int4OID, pgtype.TextArrayOID,
		pgtype.OIDOID, pgtype.TextOID, pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID)
	familyFunctionTypes = append(memberOwnerTypes[:4:4], pgtype.OIDOID, pgtype.Int4OID, pgtype.TextArrayOID, pgtype.TextArrayOID,
		pgtype.OIDOID, pgtype.TextOID, pgtype.OIDOID, pgtype.TextOID)
)

// The fragments telling the four reads apart in a fake.
const (
	operatorFamilyMatch = "FROM pg_catalog.pg_opfamily o\n"
	operatorClassMatch  = "FROM pg_catalog.pg_opclass o\n"
	familyOperatorMatch = "FROM pg_catalog.pg_amop m\n"
	familyFunctionMatch = "FROM pg_catalog.pg_amproc m\n"
)

// onMembers answers the member reads: a user class 70002 in the family 70001
// with an operator and a function of its own and one loose each, sent out of
// order; and initdb's family 423 with a member on the class's type and a
// cross-type one.
func onMembers(f *pgmotest.Fake) {
	f.On(familyOperatorMatch, rowsOf(familyOperatorTypes,
		[]any{uint32(70001), uint32(0), false, true, uint32(70013), int32(2), []string{"app", "<<<"}, uint32(23), "integer", uint32(20), "bigint", "", ""},
		[]any{uint32(70001), uint32(0), false, false, uint32(70012), int32(1), []string{"pg_catalog", "<->"}, uint32(600), "point", uint32(600), "point", "pg_catalog", "float_ops"},
		[]any{uint32(70001), uint32(70002), false, false, uint32(70011), int32(1), []string{"pg_catalog", "<"}, uint32(23), "integer", uint32(23), "integer", "", ""},
		[]any{uint32(423), uint32(0), true, false, uint32(10001), int32(1), []string{"pg_catalog", "="}, uint32(16), "boolean", uint32(16), "boolean", "", ""},
		[]any{uint32(423), uint32(0), false, false, uint32(10002), int32(1), []string{"pg_catalog", "="}, uint32(16), "boolean", uint32(23), "integer", "", ""}))
	f.On(familyFunctionMatch, rowsOf(familyFunctionTypes,
		[]any{uint32(70001), uint32(0), false, false, uint32(70022), int32(4), []string{"pg_catalog", "btequalimage"}, []string{"oid"}, uint32(23), "integer", uint32(23), "integer"},
		[]any{uint32(70001), uint32(70002), false, false, uint32(70021), int32(1), []string{"app", "My cmp"}, []string{"integer", "integer"}, uint32(23), "integer", uint32(23), "integer"}))
}

var (
	rowOperatorFamily = []any{uint32(70001), "app", "My f", "btree", "own", false, "x", []string{"app", "pg_catalog"}, []string{"c", "d"}, "fc"}
	rowOperatorClass1 = []any{uint32(70002), "app", "c", "btree", "own", false, "", uint32(70001), "app", "My f",
		uint32(23), "integer", true, uint32(603), "box", "cc"}
	rowOperatorClass2 = []any{uint32(10100), "pg_catalog", "bool_ops", "hash", "postgres", true, "", uint32(423), "pg_catalog", "bool_ops",
		uint32(16), "boolean", false, uint32(0), "", ""}

	wantLess = pgmo.FamilyOperator{OID: 70011, Strategy: 1, Operator: pgmo.ObjectName{Schema: "pg_catalog", Name: "<"},
		LeftType: 23, RightType: 23, Left: "integer", Right: "integer"}
	wantDistance = pgmo.FamilyOperator{OID: 70012, Strategy: 1, Operator: pgmo.ObjectName{Schema: "pg_catalog", Name: "<->"},
		LeftType: 600, RightType: 600, Left: "point", Right: "point", OrderBy: pgmo.ObjectName{Schema: "pg_catalog", Name: "float_ops"}}
	wantCross = pgmo.FamilyOperator{OID: 70013, Strategy: 2, Operator: pgmo.ObjectName{Schema: "app", Name: "<<<"},
		LeftType: 23, RightType: 20, Left: "integer", Right: "bigint"}
	wantFamily = pgmo.OperatorFamily{Origin: pgmo.Origin{Extension: "x"}, OID: 70001, Schema: "app", Name: "My f", Method: "btree", Owner: "own",
		Classes:   []pgmo.ObjectName{{Schema: "app", Name: "c"}, {Schema: "pg_catalog", Name: "d"}},
		Operators: []pgmo.FamilyOperator{wantDistance, wantCross},
		Functions: []pgmo.FamilyFunction{{OID: 70022, Support: 4, LeftType: 23, RightType: 23, Left: "integer", Right: "integer",
			Function: pgmo.ObjectName{Schema: "pg_catalog", Name: "btequalimage"}, FunctionArguments: []string{"oid"}}},
		Comment: "fc"}
	wantClass1 = pgmo.OperatorClass{OID: 70002, Schema: "app", Name: "c", Method: "btree", Owner: "own",
		Family: pgmo.ObjectName{Schema: "app", Name: "My f"}, InputType: 23, Input: "integer", Default: true, StorageType: 603, Storage: "box",
		Operators: []pgmo.FamilyOperator{wantLess},
		Functions: []pgmo.FamilyFunction{{OID: 70021, Support: 1, LeftType: 23, RightType: 23, Left: "integer", Right: "integer",
			Function: pgmo.ObjectName{Schema: "app", Name: "My cmp"}, FunctionArguments: []string{"integer", "integer"}}},
		Comment: "cc"}
	wantClass2 = pgmo.OperatorClass{Origin: pgmo.Origin{IsSystem: true}, OID: 10100, Schema: "pg_catalog", Name: "bool_ops", Method: "hash",
		Owner: "postgres", Family: pgmo.ObjectName{Schema: "pg_catalog", Name: "bool_ops"}, InputType: 16, Input: "boolean",
		Operators: []pgmo.FamilyOperator{{OID: 10001, Strategy: 1, Operator: pgmo.ObjectName{Schema: "pg_catalog", Name: "="},
			LeftType: 16, RightType: 16, Left: "boolean", Right: "boolean"}}}
)

// The listings fill every field, give each member to the class owning it or,
// loose, to the family, push the filter into the query and read the members
// by family.
func TestOperatorClassesAndFamilies(t *testing.T) {
	yes := true
	f := pgmotest.New(t)
	other := f.Database("appdb")
	onMembers(other)
	other.On(operatorFamilyMatch, rowsOf(operatorFamilyTypes, rowOperatorFamily))
	other.On(operatorClassMatch, rowsOf(operatorClassTypes, rowOperatorClass1, rowOperatorClass2))
	d := f.Server().DatabaseRef("appdb")
	filter := pgmo.ObjectFilter{Name: []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: "c"}}, System: &yes, ExtensionMember: &yes}

	fams, err := d.OperatorFamilies(t.Context(), filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(fams) != 1 || fams[0].Database() != d {
		t.Fatalf("%d families", len(fams))
	}
	g := *fams[0]
	g.SetDatabase(nil)
	if !reflect.DeepEqual(g, wantFamily) {
		t.Errorf("family =\n%+v\nwant\n%+v", g, wantFamily)
	}
	if g.Signature() != `app."My f" USING btree` || wantDistance.Signature() != "pg_catalog.<-> (point, point)" ||
		wantClass1.Functions[0].FunctionSignature() != `app."My cmp"(integer, integer)` {
		t.Errorf("signatures %s, %s, %s", g.Signature(), wantDistance.Signature(), wantClass1.Functions[0].FunctionSignature())
	}

	classes, err := d.OperatorClasses(t.Context(), filter)
	if err != nil {
		t.Fatal(err)
	}
	if len(classes) != 2 {
		t.Fatalf("%d classes", len(classes))
	}
	for i, want := range []pgmo.OperatorClass{wantClass1, wantClass2} {
		if classes[i].Database() != d {
			t.Errorf("[%d].Database() = %v", i, classes[i].Database())
		}
		g := *classes[i]
		g.SetDatabase(nil)
		if !reflect.DeepEqual(g, want) {
			t.Errorf("class %d =\n%+v\nwant\n%+v", i, g, want)
		}
	}
	for _, n := range []struct{ got, want int }{
		{reflect.TypeFor[pgmo.OperatorFamily]().NumField(), 11}, {reflect.TypeFor[pgmo.OperatorClass]().NumField(), 16},
		{reflect.TypeFor[pgmo.FamilyOperator]().NumField(), 8}, {reflect.TypeFor[pgmo.FamilyFunction]().NumField(), 8},
	} {
		if n.got != n.want {
			t.Errorf("%d fields; this test checks %d — add the new one", n.got, n.want)
		}
	}

	var listings, members int
	for _, q := range other.Queries() {
		switch {
		case strings.Contains(q.Text, operatorFamilyMatch), strings.Contains(q.Text, operatorClassMatch):
			listings++
			for _, w := range []string{"name = $1::pg_catalog.text", "pg_catalog.starts_with(n.nspname, 'pg_')", "d.objid = o.oid", ", am.amname"} {
				if !strings.Contains(q.Text, w) {
					t.Errorf("no %q in\n%s", w, q.Text)
				}
			}
		case strings.Contains(q.Text, "family = ANY ($1::pg_catalog.oid[])"):
			members++
			if got, ok := q.Arg(0).([]pgmo.OID); !ok || got[0] != 70001 {
				t.Errorf("members of %v", q.Arg(0))
			}
		}
	}
	if listings != 2 || members != 4 {
		t.Errorf("%d listings, %d member reads, want 2 and 4", listings, members)
	}
}

// The by-name reads bind the schema, name and access method, and tell a
// missing object from a failed read; the Refs read nothing.
func TestOperatorClassAndFamilyByName(t *testing.T) {
	f := pgmotest.New(t)
	onMembers(f)
	f.On(operatorFamilyMatch, rowsOf(operatorFamilyTypes, rowOperatorFamily))
	f.On(operatorClassMatch, rowsOf(operatorClassTypes, rowOperatorClass1))
	d := f.Server().DatabaseRef(pgmotest.DefaultDatabase)
	fam, err := d.OperatorFamilyByName(t.Context(), "app", "My f", "btree")
	if err != nil {
		t.Fatal(err)
	}
	class, err := d.OperatorClassByName(t.Context(), "app", "c", "btree")
	if err != nil {
		t.Fatal(err)
	}
	fam.SetDatabase(nil)
	class.SetDatabase(nil)
	if !reflect.DeepEqual(*fam, wantFamily) || !reflect.DeepEqual(*class, wantClass1) {
		t.Errorf("family %+v\nclass %+v", fam, class)
	}
	bound := 0
	for _, q := range f.Queries() {
		if strings.HasSuffix(q.Text, "name = $2::pg_catalog.text AND am.amname = $3::pg_catalog.text") && q.Arg(0) == "app" && q.Arg(2) == "btree" {
			bound++
		}
	}
	if bound != 2 {
		t.Errorf("%d reads bound to the names, want 2", bound)
	}

	reads := func(d *pgmo.Database) map[string]func(schema string) error {
		return map[string]func(string) error{
			"operator family": func(s string) error { _, err := d.OperatorFamilyByName(t.Context(), s, "x", "gin"); return err },
			"operator class":  func(s string) error { _, err := d.OperatorClassByName(t.Context(), s, "x", "gin"); return err },
		}
	}
	n := len(f.Queries())
	for what, read := range reads(d) {
		if err := read(""); !errors.Is(err, pgmo.ErrSchemaRequired) {
			t.Errorf("%s, no schema: %v", what, err)
		}
	}
	if d.OperatorFamilyRef("app", "f", "btree").Signature() != "app.f USING btree" || d.OperatorClassRef("app", "c", "My m").Signature() != `app.c USING "My m"` ||
		d.OperatorClassRef("app", "c", "btree").Database() != d || d.OperatorFamilyRef("app", "f", "btree").Database() != d {
		t.Error("Refs")
	}
	if len(f.Queries()) != n {
		t.Error("a Ref or a refused read was sent")
	}

	f = pgmotest.New(t)
	f.On(operatorFamilyMatch, rowsOf(operatorFamilyTypes))
	f.On(operatorClassMatch, rowsOf(operatorClassTypes))
	for what, read := range reads(f.Server().DatabaseRef(pgmotest.DefaultDatabase)) {
		if err := read("app"); !errors.Is(err, pgmo.ErrNotFound) || !strings.Contains(err.Error(), what+" app.x USING gin not found") {
			t.Errorf("%s, missing: %v", what, err)
		}
	}
	f = pgmotest.New(t)
	fail := pgmotest.Fail(&pgconn.PgError{Code: "57014", Message: "canceled"})
	f.On(operatorFamilyMatch, fail)
	f.On(operatorClassMatch, fail)
	for what, read := range reads(f.Server().DatabaseRef(pgmotest.DefaultDatabase)) {
		if err := read("app"); err == nil || errors.Is(err, pgmo.ErrNotFound) || !strings.HasPrefix(err.Error(), "pgmo: read "+what+" app.x USING gin of database ") ||
			strings.Count(err.Error(), "pgmo: ") != 1 {
			t.Errorf("%s, server error: %v", what, err)
		}
	}
	// A failed member read fails the listing.
	f = pgmotest.New(t)
	f.On(operatorClassMatch, rowsOf(operatorClassTypes, rowOperatorClass1))
	f.On(familyOperatorMatch, fail)
	if _, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).OperatorClasses(t.Context(), pgmo.ObjectFilter{}); err == nil ||
		!strings.HasPrefix(err.Error(), "pgmo: read the operators of operator families of database ") {
		t.Errorf("failed member read: %v", err)
	}
}
