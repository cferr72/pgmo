package pgmo

import (
	"slices"
	"strings"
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
		mid := []*Index{index(30011, "mid_a_idx", "vi", "", "a")}
		for _, x := range own {
			switch x.Parent.Name {
			case "midi": // an index of mid's own
				mid = append(mid, index(30012, "midi", "", "", "a"))
				b.owner[addr("pg_class", x.OID)] = addr("pg_class", 30012)
			case "mid_a_idx":
				b.owner[addr("pg_class", x.OID)] = addr("pg_class", 30011)
			}
		}
		table(30010, "mid", "v", RelationPartitionedTable, mid...)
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

	// Attached to an index of mid's own and like the copy of another, it is made
	// between the two; attached to the one made anew, before it.
	_, needs = build(false, index(30001, "own", "midi", "own", "a"))
	check("the table of a key attached beside a copy", needs(leaf), []string{"mid", "remake", "vi"})
	check("the index it is attached to", needs(addr("pg_class", 30012)), []string{"leaf", "mid", "mid_a_idx", "remake", "vi"})
	_, needs = build(false, index(30001, "own", "midi", "own", "b"))
	check("the table of an attached key unlike the copy", needs(leaf), []string{"mid"})
	_, needs = build(false, index(30001, "own", "mid_a_idx", "own", "a"))
	check("the table of a key attached to an index made anew", needs(leaf), []string{"mid"})
	check("the index above that one", needs(vi), []string{"leaf", "v"})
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

// The order of a partition's attached key gives way to that of another's key
// attached to nothing, whichever table comes first.
func TestAttachedKeysOrderLast(t *testing.T) {
	index := func(oid OID, name, parent, constraint string) *Index {
		x := &Index{OID: oid, Name: name, Method: "btree", Constraint: constraint, KeyColumns: []string{"a"}, Unique: true, Valid: true,
			Definition: "CREATE UNIQUE INDEX " + name + " ON ONLY s.t USING btree (a)"}
		if parent != "" {
			x.Parent, x.Root = ObjectName{"s", parent}, ObjectName{"s", parent}
		}
		return x
	}
	b := fakeScript()
	b.sc.db.server = &Server{}
	table := func(oid OID, name string, partition bool, xs ...*Index) {
		tb := &Table{OID: oid, Schema: "s", Name: name, Kind: RelationTable, PrivilegesDefault: true}
		if partition {
			tb.IsPartition, tb.Parents = true, []ObjectName{{"s", "y"}}
		} else {
			tb.Kind = RelationPartitionedTable
		}
		var cs []*Constraint
		for _, x := range xs {
			if x.Constraint != "" {
				cs = append(cs, &Constraint{OID: x.OID + 1000, Name: x.Constraint, Kind: ConstraintUnique, Definition: "UNIQUE (a)", IsLocal: true, Validated: true})
			}
		}
		b.addTable(&tableParts{table: tb, indexes: xs, constraints: cs})
	}
	yi, yj, y1, y2 := addr("pg_class", 30001), addr("pg_class", 30002), addr("pg_class", 30010), addr("pg_class", 30020)
	table(30000, "y", false, index(30001, "yi", "", ""), index(30002, "yj", "", ""))
	table(30010, "y1", true, index(30011, "k1", "yi", "k1"), index(30012, "y1_a_idx", "yj", ""))
	table(30020, "y2", true, index(30021, "y2_a_idx", "yi", ""), index(30022, "k2", "yj", "k2"), index(30023, "own2", "", "own2"))
	for copied, above := range map[OID]ObjectAddress{30011: yi, 30012: yj, 30021: yi, 30022: yj} {
		b.owner[addr("pg_class", copied)] = above
	}
	if err := b.link(nil); err != nil {
		t.Fatal(err)
	}
	needs := func(a, need ObjectAddress) bool { return b.g.needs[b.byAddr[a]][b.byAddr[need]] != nil }
	if !needs(yi, y1) || !needs(yj, y2) || !needs(y2, yi) || needs(y1, yj) {
		t.Errorf("needs %v", b.g.needs)
	}
}

// A partition's own keys that CREATE INDEX or ATTACH PARTITION could take for
// one another have items of their own in a database's script, each before the
// index above that it is attached to, and one attached to nothing after those.
func TestSetKeysApart(t *testing.T) {
	index := func(oid OID, name, parent string, local bool) *Index {
		x := &Index{OID: oid, Name: name, Unique: true, Valid: true, KeyColumns: []string{"a"}, Definition: "CREATE UNIQUE INDEX " + name + " ON s.t USING btree (a)"}
		if local {
			x.Constraint = name
		}
		if parent != "" {
			x.Parent, x.Root = ObjectName{"s", parent}, ObjectName{"s", parent}
		}
		return x
	}
	parts := func(reordered bool, indexes ...*Index) *tableParts {
		p := &tableParts{table: &Table{OID: 30000, Schema: "s", Name: "t", Kind: RelationTable, IsPartition: true,
			Parents: []ObjectName{{"s", "p"}}, PartitionBound: "DEFAULT", PrivilegesDefault: true}, indexes: indexes,
			columns: []*Column{{Name: "a", Type: "integer", Inherited: &InheritedColumn{Number: 1}}, {Name: "b", Type: "integer", Inherited: &InheritedColumn{Number: 2}}}}
		if reordered {
			slices.Reverse(p.columns)
		}
		for _, x := range indexes {
			if x.Constraint != "" {
				p.constraints = append(p.constraints, &Constraint{OID: 100 + x.OID, Name: x.Name, Kind: ConstraintUnique, Columns: x.KeyColumns,
					IsLocal: true, Validated: true, Definition: "UNIQUE (a)"})
			}
		}
		p.setKeys()
		return p
	}
	copied, one, two, free := index(1, "copy", "first", false), index(2, "z", "first", true), index(3, "c", "top", true), index(4, "free", "", true)
	wide := index(5, "wide", "", true)
	wide.KeyColumns = []string{"a", "b"}
	unlike := index(6, "unlike", "third", true)
	unlike.KeyColumns = wide.KeyColumns
	for _, tc := range []struct {
		name      string
		reordered bool
		indexes   []*Index
		want      []string
	}{
		{"beside a copy", false, []*Index{copied, two, free}, nil},
		{"beside a copy, reordered", true, []*Index{copied, two, free, wide}, []string{"c", "free"}},
		{"alone, reordered", true, []*Index{two, free}, nil},
		{"two keys not alike", false, []*Index{one, unlike, free, wide}, nil},
		{"two keys", false, []*Index{one, two, free, wide}, []string{"z", "c", "free"}},
	} {
		p := parts(tc.reordered, tc.indexes...)
		p.setKeysApart()
		if !slices.Equal(p.remade, tc.want) {
			t.Errorf("%s: %q apart, want %q", tc.name, p.remade, tc.want)
		}
		if slices.ContainsFunc(slices.Concat(p.late, p.last), func(k string) bool { return slices.Contains(p.remade, k) }) {
			t.Errorf("%s: %q apart, but late %q, last %q", tc.name, p.remade, p.late, p.last)
		}
	}

	b := fakeScript()
	b.sc.db.server = &Server{}
	b.addTable(parts(false, one, two, free))
	b.addTable(&tableParts{table: &Table{OID: 30010, Schema: "s", Name: "p", Kind: RelationPartitionedTable, PrivilegesDefault: true},
		indexes: []*Index{index(11, "first", "", false), index(12, "top", "", false)}})
	b.owner[addr("pg_class", 2)], b.owner[addr("pg_class", 3)] = addr("pg_class", 11), addr("pg_class", 12)
	b.linkAttached()
	b.linkPartitionIndexes()
	b.linkAttachedKeys()
	at := func(catalog string, oid OID) int {
		t.Helper()
		i, ok := b.byAddr[addr(catalog, oid)]
		if !ok {
			t.Fatalf("%s %d has no item", catalog, oid)
		}
		return i
	}
	z, c, f, first, top := at("pg_constraint", 102), at("pg_constraint", 103), at("pg_constraint", 104), at("pg_class", 11), at("pg_class", 12)
	if b.g.needs[first][z] == nil || b.g.needs[top][c] == nil || b.g.needs[f][first] == nil || b.g.needs[f][top] == nil {
		t.Errorf("first needs %v, top %v, free %v; z is %d, c %d, first %d, top %d", b.g.needs[first], b.g.needs[top], b.g.needs[f], z, c, first, top)
	}
	if between := b.g.reaches(z, top) != b.g.reaches(c, first); !between {
		t.Errorf("an index above is not made between the two keys: z needs %v, c %v", b.g.needs[z], b.g.needs[c])
	}
	if script, err := b.g.items[at("pg_class", 30000)].gen(); err != nil || strings.Contains(script, "UNIQUE") {
		t.Errorf("the table's item: %v\n%s", err, script)
	}
}
