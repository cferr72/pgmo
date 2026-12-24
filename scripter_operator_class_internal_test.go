package pgmo

import (
	"slices"
	"strings"
	"testing"
)

var (
	testFamily = &OperatorFamily{OID: 50000, Schema: "s", Name: "F f", Method: "btree", Owner: "own", Comment: "it's",
		Classes: []ObjectName{{"s", "c"}, {"x", "D"}},
		Operators: []FamilyOperator{{OID: 50010, Strategy: 1, Operator: ObjectName{"s", "<<<"}, Left: "integer", Right: "s.r"},
			{OID: 50011, Strategy: 15, Operator: ObjectName{"pg_catalog", "<->"}, Left: "point", Right: "point", OrderBy: ObjectName{"pg_catalog", "float_ops"}}},
		Functions: []FamilyFunction{{OID: 50012, Support: 4, Left: "integer", Right: "integer", Function: ObjectName{"pg_catalog", "btequalimage"}, FunctionArguments: []string{"oid"}}}}
	testClass = &OperatorClass{OID: 50001, Schema: "s", Name: "c", Method: "btree", Owner: "own", Comment: "cc", Family: ObjectName{"s", "F f"},
		Input: "integer", Default: true, Storage: "bigint",
		Operators: []FamilyOperator{{OID: 50020, Strategy: 1, Operator: ObjectName{"pg_catalog", "<"}, Left: "integer", Right: "integer"}},
		Functions: []FamilyFunction{{OID: 50021, Support: 1, Left: "integer", Right: "integer", Function: ObjectName{"s", "cmp"}, FunctionArguments: []string{"integer", "integer"}}}}
)

const testMembers = " ADD\n    OPERATOR 1 s.<<< (integer, s.r),\n    OPERATOR 15 pg_catalog.<-> (point, point) FOR ORDER BY pg_catalog.float_ops,\n" +
	"    FUNCTION 4 (integer, integer) pg_catalog.btequalimage(oid);\n"

// A family is created, given its loose members, owner and comment; a class in
// its family with the members it owns, or a STORAGE saying nothing for none.
func TestOperatorClassAndFamilyScripts(t *testing.T) {
	bare := &OperatorClass{Schema: "s", Name: "b", Method: "hash", Family: ObjectName{"pg_catalog", "integer_ops"}, Input: "integer"}
	member := *testClass
	member.Extension = "ext"
	memberFamily := *testFamily
	memberFamily.Extension = "ext"
	all := DefaultScriptOptions()
	unqualified := ScriptOptions{}
	with := func(v ScriptVerb) ScriptOptions { return ScriptOptions{Verb: v, SchemaQualify: true, IfExists: true} }
	for name, tc := range map[string]struct {
		opts   ScriptOptions
		family *OperatorFamily
		class  *OperatorClass
		want   string
	}{
		"family": {all, testFamily, nil, "CREATE OPERATOR FAMILY s.\"F f\" USING btree;\n\nALTER OPERATOR FAMILY s.\"F f\" USING btree" + testMembers +
			"\nALTER OPERATOR FAMILY s.\"F f\" USING btree OWNER TO own;\n\nCOMMENT ON OPERATOR FAMILY s.\"F f\" USING btree IS 'it''s';\n"},
		"empty family": {unqualified, &OperatorFamily{Schema: "s", Name: "e", Method: "My m"}, nil, "CREATE OPERATOR FAMILY e USING \"My m\";\n"},
		"class": {all, nil, testClass, "CREATE OPERATOR CLASS s.c\n    DEFAULT FOR TYPE integer USING btree FAMILY s.\"F f\" AS\n    STORAGE bigint,\n" +
			"    OPERATOR 1 pg_catalog.< (integer, integer),\n    FUNCTION 1 (integer, integer) s.cmp(integer, integer);\n" +
			"\nALTER OPERATOR CLASS s.c USING btree OWNER TO own;\n\nCOMMENT ON OPERATOR CLASS s.c USING btree IS 'cc';\n"},
		"class of nothing, bare": {unqualified, nil, bare, "CREATE OPERATOR CLASS b\n    FOR TYPE integer USING hash FAMILY pg_catalog.integer_ops AS\n    STORAGE integer;\n"},
		"drop class":             {with(ScriptDrop), nil, testClass, "DROP OPERATOR CLASS IF EXISTS s.c USING btree;\n"},
		"drop family": {with(ScriptDrop), testFamily, nil, "-- WARNING: DROP OPERATOR FAMILY s.\"F f\" USING btree drops its operator classes too: s.c, x.\"D\"\n" +
			"\nDROP OPERATOR FAMILY IF EXISTS s.\"F f\" USING btree;\n"},
		"member class":  {all, nil, &member, "-- operator class s.c USING btree is a member of extension ext: CREATE EXTENSION creates it and DROP EXTENSION drops it\n"},
		"member family": {all, &memberFamily, nil, "-- operator family s.\"F f\" USING btree is a member of extension ext: CREATE EXTENSION creates it and DROP EXTENSION drops it\n"},
	} {
		sc := NewScripter(&Database{Name: "d"}, tc.opts)
		var got string
		var err error
		if tc.family != nil {
			got, err = sc.operatorFamilyScript(tc.family, true)
		} else {
			got, err = sc.operatorClassScript(tc.class)
		}
		if err != nil || got != tc.want {
			t.Errorf("%s: %v\n%s\nwant\n%s", name, err, got, tc.want)
		}
	}
	got, err := NewScripter(&Database{Name: "d"}, with(ScriptDropAndCreate)).operatorFamilyScript(testFamily, true)
	if err != nil || !strings.HasPrefix(got, "-- WARNING: DROP OPERATOR FAMILY s.\"F f\" USING btree drops its operator classes too, and this script does not create them again: s.c, x.\"D\"\n") {
		t.Errorf("drop and create: %v\n%s", err, got)
	}
}

// A member that may be an extension's is added in a block of its own.
func TestAddedMemberStatements(t *testing.T) {
	lt := FamilyOperator{Strategy: 1, Operator: ObjectName{"pg_catalog", "<"}, Left: "integer", Right: "bigint"}
	got := addedMemberStatements("s.f USING gist", &OperatorFamily{Operators: testFamily.Operators[:1]},
		&OperatorFamily{Operators: []FamilyOperator{lt}, Functions: testFamily.Functions})
	want := []string{"ALTER OPERATOR FAMILY s.f USING gist ADD\n    OPERATOR 1 s.<<< (integer, s.r)",
		"DO $$BEGIN\nALTER OPERATOR FAMILY s.f USING gist ADD\n    OPERATOR 1 pg_catalog.< (integer, bigint);\nEXCEPTION WHEN duplicate_object THEN NULL;\nEND$$",
		"DO $$BEGIN\nALTER OPERATOR FAMILY s.f USING gist ADD\n    FUNCTION 4 (integer, integer) pg_catalog.btequalimage(oid);\nEXCEPTION WHEN duplicate_object THEN NULL;\nEND$$"}
	if !slices.Equal(got, want) {
		t.Errorf("%q\nwant\n%q", got, want)
	}
}

// A family waits for its loose members' operators; a class for its own
// members' and its family. A loose member over a range type of one of the
// family's classes is added after it, and what needs the family follows that.
func TestOperatorFamilyLoop(t *testing.T) {
	build := func(loop bool) *dbScript {
		b := fakeScript()
		b.addOperatorFamily(testFamily)
		class := b.put(testClass.Address(), item(ScriptedOperatorClass, rankOperatorClass, "s", "c", "c", "class", statements("C")))
		b.memberParts(testClass.Address(), testClass.Operators, testClass.Functions)
		b.put(addr("pg_operator", 50030), item(ScriptedOperator, rankOperator, "s", "<<<", "<<<", "operator", statements("O")))
		b.put(addr("pg_type", 50031), item(ScriptedType, rankType, "s", "r", "r", "range", statements("R")))
		b.put(addr("pg_proc", 50032), item(ScriptedFunction, rankFunction, "s", "cmp", "cmp", "function", statements("F")))
		// Ranked first, and needing the family alone.
		b.put(addr("pg_ts_dict", 50033), item(ScriptedSchema, rankSchema, "", "n", "n", "needs family", statements("N")))
		edges := []orderEdgeRow{
			{addr("pg_amop", 50010), addr("pg_opfamily", 50000), "a"},
			{addr("pg_amop", 50010), addr("pg_operator", 50030), "a"},
			{addr("pg_amop", 50020), addr("pg_opclass", 50001), "i"},
			{addr("pg_amproc", 50021), addr("pg_opclass", 50001), "i"},
			{addr("pg_amproc", 50021), addr("pg_proc", 50032), "n"},
			{addr("pg_opclass", 50001), addr("pg_opfamily", 50000), "a"},
			{addr("pg_operator", 50030), addr("pg_type", 50031), "n"},
			{addr("pg_ts_dict", 50033), addr("pg_opfamily", 50000), "n"},
		}
		if loop {
			edges = append(edges, orderEdgeRow{addr("pg_type", 50031), addr("pg_opclass", 50001), "n"})
		}
		b.fold(edges, nil)
		if err := b.link(edges); err != nil {
			t.Fatal(err)
		}
		if b.g.needs[class][b.byAddr[addr("pg_proc", 50032)]] == nil {
			t.Error("the class does not need its support function")
		}
		return b
	}
	const family = `operator family s."F f" USING btree`
	for _, tc := range []struct {
		loop bool
		want []string
	}{
		{false, []string{"range", "function", "operator", family, "needs family", "class"}},
		{true, []string{"function", family, "class", "range", "operator", "members of " + family, "needs family"}},
	} {
		b := build(tc.loop)
		order, warnings := b.g.sort(b.detach)
		if got := labels(b.g, order); !slices.Equal(got, tc.want) || len(warnings) != 0 {
			t.Errorf("loop %v: order\n%q\nwant\n%q\nwarnings %q", tc.loop, got, tc.want, warnings)
		}
		var sql string
		for _, i := range order {
			if it := b.g.items[i]; strings.HasSuffix(it.obj.Label, family) {
				s, err := it.gen()
				if err != nil {
					t.Fatal(err)
				}
				if it.obj.Kind == ScriptedOperatorFamily && strings.Contains(s, " ADD") == tc.loop {
					t.Errorf("loop %v: the family's own script\n%s", tc.loop, s)
				}
				sql += s
			}
		}
		if strings.Count(sql, "ALTER OPERATOR FAMILY s.\"F f\" USING btree"+testMembers) != 1 {
			t.Errorf("loop %v: the members are not added once\n%s", tc.loop, sql)
		}
	}
}
