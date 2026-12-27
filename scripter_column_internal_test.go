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
	taken := nn("t_a_not_null", true, true, false)
	taken[2].nameTaken = true
	for what, tc := range map[string]struct {
		c    *Column
		cons []*Constraint
		want notNull
	}{
		"nullable":             {&Column{Name: "a"}, nil, notNull{}},
		"before 18":            {c, nil, notNull{write: true}},
		"before 18, inherited": {&Column{Name: "a", NotNull: true, Inherited: &InheritedColumn{NotNull: true}}, nil, notNull{}},
		"before 18, beyond":    {&Column{Name: "a", NotNull: true, Inherited: &InheritedColumn{}}, nil, notNull{write: true}},
		"the server's name":    {c, nn("t_a_not_null", true, true, false), notNull{write: true}},
		"the server's, taken":  {c, taken, notNull{write: true, name: "t_a_not_null"}},
		"a name":               {c, nn("n", true, true, true), notNull{write: true, name: "n", noInherit: true}},
		"inherited":            {c, nn("n", false, true, false), notNull{}},
		"inherited alike":      {&Column{Name: "a", NotNull: true, Inherited: &InheritedColumn{NotNull: true, NotNullName: "n"}}, nn("n", false, true, false), notNull{}},
		"inherited, renamed":   {&Column{Name: "a", NotNull: true, Inherited: &InheritedColumn{NotNull: true, NotNullName: "p"}}, nn("n", false, true, false), notNull{write: true, name: "n"}},
		"validated here alone": {&Column{Name: "a", NotNull: true, Inherited: &InheritedColumn{NotNull: true, NotNullName: "n", NotNullUnvalidated: true}},
			nn("n", false, true, false), notNull{write: true, name: "n"}},
		"validated nowhere": {&Column{Name: "a", NotNull: true, Inherited: &InheritedColumn{NotNull: true, NotNullName: "n", NotNullUnvalidated: true}},
			nn("n", false, false, false), notNull{}},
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
	seq := ScriptOptions{SchemaQualify: true}.identitySequenceName(false)
	columns := []*Column{
		{Name: "same", Type: "integer", Default: "1", NotNull: true, Inherited: par("1", true)},
		{Name: "O n", Type: "integer", Default: "7", NotNull: true, Inherited: par("1", false)},
		{Name: "gone", Type: "integer", Inherited: par("1", false)},
		{Name: "gen", Type: "integer", Generated: GeneratedStored, GenerationExpression: "1", Inherited: &InheritedColumn{GenerationExpression: "1"}},
	}
	elems, err := columnElements(columns, nil, "t", true, 150000, ScriptOptions{}.identitySequenceName(false))
	if want := []string{`"O n" NOT NULL DEFAULT 7`}; err != nil || !slices.Equal(elems, want) {
		t.Errorf("partition: %q, %v; want %q", elems, err, want)
	}
	if got, want := inheritedColumnStatements("A", columns, nil, "t", true, 150000, seq), []string{"A ALTER COLUMN gone DROP DEFAULT"}; !slices.Equal(got, want) {
		t.Errorf("partition: %q, want %q", got, want)
	}
	generated := []*Column{
		{Name: "same", Generated: GeneratedStored, GenerationExpression: "(a * 2)", Inherited: &InheritedColumn{GenerationExpression: "(a * 2)"}},
		{Name: "G s", Generated: GeneratedStored, GenerationExpression: "(a * 3)", NotNull: true, Inherited: &InheritedColumn{GenerationExpression: "(a * 2)"}},
		{Name: "v", Generated: GeneratedVirtual, GenerationExpression: "(a * 3)", Inherited: &InheritedColumn{GenerationExpression: "(a * 2)"}},
	}
	elems, err = columnElements(generated, nil, "t", true, 180000, ScriptOptions{}.identitySequenceName(false))
	if want := []string{`"G s" NOT NULL GENERATED ALWAYS AS ((a * 3)) STORED`, "v GENERATED ALWAYS AS ((a * 3)) VIRTUAL"}; err != nil || !slices.Equal(elems, want) {
		t.Errorf("partition, generated: %q, %v; want %q", elems, err, want)
	}
	columns = append(columns, &Column{Name: "own", Type: "text", IsLocal: true})
	elems, err = columnElements(columns, nil, "t", false, 150000, ScriptOptions{}.identitySequenceName(false))
	if want := []string{"own text"}; err != nil || !slices.Equal(elems, want) {
		t.Errorf("child: %q, %v; want %q", elems, err, want)
	}
	want := []string{`A ALTER COLUMN "O n" SET DEFAULT 7`, `A ALTER COLUMN "O n" SET NOT NULL`, "A ALTER COLUMN gone DROP DEFAULT"}
	if got := inheritedColumnStatements("A", columns, nil, "t", false, 150000, seq); !slices.Equal(got, want) {
		t.Errorf("child: %q, want %q", got, want)
	}
	named := []*Constraint{{Name: "N", Kind: ConstraintNotNull, Columns: []string{"O n"}, IsLocal: true, Validated: true, NoInherit: true}}
	// From 18 a child's own NOT NULL is in its CREATE.
	elems, err = columnElements(columns, named, "t", false, 180000, ScriptOptions{}.identitySequenceName(false))
	if want := []string{`CONSTRAINT "N" NOT NULL "O n" NO INHERIT`, "own text"}; err != nil || !slices.Equal(elems, want) {
		t.Errorf("child, named: %q, %v; want %q", elems, err, want)
	}
	if got, want := inheritedColumnStatements("A", columns, named, "t", false, 180000, seq), []string{want[0], want[2]}; !slices.Equal(got, want) {
		t.Errorf("child, named: %q, want %q", got, want)
	}
	// A child's own column restates a parent's generation expression from 16.
	child := []*Column{{Name: "g", Type: "integer", IsLocal: true, Generated: GeneratedStored, GenerationExpression: "1", Inherited: &InheritedColumn{GenerationExpression: "1"}}}
	for num, want := range map[int]string{150000: "g integer", 160000: "g integer GENERATED ALWAYS AS (1) STORED"} {
		elems, err = columnElements(child, nil, "t", false, num, ScriptOptions{}.identitySequenceName(false))
		if err != nil || !slices.Equal(elems, []string{want}) {
			t.Errorf("child on %d: %q, %v; want %q", num, elems, err, want)
		}
	}

	// What a column has beyond its parent's that no CREATE can say.
	q := &IdentitySequence{ObjectName: ObjectName{Schema: "s", Name: "t_i_seq"}, DataType: "integer", Start: 5, Increment: 1, MinValue: 1, MaxValue: 2147483647, Cache: 1}
	named2 := *q
	named2.Name = "Q"
	columns = []*Column{
		{Name: "g", Generated: GeneratedStored, GenerationExpression: "(a * 3)", Inherited: &InheritedColumn{GenerationExpression: "(a * 2)"}},
		{Name: "i", NotNull: true, Identity: IdentityAlways, IdentitySequence: q, Inherited: par("1", false)},
		{Name: "j", NotNull: true, Identity: IdentityByDefault, IdentitySequence: &named2, Inherited: par("", true)},
		{Name: "shared", NotNull: true, Identity: IdentityAlways, Inherited: par("", true)},
		{Name: "f", FDWOptions: []ParameterSetting{{Name: "column_name", Value: "F"}}, Inherited: par("", false)},
	}
	identities := []string{
		"A ALTER COLUMN i ADD GENERATED ALWAYS AS IDENTITY (START WITH 5)",
		`A ALTER COLUMN j ADD GENERATED BY DEFAULT AS IDENTITY (SEQUENCE NAME s."Q" START WITH 5)`,
	}
	options := "A ALTER COLUMN f OPTIONS (column_name 'F')"
	want = []string{"A ALTER COLUMN i DROP DEFAULT", identities[0], identities[1], options}
	if got := inheritedColumnStatements("A", columns, nil, "t", true, 150000, seq); !slices.Equal(got, want) {
		t.Errorf("partition, own: %q, want %q", got, want)
	}
	want = []string{"A ALTER COLUMN g SET EXPRESSION AS ((a * 3))", "A ALTER COLUMN i DROP DEFAULT", "A ALTER COLUMN i SET NOT NULL",
		identities[0], identities[1], options}
	if got := inheritedColumnStatements("A", columns, nil, "t", false, 150000, seq); !slices.Equal(got, want) {
		t.Errorf("child, own: %q, want %q", got, want)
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

// The server's own name, cut to 63 bytes as the server cuts it (the long
// ones read back from pg15 and pg18); none where the cut is not certain.
func TestDefaultIdentityName(t *testing.T) {
	const long = "aaaaaaaaaabbbbbbbbbbccccccccccddddddddddeeeeeeeeee"
	for _, tc := range []struct{ table, column, want string }{
		{"t", "a", "t_a_seq"},
		{"T t", "\u00e9", "T t_\u00e9_seq"},
		{long, "short", long + "_short_seq"},
		{long, "xxxxxxxxxxyyyyyyyyyyzzzzzzzzzzwwwwwwwwwwvvvv", "aaaaaaaaaabbbbbbbbbbccccccccc_xxxxxxxxxxyyyyyyyyyyzzzzzzzzz_seq"},
		{long, "xxxxxxxxxyyy\u00e9", ""},
	} {
		if got := defaultIdentityName(tc.table, tc.column); got != tc.want {
			t.Errorf("%s.%s: %q, want %q", tc.table, tc.column, got, tc.want)
		}
	}
}

// An identity sequence's name is written when not the server's, its comment
// and privileges after the table's; nothing for one the CREATE does not
// make (a partition's, an inherited column's).
func TestIdentitySequenceStatements(t *testing.T) {
	seq := func(name string) *IdentitySequence {
		return &IdentitySequence{ObjectName: ObjectName{"S s", name}, DataType: "integer", Start: 7, Increment: 1, MinValue: 1, MaxValue: math.MaxInt32, Cache: 1,
			Privileges: []PrivilegeGrant{{Grantee: "own", Privilege: PrivilegeSelect}, {Grantee: "own", Privilege: PrivilegeUpdate},
				{Grantee: "own", Privilege: PrivilegeUsage}, {Grantee: "r", Privilege: PrivilegeSelect}}, Comment: "c"}
	}
	plain := seq("t_b_seq")
	plain.Privileges, plain.PrivilegesDefault, plain.Comment = nil, true, ""
	columns := []*Column{
		{Name: "a", Type: "integer", Identity: IdentityAlways, IdentitySequence: seq("my_seq"), IsLocal: true},
		{Name: "b", Type: "integer", Identity: IdentityByDefault, IdentitySequence: plain, IsLocal: true},
		{Name: "shared", Type: "integer", Identity: IdentityAlways}, // a partition's, 17+
	}
	all := DefaultScriptOptions()
	bare := all
	bare.SchemaQualify = false
	for what, tc := range map[string]struct {
		o         ScriptOptions
		temporary bool
		name      string
	}{
		"qualified": {all, false, `"S s".my_seq`},
		"bare":      {bare, false, "my_seq"},
		"temporary": {all, true, "my_seq"},
	} {
		sc := NewScripter((&Server{}).DatabaseRef("d"), tc.o)
		name := tc.o.identitySequenceName(tc.temporary)
		elems, err := columnElements(columns, nil, "t", false, 150000, name)
		if want := []string{"a integer GENERATED ALWAYS AS IDENTITY (SEQUENCE NAME " + tc.name + " START WITH 7)",
			"b integer GENERATED BY DEFAULT AS IDENTITY (START WITH 7)"}; err != nil || !slices.Equal(elems, want) {
			t.Errorf("%s: %q, %v; want %q", what, elems, err, want)
		}
		comments, privileges := sc.identityStatements(columns, PersistencePermanent, "own", name)
		comments = slices.DeleteFunc(comments, func(s string) bool { return s == "" })
		if want := []string{"COMMENT ON SEQUENCE " + tc.name + " IS 'c'"}; !slices.Equal(comments, want) {
			t.Errorf("%s: comments %q, want %q", what, comments, want)
		}
		if want := []string{"GRANT SELECT ON SEQUENCE " + tc.name + " TO r"}; !slices.Equal(privileges, want) {
			t.Errorf("%s: privileges %q, want %q", what, privileges, want)
		}
	}
	// A persistence that is not the table's, before the comment.
	plain.Persistence = PersistenceUnlogged
	sc := NewScripter((&Server{}).DatabaseRef("d"), all)
	if got, _ := sc.identityStatements(columns[1:2], PersistencePermanent, "own", all.identitySequenceName(false)); !slices.Equal(got, []string{`ALTER SEQUENCE "S s".t_b_seq SET UNLOGGED`, ""}) {
		t.Errorf("an unlogged sequence of a logged table: %q", got)
	}
	plain.Persistence = PersistencePermanent
	if got, _ := sc.identityStatements(columns[1:2], PersistenceUnlogged, "own", all.identitySequenceName(false)); !slices.Equal(got, []string{`ALTER SEQUENCE "S s".t_b_seq SET LOGGED`, ""}) {
		t.Errorf("a logged sequence of an unlogged table: %q", got)
	}
	if got, _ := sc.identityStatements(columns[1:2], PersistencePermanent, "own", all.identitySequenceName(false)); !slices.Equal(got, []string{""}) {
		t.Errorf("a sequence as its table: %q", got)
	}

	off := all
	off.IncludeComments, off.IncludePrivileges = false, false
	sc = NewScripter((&Server{}).DatabaseRef("d"), off)
	comments, privileges := sc.identityStatements(columns, PersistencePermanent, "own", off.identitySequenceName(false))
	if s := slices.Concat(comments, privileges); slices.ContainsFunc(s, func(s string) bool { return s != "" }) {
		t.Errorf("without comments and privileges: %q", s)
	}
}
