package pgmo

import (
	"slices"
	"strings"
	"testing"
)

// Nothing for a partition's index as the server makes it; one in another
// schema is qualified whatever SchemaQualify; and names the server gives twice
// are all restated, the one it would give first too.
func TestCopyIndexStatements(t *testing.T) {
	sc := &Scripter{opts: ScriptOptions{IncludeComments: true}}
	root := ObjectName{"s", "k"}
	index := func(schema, table, name string) copyIndex {
		return copyIndex{table: &Table{Schema: schema, Name: table},
			index: &Index{Name: name, Constraint: name, KeyColumns: []string{"a"}, Parent: root, Root: root}}
	}
	if got := sc.copyIndexStatements("s", []copyIndex{index("s", "t", "t_a_key"), index("o", "t", "t_a_key")}); got != nil {
		t.Errorf("indexes as made: %q", got)
	}
	here, there := index("s", "t", "mine"), index("O o", "t", "mine")
	here.comment, there.comment = "here", "there"
	there.index.ReplicaIdentity = true
	got := slices.DeleteFunc(sc.copyIndexStatements("s", []copyIndex{here, there}), func(s string) bool { return strings.HasPrefix(s, "DO ") })
	want := []string{`COMMENT ON CONSTRAINT mine ON t IS 'here'`,
		`ALTER TABLE ONLY "O o".t REPLICA IDENTITY USING INDEX mine`, `COMMENT ON CONSTRAINT mine ON "O o".t IS 'there'`}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	long := strings.Repeat("t", 60)
	name := defaultIndexName(long+"1", here.index)
	got = sc.copyIndexStatements("s", []copyIndex{index("s", long+"1", name), index("s", long+"2", name+"1")})
	if len(got) != 2 || !strings.Contains(got[0], "to_regclass('"+name+"')") || !strings.Contains(got[1], "to_regclass('"+name+"1')") {
		t.Errorf("names given twice: %q", got)
	}
}
