package pgmo

import (
	"slices"
	"testing"
)

// The templates leave out the columns a row cannot be given a value for —
// generated ones and GENERATED ALWAYS identities — but keep a BY DEFAULT
// identity; SELECT names every column, quoted only when it needs it.
func TestDMLTemplates(t *testing.T) {
	cols := []*Column{
		{Name: "id", Type: "integer", Identity: IdentityAlways},
		{Name: "n", Type: "bigint", Identity: IdentityByDefault},
		{Name: "Odd Name", Type: "numeric(18,2)"},
		{Name: "g", Type: "integer", Generated: GeneratedStored},
	}
	if got, want := buildSelectScript("app.t", cols), "SELECT id\n     , n\n     , \"Odd Name\"\n     , g\nFROM   app.t;\n"; got != want {
		t.Errorf("select =\n%s\nwant\n%s", got, want)
	}
	if got, want := buildInsertScript("app.t", cols),
		"INSERT INTO app.t\n           (n\n          , \"Odd Name\")\nVALUES     (<n, bigint,>\n          , <Odd Name, numeric(18,2),>);\n"; got != want {
		t.Errorf("insert =\n%s\nwant\n%s", got, want)
	}
	if got, want := buildUpdateScript("app.t", cols),
		"UPDATE app.t\nSET    n = <n, bigint,>\n     , \"Odd Name\" = <Odd Name, numeric(18,2),>\nWHERE  <Search Conditions,,>;\n"; got != want {
		t.Errorf("update =\n%s\nwant\n%s", got, want)
	}
	none := cols[:1]
	if got, want := buildInsertScript("app.t", none), "INSERT INTO app.t\nDEFAULT VALUES;\n"; got != want {
		t.Errorf("insert, nothing writable = %q, want %q", got, want)
	}
	if got, want := buildUpdateScript("app.t", none), "-- app.t has no updatable columns.\n"; got != want {
		t.Errorf("update, nothing writable = %q, want %q", got, want)
	}
	if got, want := buildSelectScript("app.t", nil), "SELECT *\nFROM   app.t;\n"; got != want {
		t.Errorf("select, no columns = %q, want %q", got, want)
	}
}

// A call names each input, $n for an unnamed one, VARIADIC before a variadic
// array; a procedure's OUT arguments are NULL, a function's are left out.
func TestCallArguments(t *testing.T) {
	args := []RoutineArgument{
		{Mode: ArgumentIn, Name: "a", Type: "integer"},
		{Mode: ArgumentIn, Type: "text"},
		{Mode: ArgumentOut, Name: "o", Type: "integer"},
		{Mode: ArgumentInOut, Name: "io", Type: "app.mood"},
		{Mode: ArgumentVariadic, Name: "v", Type: "text[]"},
	}
	if got, want := callArguments(args, true),
		[]string{"<a, integer,>", "<$2, text,>", "NULL", "<io, app.mood,>", "VARIADIC <v, text[],>"}; !slices.Equal(got, want) {
		t.Errorf("procedure = %q, want %q", got, want)
	}
	if got, want := callArguments(args, false),
		[]string{"<a, integer,>", "<$2, text,>", "<io, app.mood,>", "VARIADIC <v, text[],>"}; !slices.Equal(got, want) {
		t.Errorf("function = %q, want %q", got, want)
	}
}

// A function returning one value is selected; one returning rows or OUT
// arguments is selected from; a bare record needs a column definition list;
// a window function an OVER clause.
func TestFunctionCallTemplate(t *testing.T) {
	in := RoutineArgument{Mode: ArgumentIn, Name: "a", Type: "integer"}
	for _, c := range []struct {
		name string
		f    Function
		want string
	}{
		{"scalar", Function{RoutineIdentity: RoutineIdentity{Name: "f", Kind: RoutineFunction}, Arguments: []RoutineArgument{in}, ReturnType: "integer"},
			"SELECT app.f(<a, integer,>);\n"},
		{"setof", Function{RoutineIdentity: RoutineIdentity{Name: "f", Kind: RoutineFunction}, ReturnType: "integer", ReturnsSet: true},
			"SELECT *\nFROM   app.f();\n"},
		{"out", Function{RoutineIdentity: RoutineIdentity{Name: "f", Kind: RoutineFunction}, ReturnType: "record",
			Arguments: []RoutineArgument{in, {Mode: ArgumentOut, Name: "o", Type: "text"}}},
			"SELECT *\nFROM   app.f(<a, integer,>);\n"},
		{"inout", Function{RoutineIdentity: RoutineIdentity{Name: "f", Kind: RoutineFunction}, ReturnType: "integer",
			Arguments: []RoutineArgument{{Mode: ArgumentInOut, Name: "a", Type: "integer"}}},
			"SELECT app.f(<a, integer,>);\n"},
		{"inout, a record", Function{RoutineIdentity: RoutineIdentity{Name: "f", Kind: RoutineFunction}, ReturnType: "record",
			Arguments: []RoutineArgument{{Mode: ArgumentInOut, Name: "a", Type: "integer"}, {Mode: ArgumentInOut, Name: "b", Type: "text"}}},
			"SELECT *\nFROM   app.f(<a, integer,>, <b, text,>);\n"},
		{"table", Function{RoutineIdentity: RoutineIdentity{Name: "f", Kind: RoutineFunction}, ReturnType: "record", ReturnsSet: true,
			Arguments: []RoutineArgument{{Mode: ArgumentTable, Name: "o", Type: "text"}}},
			"SELECT *\nFROM   app.f();\n"},
		{"bare record", Function{RoutineIdentity: RoutineIdentity{Name: "F", Kind: RoutineFunction}, ReturnType: "record", ReturnsSet: true},
			"SELECT *\nFROM   app.f() AS \"F\"(<Column Definitions,,>);\n"},
		{"window", Function{RoutineIdentity: RoutineIdentity{Name: "f", Kind: RoutineWindow}, Arguments: []RoutineArgument{in}, ReturnType: "integer"},
			"SELECT app.f(<a, integer,>) OVER (<Window Definition,,>)\nFROM   <Table Name,,>;\n"},
	} {
		if got := buildFunctionCallScript("app.f", &c.f); got != c.want {
			t.Errorf("%s =\n%s\nwant\n%s", c.name, got, c.want)
		}
	}
}
