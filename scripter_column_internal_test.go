package pgmo

import (
	"math"
	"slices"
	"testing"
)

// Only the options that are not the column type's own defaults are written.
func TestIdentityOptions(t *testing.T) {
	for _, tc := range []struct {
		q    IdentitySequence
		want []string
	}{
		{IdentitySequence{DataType: "integer", Start: 1, Increment: 1, MinValue: 1, MaxValue: math.MaxInt32, Cache: 1}, nil},
		{IdentitySequence{DataType: "bigint", Start: 1, Increment: 1, MinValue: 1, MaxValue: math.MaxInt64, Cache: 1}, nil},
		{IdentitySequence{DataType: "smallint", Start: -1, Increment: -1, MinValue: math.MinInt16, MaxValue: -1, Cache: 1}, []string{"INCREMENT BY -1"}},
		{IdentitySequence{DataType: "integer", Start: -3, Increment: 1, MinValue: -3, MaxValue: math.MaxInt32, Cache: 1}, []string{"MINVALUE -3"}},
		{IdentitySequence{DataType: "bigint", Start: 10, Increment: 5, MinValue: 5, MaxValue: 500, Cache: 7, Cycle: true},
			[]string{"INCREMENT BY 5", "MINVALUE 5", "MAXVALUE 500", "START WITH 10", "CACHE 7", "CYCLE"}},
	} {
		if got, err := identityOptions(&tc.q).options(); err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%+v: %q, %v; want %q", tc.q, got, err, tc.want)
		}
	}
}

func TestColumnNotNull(t *testing.T) {
	c := &Column{Name: "a", NotNull: true}
	nn := func(name string, local, validated, noInherit bool) []*Constraint {
		return []*Constraint{{Name: "other", Kind: ConstraintNotNull, Columns: []string{"b"}, IsLocal: true, Validated: true},
			{Name: "ck", Kind: ConstraintCheck, Columns: []string{"a"}, IsLocal: true, Validated: true},
			{Name: name, Kind: ConstraintNotNull, Columns: []string{"a"}, IsLocal: local, Validated: validated, NoInherit: noInherit}}
	}
	for what, tc := range map[string]struct {
		c    *Column
		cons []*Constraint
		want notNull
	}{
		"nullable":               {&Column{Name: "a"}, nil, notNull{}},
		"before 18":              {c, nil, notNull{write: true}},
		"before 18, inherited":   {&Column{Name: "a", NotNull: true, Inherited: &InheritedColumn{NotNull: true}}, nil, notNull{}},
		"before 18, beyond":      {&Column{Name: "a", NotNull: true, Inherited: &InheritedColumn{}}, nil, notNull{write: true}},
		"the server's name":      {c, nn("t_a_not_null", true, true, false), notNull{write: true}},
		"a name":                 {c, nn("n", true, true, true), notNull{write: true, name: "n", noInherit: true}},
		"inherited":              {c, nn("n", false, true, false), notNull{}},
		"not valid: added after": {c, nn("n", true, false, false), notNull{}},
	} {
		if got := columnNotNull(tc.c, tc.cons, "t"); got != tc.want {
			t.Errorf("%s: %+v, want %+v", what, got, tc.want)
		}
	}
}

// A partition's CREATE writes what its parent's column does not give it; an
// inheritance child's own columns are written in full, the rest altered.
func TestInheritedColumns(t *testing.T) {
	par := func(def string, notNull bool) *InheritedColumn {
		return &InheritedColumn{Default: def, NotNull: notNull}
	}
	columns := []*Column{
		{Name: "same", Type: "integer", Default: "1", NotNull: true, Inherited: par("1", true)},
		{Name: "O n", Type: "integer", Default: "7", NotNull: true, Inherited: par("1", false)},
		{Name: "gone", Type: "integer", Inherited: par("1", false)},
		{Name: "gen", Type: "integer", Generated: GeneratedStored, GenerationExpression: "1", Inherited: &InheritedColumn{GenerationExpression: "1"}},
	}
	elems, err := columnElements(columns, nil, "t", true, 150000)
	if want := []string{`"O n" NOT NULL DEFAULT 7`}; err != nil || !slices.Equal(elems, want) {
		t.Errorf("partition: %q, %v; want %q", elems, err, want)
	}
	if got, want := inheritedColumnStatements("A", columns, nil, "t", true), []string{"A ALTER COLUMN gone DROP DEFAULT"}; !slices.Equal(got, want) {
		t.Errorf("partition: %q, want %q", got, want)
	}
	generated := []*Column{
		{Name: "same", Generated: GeneratedStored, GenerationExpression: "(a * 2)", Inherited: &InheritedColumn{GenerationExpression: "(a * 2)"}},
		{Name: "G s", Generated: GeneratedStored, GenerationExpression: "(a * 3)", NotNull: true, Inherited: &InheritedColumn{GenerationExpression: "(a * 2)"}},
		{Name: "v", Generated: GeneratedVirtual, GenerationExpression: "(a * 3)", Inherited: &InheritedColumn{GenerationExpression: "(a * 2)"}},
	}
	elems, err = columnElements(generated, nil, "t", true, 180000)
	if want := []string{`"G s" NOT NULL GENERATED ALWAYS AS ((a * 3)) STORED`, "v GENERATED ALWAYS AS ((a * 3)) VIRTUAL"}; err != nil || !slices.Equal(elems, want) {
		t.Errorf("partition, generated: %q, %v; want %q", elems, err, want)
	}
	columns = append(columns, &Column{Name: "own", Type: "text", IsLocal: true})
	elems, err = columnElements(columns, nil, "t", false, 150000)
	if want := []string{"own text"}; err != nil || !slices.Equal(elems, want) {
		t.Errorf("child: %q, %v; want %q", elems, err, want)
	}
	want := []string{`A ALTER COLUMN "O n" SET DEFAULT 7`, `A ALTER COLUMN "O n" SET NOT NULL`, "A ALTER COLUMN gone DROP DEFAULT"}
	if got := inheritedColumnStatements("A", columns, nil, "t", false); !slices.Equal(got, want) {
		t.Errorf("child: %q, want %q", got, want)
	}
	named := []*Constraint{{Name: "N", Kind: ConstraintNotNull, Columns: []string{"O n"}, IsLocal: true, Validated: true, NoInherit: true}}
	want[1] = `A ADD CONSTRAINT "N" NOT NULL "O n" NO INHERIT`
	if got := inheritedColumnStatements("A", columns, named, "t", false); !slices.Equal(got, want) {
		t.Errorf("child, named: %q, want %q", got, want)
	}
}

// Storage and compression are held against the parent's column, or the
// type; an option PostgreSQL does not define is left out.
func TestColumnSettings(t *testing.T) {
	columns := []*Column{
		{Name: "plain", Storage: StorageExtended, DefaultStorage: StorageExtended, StatisticsTarget: -1,
			Options: []ParameterSetting{{"pg_attver", "1"}}},
		{Name: "All", Storage: StorageExternal, DefaultStorage: StorageExtended, Compression: CompressionLZ4, StatisticsTarget: 0,
			Options: []ParameterSetting{{"pg_attver", "1"}, {"n_distinct", "5"}, {"n_distinct_inherited", "-0.5"}}},
		{Name: "same", Storage: StorageExternal, DefaultStorage: StorageExtended, Compression: CompressionLZ4, StatisticsTarget: -1,
			Inherited: &InheritedColumn{Storage: StorageExternal, Compression: CompressionLZ4}},
		{Name: "back", Storage: StorageExtended, DefaultStorage: StorageExtended, StatisticsTarget: -1,
			Inherited: &InheritedColumn{Storage: StorageExternal, Compression: CompressionLZ4}},
	}
	want := []string{
		`A ALTER COLUMN "All" SET STATISTICS 0`, `A ALTER COLUMN "All" SET STORAGE EXTERNAL`, `A ALTER COLUMN "All" SET COMPRESSION lz4`,
		`A ALTER COLUMN "All" SET (n_distinct = '5', n_distinct_inherited = '-0.5')`,
		"A ALTER COLUMN back SET STORAGE EXTENDED", "A ALTER COLUMN back SET COMPRESSION DEFAULT",
	}
	if got := columnSettings("A", columns, false); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	want = slices.Delete(slices.Delete(want, 5, 6), 2, 3)
	if got := columnSettings("A", columns, true); !slices.Equal(got, want) {
		t.Errorf("foreign: got  %q\nwant %q", got, want)
	}
}

// The catalogs' NOTHING is their default; a NOT NULL constraint not validated
// is added after the CREATE, reaching inheritance children as a CHECK does.
func TestTableTailReplicaIdentityAndNotValid(t *testing.T) {
	sc := NewScripter((&Server{}).DatabaseRef("d"), ScriptOptions{})
	nv := &Constraint{Name: "nv", Kind: ConstraintNotNull, Columns: []string{"a"}, IsLocal: true, Definition: "NOT NULL a NOT VALID"}
	for _, tc := range []struct {
		schema   string
		identity ReplicaIdentity
		want     []string
	}{
		{"s", ReplicaIdentityFull, []string{"ALTER TABLE x ADD CONSTRAINT nv NOT NULL a NOT VALID", "ALTER TABLE ONLY x REPLICA IDENTITY FULL"}},
		{"s", ReplicaIdentityNothing, []string{"ALTER TABLE x ADD CONSTRAINT nv NOT NULL a NOT VALID", "ALTER TABLE ONLY x REPLICA IDENTITY NOTHING"}},
		{"s", ReplicaIdentityIndex, []string{"ALTER TABLE x ADD CONSTRAINT nv NOT NULL a NOT VALID"}},
		{"pg_catalog", ReplicaIdentityNothing, []string{"ALTER TABLE x ADD CONSTRAINT nv NOT NULL a NOT VALID"}},
	} {
		p := &tableParts{table: &Table{Schema: tc.schema, Name: "x", Kind: RelationTable, ReplicaIdentity: tc.identity}, constraints: []*Constraint{nv}}
		got := slices.DeleteFunc(sc.tableTail(p, "x"), func(s string) bool { return s == "" })
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s %s: %q, want %q", tc.schema, tc.identity, got, tc.want)
		}
	}
}
