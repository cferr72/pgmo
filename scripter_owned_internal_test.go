package pgmo

import (
	"strings"
	"testing"
)

// A table's script makes the sequences its columns own before it, for its
// defaults, and attaches each after it and once of its owner.
func TestScriptTableOwnedSequences(t *testing.T) {
	o := DefaultScriptOptions()
	o.Verb = ScriptDropAndCreate
	sc := NewScripter((&Server{}).DatabaseRef("d"), o)
	p := &tableParts{table: &Table{Schema: "s", Name: "t", Owner: "own", Kind: RelationTable, PrivilegesDefault: true},
		columns: []*Column{{Name: "id", Type: "integer", Default: "nextval('s.t_id_seq'::regclass)", IsLocal: true, StatisticsTarget: -1}},
		sequences: []*Sequence{{Schema: "s", Name: "t_id_seq", Owner: "own", DataType: "integer", OwnedBy: ObjectName{"s", "t"}, OwnedByColumn: "id",
			Persistence: PersistencePermanent, PrivilegesDefault: true}}}
	got, err := sc.tableScript(p)
	if err != nil {
		t.Fatal(err)
	}
	at := 0
	for _, want := range []string{"DROP TABLE s.t;", "CREATE SEQUENCE s.t_id_seq\n", "CREATE TABLE s.t (", "ALTER TABLE s.t OWNER TO own;",
		"ALTER SEQUENCE s.t_id_seq OWNER TO own;", "ALTER SEQUENCE s.t_id_seq OWNED BY s.t.id;"} {
		i := strings.Index(got[at:], want)
		if i < 0 {
			t.Fatalf("no %q after byte %d of\n%s", want, at, got)
		}
		at += i + len(want)
	}
}

// A script dropping a partitioned table says what else its DROP takes.
func TestWithPartitionsNote(t *testing.T) {
	if got := withPartitionsNote("DROP TABLE t;\n", "t", nil, ScriptDrop); got != "DROP TABLE t;\n" {
		t.Errorf("no partition: %q", got)
	}
	parts := make([]ChildTable, 12)
	for i := range parts {
		parts[i] = ChildTable{ObjectName: ObjectName{Schema: "s", Name: "p\n" + string(rune('a'+i))}}
	}
	got := withPartitionsNote("DROP TABLE t;\n", "t", parts, ScriptDropAndCreate)
	note, rest, _ := strings.Cut(got, "\n")
	if !strings.HasPrefix(note, "-- WARNING: DROP TABLE t drops its partitions") || !strings.Contains(note, "does not create them again") ||
		!strings.HasSuffix(note, " and 2 more") || rest != "\nDROP TABLE t;\n" {
		t.Errorf("twelve partitions: %q", got)
	}
}

// A partition is attached after its CREATE when its own key is attached to its
// parent's index, and made PARTITION OF its parent when only the parent's keys
// and indexes are.
func TestScriptPartitionKeyAttached(t *testing.T) {
	sc := NewScripter((&Server{}).DatabaseRef("d"), ScriptOptions{SchemaQualify: true})
	for _, local := range []bool{true, false} {
		p := &tableParts{table: &Table{Schema: "s", Name: "t", Kind: RelationTable, IsPartition: true, Parents: []ObjectName{{"s", "p"}},
			PartitionBound: "DEFAULT", PrivilegesDefault: true},
			columns:     []*Column{{Name: "a", Type: "integer", StatisticsTarget: -1, Inherited: &InheritedColumn{Number: 1}}},
			constraints: []*Constraint{{Name: "t_u", Kind: ConstraintUnique, Definition: "UNIQUE (a)", Columns: []string{"a"}, IsLocal: local, Validated: true}},
			indexes:     []*Index{{Name: "t_u", Constraint: "t_u", Unique: true, Parent: ObjectName{"s", "p_a"}, Root: ObjectName{"s", "p_a"}}}}
		got, err := sc.tableScript(p)
		attached := strings.Contains(got, "CONSTRAINT t_u UNIQUE (a)\n);\n\nALTER TABLE s.p ATTACH PARTITION s.t DEFAULT;\n")
		made := strings.HasPrefix(got, "CREATE TABLE s.t PARTITION OF s.p\nDEFAULT;\n")
		if err != nil || attached != local || made == local {
			t.Errorf("key its own %t: %v\n%s", local, err, got)
		}
	}
}
