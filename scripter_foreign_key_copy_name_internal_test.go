package pgmo

import (
	"strings"
	"testing"
)

// A partition whose copy of its parent's foreign key has a name of its own gets
// the key before what would make the copy: ATTACH PARTITION in the table's
// script, the parent's key in the database's, where the partition's own key like
// it comes last.
func TestScriptForeignKeyCopyName(t *testing.T) {
	key := func(oid OID, table, name string, local bool) *Constraint {
		return &Constraint{OID: oid, Name: name, Kind: ConstraintForeignKey, Table: ObjectName{"s", table}, IsLocal: local, Validated: true, Enforced: true,
			Definition: "FOREIGN KEY (k) REFERENCES s.r(id)", Columns: []string{"k"}, ReferencedTable: ObjectName{"s", "r"}, ReferencedColumns: []string{"id"}}
	}
	column := func(inherited *InheritedColumn) []*Column {
		return []*Column{{Name: "k", Type: "integer", IsLocal: inherited == nil, Inherited: inherited, StatisticsTarget: -1}}
	}
	top := &tableParts{table: &Table{OID: 30000, Schema: "s", Name: "p", Kind: RelationPartitionedTable, PartitionKey: "LIST (k)", PrivilegesDefault: true},
		columns: column(nil), constraints: []*Constraint{key(1, "p", "fk", true)}}
	copied := key(2, "p1", "mine", false)
	copied.Comment = "kept"
	check := &Constraint{OID: 3, Name: "fk", Kind: ConstraintCheck, IsLocal: true, Validated: true, Enforced: true, Definition: "CHECK ((k > 0))", Columns: []string{"k"}}
	part := func() *tableParts {
		return &tableParts{table: &Table{OID: 30001, Schema: "s", Name: "p1", Kind: RelationTable, IsPartition: true, Parents: []ObjectName{{"s", "p"}},
			PartitionBound: "FOR VALUES IN (1)", PrivilegesDefault: true},
			columns: column(&InheritedColumn{Number: 1}), constraints: []*Constraint{check, copied, key(4, "p1", "own", true)}, keyCopies: []*Constraint{copied}}
	}

	sc := NewScripter((&Server{}).DatabaseRef("d"), DefaultScriptOptions())
	got, err := sc.tableScript(part())
	if err != nil {
		t.Fatal(err)
	}
	at := 0
	for _, want := range []string{"CREATE TABLE s.p1 (", "CONSTRAINT fk CHECK ((k > 0))",
		"ADD CONSTRAINT mine FOREIGN KEY (k) REFERENCES s.r(id);", "ALTER TABLE s.p ATTACH PARTITION s.p1 FOR VALUES IN (1);",
		"ADD CONSTRAINT own FOREIGN KEY", "COMMENT ON CONSTRAINT mine ON s.p1 IS 'kept';"} {
		i := strings.Index(got[at:], want)
		if i < 0 {
			t.Fatalf("no %q after byte %d of\n%s", want, at, got)
		}
		at += i + len(want)
	}

	b := fakeScript()
	b.sc.db.server = &Server{}
	b.addTable(top)
	b.addTable(part())
	r := b.put(addr("pg_class", 30002), item(ScriptedTable, rankTable, "s", "r", "r", "table s.r", nil))
	edges := []orderEdgeRow{
		{addr("pg_constraint", 2), addr("pg_constraint", 1), "P"},
		{addr("pg_constraint", 2), addr("pg_class", 30001), "S"},
		{addr("pg_constraint", 2), addr("pg_class", 30002), "n"},
	}
	b.fold(edges, nil)
	if err := b.link(edges); err != nil {
		t.Fatal(err)
	}
	above, own := b.byAddr[addr("pg_constraint", 1)], b.byAddr[addr("pg_constraint", 4)]
	c, ok := b.keyCopies[addr("pg_constraint", 2)]
	if !ok {
		t.Fatal("the copy has no item")
	}
	if b.g.needs[above][c] == nil || b.g.needs[own][above] == nil || b.g.needs[c][above] != nil {
		t.Errorf("the parent's key needs %v, the partition's own %v, the copy %v; they are %d, %d and %d",
			b.g.needs[above], b.g.needs[own], b.g.needs[c], above, own, c)
	}
	if b.g.needs[c][r] == nil {
		t.Errorf("the copy does not need the table it references: %v", b.g.needs[c])
	}
	if script, err := b.g.items[c].gen(); err != nil || !strings.Contains(script, "ADD CONSTRAINT mine ") || !strings.Contains(script, "'kept'") {
		t.Errorf("the copy's item: %v\n%s", err, script)
	}
	if script, err := b.g.items[b.byAddr[addr("pg_class", 30001)]].gen(); err != nil || strings.Contains(script, "ATTACH") || strings.Contains(script, "mine") {
		t.Errorf("the partition's item: %v\n%s", err, script)
	}
}
