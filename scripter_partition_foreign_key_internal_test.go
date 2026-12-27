package pgmo

import (
	"slices"
	"testing"
)

// A partition's own foreign key follows each one like it of the tables above,
// one with its name too, but not one that differs.
func TestPartitionForeignKeysOrder(t *testing.T) {
	b := fakeScript()
	b.sc.db.server = &Server{}
	key := func(oid OID, name string, change func(*Constraint)) *Constraint {
		c := &Constraint{OID: oid, Name: name, Kind: ConstraintForeignKey, Definition: "D", IsLocal: true, Validated: true,
			Columns: []string{"k"}, ReferencedTable: ObjectName{"s", "r"}, ReferencedColumns: []string{"id"}}
		if change != nil {
			change(c)
		}
		return c
	}
	table := func(oid OID, name, parent string, cs ...*Constraint) {
		tb := &Table{OID: oid, Schema: "s", Name: name, Kind: RelationTable, PrivilegesDefault: true}
		if parent != "" {
			tb.IsPartition, tb.Parents = true, []ObjectName{{"s", parent}}
		}
		b.addTable(&tableParts{table: tb, constraints: cs})
	}
	// The partitions come first, as their names may.
	table(30000, "leaf", "mid",
		key(30001, "own", nil),
		key(30002, "not_valid", func(c *Constraint) { c.Validated = false }),
		key(30003, "top_fk", nil),
		key(30004, "columns", func(c *Constraint) { c.Columns = []string{"v"} }),
		key(30005, "table", func(c *Constraint) { c.ReferencedTable.Name = "r2" }),
		key(30006, "referenced", func(c *Constraint) { c.ReferencedColumns = []string{"x"} }),
		key(30007, "on_delete", func(c *Constraint) { c.OnDelete = "other" }),
		key(30008, "on_update", func(c *Constraint) { c.OnUpdate = "other" }),
		key(30009, "match", func(c *Constraint) { c.Match = "other" }),
		key(30010, "deferrable", func(c *Constraint) { c.Deferrable = true }),
		key(30011, "deferred", func(c *Constraint) { c.InitiallyDeferred = true }))
	table(30020, "mid", "top", key(30021, "mid_fk", nil))
	table(30030, "top", "", key(30031, "top_fk", nil))
	table(30040, "apart", "", key(30041, "apart_fk", nil))
	if err := b.link(nil); err != nil {
		t.Fatal(err)
	}
	needs := func(oid OID) []string {
		var out []string
		for i := range b.g.needs[b.byAddr[addr("pg_constraint", oid)]] {
			if it := b.g.items[i]; it.obj.Kind == ScriptedForeignKey {
				out = append(out, it.obj.Name)
			}
		}
		slices.Sort(out)
		return out
	}
	want := map[OID][]string{30001: {"mid_fk", "top_fk"}, 30002: {"mid_fk", "top_fk"}, 30003: {"mid_fk", "top_fk"}, 30021: {"top_fk"}}
	for _, oid := range []OID{30001, 30002, 30003, 30004, 30005, 30006, 30007, 30008, 30009, 30010, 30011, 30021, 30031, 30041} {
		if got := needs(oid); !slices.Equal(got, want[oid]) {
			t.Errorf("%s needs %q, want %q", b.g.items[b.byAddr[addr("pg_constraint", oid)]].obj.Name, got, want[oid])
		}
	}
}
