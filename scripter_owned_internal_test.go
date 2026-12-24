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
