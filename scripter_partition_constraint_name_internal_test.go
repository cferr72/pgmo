package pgmo

import (
	"slices"
	"strings"
	"testing"
)

// A partition's CHECK constraint or foreign key under a name the server may give
// the copy of its parent's key follows the CREATE, that name freed first. One
// named as a plain index's copy, or as no copy, is written as in any table.
func TestScriptPartitionConstraintName(t *testing.T) {
	parts := func(partition bool) *tableParts {
		up := ObjectName{"s", "up"}
		check := func(name string) *Constraint {
			return &Constraint{Name: name, Kind: ConstraintCheck, IsLocal: true, Validated: true, Enforced: true, Definition: "CHECK (" + name + ")"}
		}
		p := &tableParts{table: &Table{Schema: "s", Name: "t", Kind: RelationTable, PrivilegesDefault: true},
			indexes: []*Index{{OID: 1, Name: "t_a_key1", Constraint: "t_a_key1", Unique: true, Valid: true, KeyColumns: []string{"a"}, Parent: up, Root: up},
				{OID: 2, Name: "t_a_idx", Valid: true, KeyColumns: []string{"a"}, Parent: ObjectName{"s", "plain"}, Root: ObjectName{"s", "plain"}}},
			constraints: []*Constraint{check("t_a_key"), check("t_a_idx"), check("other"),
				{Name: "t_a_key1", Kind: ConstraintUnique, Columns: []string{"a"}, Validated: true, Definition: "UNIQUE (a)"},
				{Name: "t_a_key", Kind: ConstraintForeignKey, IsLocal: true, Validated: true, Enforced: true, Definition: "FOREIGN KEY (a) REFERENCES s.r(id)"}}}
		if partition {
			p.table.IsPartition, p.table.Parents, p.table.PartitionBound = true, []ObjectName{{"s", "p"}}, "DEFAULT"
		}
		p.setKeys()
		return p
	}
	if p := parts(true); !slices.Equal(p.late, []string{"t_a_key"}) {
		t.Errorf("late %q", p.late)
	}
	if p := parts(false); p.late != nil || p.takesKeyName(p.constraints[0]) {
		t.Errorf("not a partition: late %q", p.late)
	}
	sc := &Scripter{opts: DefaultScriptOptions(), db: &Database{server: &Server{}}}
	script, err := sc.tableScript(parts(true))
	if err != nil {
		t.Fatal(err)
	}
	at := 0
	for _, want := range []string{"PARTITION OF s.p", "CONSTRAINT t_a_idx CHECK", "CONSTRAINT other CHECK", "'freed '",
		"ADD CONSTRAINT t_a_key CHECK", "'freed '", "ADD CONSTRAINT t_a_key FOREIGN KEY", "RENAME TO"} {
		i := strings.Index(script[at:], want)
		if i < 0 {
			t.Fatalf("no %q after byte %d of\n%s", want, at, script)
		}
		at += i + len(want)
	}
	if n := strings.Count(script, "'freed '"); n != 2 {
		t.Errorf("%d names freed, want 2:\n%s", n, script)
	}
}
