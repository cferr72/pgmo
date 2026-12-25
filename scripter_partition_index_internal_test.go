package pgmo

import (
	"slices"
	"testing"
)

// A partition's own index follows what makes and names its copy of one like it,
// and what makes anew those above; for a key's, its table does.
func TestPartitionIndexesOrder(t *testing.T) {
	index := func(oid OID, name, parent, constraint string, columns ...string) *Index {
		x := &Index{OID: oid, Name: name, Definition: "CREATE INDEX " + name + " ON ONLY s.t USING btree (a)", Method: "btree",
			Constraint: constraint, KeyColumns: columns, Valid: true}
		if parent != "" {
			x.Parent, x.Root = ObjectName{"s", parent}, ObjectName{"s", "vi"}
		}
		return x
	}
	// v (vi) > mid (its copy) > leaf (its copy, and indexes of its own).
	build := func(attached bool, own ...*Index) (*dbScript, func(ObjectAddress) []string) {
		b := fakeScript()
		b.sc.db.server = &Server{}
		table := func(oid OID, name, parent string, kind RelationKind, xs ...*Index) {
			tb := &Table{OID: oid, Schema: "s", Name: name, Kind: kind, PrivilegesDefault: true}
			if parent != "" {
				tb.IsPartition, tb.Parents = true, []ObjectName{{"s", parent}}
			}
			var cs []*Constraint
			for _, x := range xs {
				if x.Constraint != "" {
					cs = append(cs, &Constraint{OID: x.OID + 1000, Name: x.Constraint, Kind: ConstraintUnique, Definition: "UNIQUE (a)", IsLocal: true, Validated: true})
				}
			}
			b.addTable(&tableParts{table: tb, indexes: xs, constraints: cs})
		}
		copied := index(30002, "renamed", "mid_a_idx", "", "a")
		if attached {
			copied = index(30002, "renamed", "mid_a_idx", "renamed", "a")
		}
		table(30000, "leaf", "mid", RelationTable, append(own, copied)...)
		table(30010, "mid", "v", RelationPartitionedTable, index(30011, "mid_a_idx", "vi", "", "a"))
		table(30020, "v", "", RelationPartitionedTable, index(30021, "vi", "", "", "a"))
		b.remakes = map[string]indexRemake{"s.mid": {item: b.put(ObjectAddress{}, item(ScriptedIndex, rankIndex, "s", "remake", "", "", nil)),
			indexes: []ObjectAddress{addr("pg_class", 30011)}}}
		b.owner[addr("pg_class", 30002)] = addr("pg_class", 30011)
		b.owner[addr("pg_class", 30011)] = addr("pg_class", 30021)
		b.parts[addr("pg_class", 30002)] = orderPartRow{owner: addr("pg_class", 30000)}
		// What the catalogs say: a partition needs its parent, and the topmost
		// index, through its copy, the partition.
		if err := b.link([]orderEdgeRow{
			{addr("pg_class", 30000), addr("pg_class", 30010), "a"},
			{addr("pg_class", 30010), addr("pg_class", 30020), "a"},
			{addr("pg_class", 30002), addr("pg_class", 30000), "S"},
		}); err != nil {
			t.Fatal(err)
		}
		return b, func(a ObjectAddress) []string {
			var out []string
			for i := range b.g.needs[b.byAddr[a]] {
				out = append(out, b.g.items[i].obj.Name)
			}
			slices.Sort(out)
			return out
		}
	}
	leaf, own, vi := addr("pg_class", 30000), addr("pg_class", 30001), addr("pg_class", 30021)
	check := func(what string, got, want []string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s needs %q, want %q", what, got, want)
		}
	}

	_, needs := build(false, index(30001, "own", "", "", "a"))
	check("an index like the copy", needs(own), []string{"leaf", "remake", "renamed", "vi"})
	check("its table", needs(leaf), []string{"mid"})
	check("the index above", needs(vi), []string{"v"})

	for what, change := range map[string]func(*Index){
		"columns": func(x *Index) { x.KeyColumns = []string{"b"} }, "included": func(x *Index) { x.IncludedColumns = []string{"b"} },
		"method": func(x *Index) { x.Method = "hash" }, "unique": func(x *Index) { x.Unique = true }, "predicate": func(x *Index) { x.Predicate = "a > 0" },
		"exclusion": func(x *Index) { x.Exclusion = true },
	} {
		x := index(30001, "own", "", "", "a")
		change(x)
		_, needs = build(false, x)
		check("an index of other "+what, needs(own), []string{"leaf", "renamed"})
	}

	_, needs = build(false, index(30001, "own", "", "own", "a"))
	check("the table of a key like the copy", needs(leaf), []string{"mid", "remake", "vi"})

	// Named as the server names the copy, it still does: ALTER TABLE adds it
	// (lateKeys). One unlike the copy orders nothing.
	_, needs = build(false, index(30001, "leaf_a_idx", "", "leaf_a_idx", "a"))
	check("the table of a key named as the copy", needs(leaf), []string{"mid", "remake", "vi"})
	check("the index above a copy with a key's name", needs(vi), []string{"v"})
	_, needs = build(false, index(30001, "leaf_a_idx", "", "leaf_a_idx", "b"))
	check("the table of an unlike key named as the copy", needs(leaf), []string{"mid"})
	check("the index above a copy with an unlike key's name", needs(vi), []string{"v"})

	// A key attached to the index above is made before it; there is no copy.
	_, needs = build(true, index(30001, "own", "", "own", "a"))
	check("the table of an attached key", needs(leaf), []string{"mid"})
	check("the index above an attached key", needs(vi), []string{"leaf", "v"})
}

// An index waits for no table that needs it: a loop would be broken anywhere.
func TestPartitionIndexesLoop(t *testing.T) {
	b := fakeScript()
	for _, name := range []string{"mid", "leaf", "vi"} {
		b.g.addItem(item(ScriptedIndex, rankIndex, "s", name, name, name, nil))
	}
	mid, leaf, vi := 0, 1, 2
	b.g.add(leaf, mid, nil)
	b.byAddr[addr("pg_class", 1)] = vi
	b.earlyTables = []earlyTable{{addr("pg_class", 1), leaf}}
	b.ownIndexes = []ownIndex{{copied: addr("pg_class", 1), table: "s.mid", item: mid, state: -1}}
	b.linkPartitionIndexes()
	if b.g.needs[vi][leaf] == nil || len(b.g.needs[mid]) != 0 {
		t.Errorf("needs %v", b.g.needs)
	}
}
