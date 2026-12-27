package pgmo

import (
	"slices"
	"strings"
	"testing"
)

// The server's default names, and "" where one is not certain.
func TestDefaultIndexName(t *testing.T) {
	long := strings.Repeat("t", 60)
	for _, tc := range []struct {
		table string
		index Index
		want  string
	}{
		{"t", Index{Primary: true, Constraint: "x", KeyColumns: []string{"a"}}, "t_pkey"},
		{long, Index{Primary: true}, long[:58] + "_pkey"},
		{"t", Index{KeyColumns: []string{"a", "b_1"}, IncludedColumns: []string{"c"}}, "t_a_b_1_c_idx"},
		{"t", Index{Constraint: "x", KeyColumns: []string{"a"}}, "t_a_key"},
		{"t", Index{Constraint: "x", Exclusion: true, KeyColumns: []string{"a"}}, "t_a_excl"},
		{long, Index{KeyColumns: []string{"abc"}}, long[:55] + "_abc_idx"},
		{"t", Index{KeyColumns: []string{"lower(a)"}}, ""},
		{"t", Index{KeyColumns: []string{`"A"`}}, ""},
		{"t", Index{KeyColumns: []string{strings.Repeat("a", 64)}}, ""},
	} {
		if got := defaultIndexName(tc.table, &tc.index); got != tc.want {
			t.Errorf("defaultIndexName(%q, %+v) = %q, want %q", tc.table, tc.index, got, tc.want)
		}
	}
}

// What differs from any index above is set, what only one above has is reset,
// and a partitioned index, whose parameters the server does not change, has
// its tablespace alone.
func TestAttachedDifference(t *testing.T) {
	f := func(n, v string) ParameterSetting { return ParameterSetting{Name: n, Value: v} }
	i := &Index{Tablespace: "x", Options: []ParameterSetting{f("fillfactor", "50"), f("a", "1")}}
	above := []indexSettings{{true, "x", []ParameterSetting{f("fillfactor", "70"), f("a", "1"), f("b", "2")}}, {false, "", []ParameterSetting{f("a", "1"), f("b", "2")}}}
	if got, err := attachedDifference(i, above, false); err != nil || got != (attachedChange{true, "(fillfactor = '50')", "(b)", false}) {
		t.Errorf("got %+v, %v", got, err)
	}
	if got, err := attachedDifference(i, above, true); err != nil || got != (attachedChange{tablespace: true, remake: true}) {
		t.Errorf("partitioned: %+v, %v", got, err)
	}
	same := []indexSettings{{true, i.Tablespace, []ParameterSetting{i.Options[1], i.Options[0]}}}
	for _, partitioned := range []bool{false, true} {
		if got, err := attachedDifference(i, same, partitioned); err != nil || got != (attachedChange{}) {
			t.Errorf("no difference: %+v, %v", got, err)
		}
	}
	// One above the parent is not what a partitioned index is made like.
	if got, err := attachedDifference(i, append(same, indexSettings{tablespace: "x"}), true); err != nil || got != (attachedChange{}) {
		t.Errorf("only the topmost differs: %+v, %v", got, err)
	}
}

// Nothing for an index as the server makes it; else its name back, then what
// it has of its own.
func TestAttachedIndexStatements(t *testing.T) {
	sc := &Scripter{opts: DefaultScriptOptions()}
	root := ObjectName{"S s", "it's"}
	plain := &Index{OID: 1, Name: "t_a_idx", KeyColumns: []string{"a"}, Parent: root, Root: root}
	p := &tableParts{table: &Table{Schema: "s", Name: "t"}, indexes: []*Index{plain}}
	if got := sc.attachedIndexStatements(p, plain, "s.t"); got != nil {
		t.Errorf("an index as made: %q", got)
	}
	// Another index the server names alike may have taken the name.
	p.indexes = append(p.indexes, &Index{Name: "mine", KeyColumns: []string{"a"}})
	if got := sc.attachedIndexStatements(p, plain, "s.t"); len(got) != 1 || !strings.HasPrefix(got[0], "DO $$\nDECLARE") {
		t.Errorf("a name that may be taken: %q", got)
	}
	// So may one whose name is not certain, on an expression, but not one of
	// the table's own, made under its name, nor a key's, which ends otherwise.
	expr := &Index{Name: "mine", KeyColumns: []string{"lower(b)"}, Parent: root, Root: root}
	p.indexes[1] = expr
	if got := sc.attachedIndexStatements(p, plain, "s.t"); len(got) != 1 || !strings.HasPrefix(got[0], "DO $$\nDECLARE") {
		t.Errorf("a name that an index on an expression may take: %q", got)
	}
	expr.Exclusion, expr.Constraint = true, "mine"
	if got := sc.attachedIndexStatements(p, plain, "s.t"); got != nil {
		t.Errorf("beside an exclusion constraint's: %q", got)
	}
	p.indexes[1] = &Index{Name: "mine", KeyColumns: []string{"lower(b)"}}
	if got := sc.attachedIndexStatements(p, plain, "s.t"); got != nil {
		t.Errorf("beside an index of the table's own: %q", got)
	}
	full := &Index{OID: 2, Name: "I i", Constraint: "I i", Tablespace: "f s", Comment: "ix", Clustered: true, ReplicaIdentity: true,
		ColumnStatistics: []IndexColumnStatistics{{2, 7}}, Parent: ObjectName{"s", "mid"}, Root: root}
	p.constraints = []*Constraint{{Name: "I i", Comment: "co"}}
	p.attached = map[OID]attachedChange{2: {true, "(fillfactor = '50')", "(b)", false}}
	got := sc.attachedIndexStatements(p, full, "s.t")
	want := []string{`ALTER INDEX s."I i" SET TABLESPACE "f s"`, `ALTER INDEX s."I i" SET (fillfactor = '50')`, `ALTER INDEX s."I i" RESET (b)`,
		`ALTER INDEX s."I i" ALTER COLUMN 2 SET STATISTICS 7`, `ALTER TABLE s.t CLUSTER ON "I i"`,
		`ALTER TABLE ONLY s.t REPLICA IDENTITY USING INDEX "I i"`, `COMMENT ON INDEX s."I i" IS 'ix'`, `COMMENT ON CONSTRAINT "I i" ON s.t IS 'co'`}
	if len(got) == 0 || !slices.Equal(got[1:], want) {
		t.Fatalf("got\n%s\nwant a rename and\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for _, w := range []string{`'"S s"."it''s"'::pg_catalog.regclass`, `to_regclass('s."I i"')`, `made, 'I i')`} {
		if !strings.Contains(got[0], w) {
			t.Errorf("no %s in\n%s", w, got[0])
		}
	}
	full.Tablespace = ""
	if got := sc.attachedIndexStatements(p, full, "s.t"); !strings.Contains(got[1], "d.dattablespace") {
		t.Errorf("back to the default tablespace: %s", got[1])
	}
	// A constraint of the table's own makes its index under its name.
	p.constraints[0].IsLocal = true
	if p.madeWithParent(full) || !p.madeWithParent(plain) {
		t.Error("madeWithParent: want the plain one alone")
	}
}

// A partitioned partition's indexes are made anew, all of them and unnamed,
// when one has storage parameters of its own.
func TestRemakeAttached(t *testing.T) {
	server := &Server{version: PostgreSQL18 + 5}
	sc := &Scripter{opts: ScriptOptions{SchemaQualify: true, IfNotExists: true}, db: &Database{server: server}}
	root := func(n string) ObjectName { return ObjectName{"s", n} }
	p := &tableParts{table: &Table{Schema: "s", Name: "m", Parents: []ObjectName{{"s", "p"}}, PartitionBound: "FOR VALUES IN ('a')", Kind: RelationPartitionedTable},
		indexes: []*Index{
			{OID: 1, Name: "on only", Unique: true, Definition: `CREATE UNIQUE INDEX "on only" ON ONLY s.m USING btree (k) WITH (fillfactor='50')`, Tablespace: "x", Parent: root("a"), Root: root("a")},
			{OID: 2, Name: "pk", Constraint: "pk", Parent: root("b"), Root: root("b")},
			{OID: 3, Name: "ex", Constraint: "ex", Exclusion: true, Tablespace: "x", Parent: root("c"), Root: root("c")},
			{OID: 4, Name: "own", Definition: "CREATE INDEX own ON ONLY s.m USING btree (v)"},
		},
		constraints: []*Constraint{{Name: "pk", Definition: "PRIMARY KEY (k)"}, {Name: "ex", Definition: "EXCLUDE USING gist (k WITH =) WHERE ((k > 0)) DEFERRABLE"}},
		attached:    map[OID]attachedChange{}}
	if got := sc.remakeAttached(p, "s.m"); got != "" {
		t.Errorf("nothing to remake: %s", got)
	}
	p.attached[1] = attachedChange{remake: true}
	got := sc.remakeAttached(p, "s.m")
	for _, w := range []string{
		`('s.a', 'CREATE UNIQUE INDEX ON s.m USING btree (k) WITH (fillfactor=''50'') TABLESPACE x'),`,
		`('s.b', 'ALTER TABLE s.m ADD PRIMARY KEY (k)'),`,
		`('s.c', 'ALTER TABLE s.m ADD EXCLUDE USING gist (k WITH =) USING INDEX TABLESPACE x WHERE ((k > 0)) DEFERRABLE')` + "\n    )",
		"ALTER TABLE s.p DETACH PARTITION s.m;", "ALTER TABLE s.p ATTACH PARTITION s.m FOR VALUES IN ('a');",
	} {
		if !strings.Contains(got, w) {
			t.Errorf("no %s in\n%s", w, got)
		}
	}
	// One that attaches no exclusion constraint makes its own.
	server.version = PostgreSQL18 + 4
	if got, w := sc.remakeAttached(p, "s.m"), `ADD PRIMARY KEY (k)'),`+"\n        ('s.c', NULL)\n    )"; !strings.Contains(got, w) {
		t.Errorf("no %s in\n%s", w, got)
	}
}

// A partition's own keys like an index attached to one of its parent's come
// last where that index, a copy or a key of its own, is not made before them.
func TestLastKeys(t *testing.T) {
	up := ObjectName{Schema: "s", Name: "up"}
	parts := func(reordered, local bool) *tableParts {
		key := func(name string, parent ObjectName, columns ...string) *Index {
			return &Index{Name: name, Constraint: name, Unique: true, KeyColumns: columns, Parent: parent}
		}
		p := &tableParts{table: &Table{Name: "t", IsPartition: true, Parents: []ObjectName{up}, PartitionBound: "DEFAULT"},
			columns: []*Column{{Name: "a", Type: "integer", Inherited: &InheritedColumn{Number: 1}}, {Name: "b", Type: "integer", Inherited: &InheritedColumn{Number: 2}}},
			indexes: []*Index{key("a_own", ObjectName{}, "a"), key("attached", up, "a"), key("other", ObjectName{}, "b"), key("wide", ObjectName{}, "a", "b"),
				{Name: "plain", Unique: true, KeyColumns: []string{"a"}, Definition: "CREATE UNIQUE INDEX plain ON t USING btree (a)"}}}
		if reordered {
			slices.Reverse(p.columns)
		}
		for _, i := range p.indexes[:4] {
			p.constraints = append(p.constraints, &Constraint{Name: i.Name, Kind: ConstraintUnique, Columns: i.KeyColumns,
				IsLocal: i.Name != "attached" || local, Validated: true, Definition: "UNIQUE (x)"})
		}
		return p
	}
	for _, tc := range []struct {
		reordered, local bool
		want             []string
	}{{true, false, []string{"a_own"}}, {false, true, []string{"a_own"}}, {true, true, []string{"a_own"}}, {false, false, nil}} {
		p := parts(tc.reordered, tc.local)
		p.last = p.lastKeys()
		if !slices.Equal(p.last, tc.want) {
			t.Errorf("%+v: got %q", tc, p.last)
		}
		if !tc.reordered && !tc.local { // made apart for a foreign key's name
			p.keyCopies = []*Constraint{{Name: "fk", Kind: ConstraintForeignKey}}
			if got := p.lastKeys(); !slices.Equal(got, []string{"a_own"}) {
				t.Errorf("beside a renamed copy of a foreign key: got %q", got)
			}
		}
		if !tc.local {
			continue
		}
		sc := &Scripter{opts: DefaultScriptOptions(), db: &Database{server: &Server{}}}
		order := []string{"CONSTRAINT attached", "ATTACH PARTITION", "'freed '", "ADD CONSTRAINT a_own"}
		for range 2 {
			script, err := sc.tableScript(p)
			if err != nil {
				t.Fatal(err)
			}
			last := -1
			for _, w := range order {
				at := strings.Index(script, w)
				if at <= last || strings.Count(script, w) != 1 {
					t.Errorf("%+v: %s: missing, repeated or out of order in\n%s", tc, w, script)
				}
				last = at
			}
			// A database's script has the indexes as items of their own, and
			// only a partition in another order is attached there.
			p.indexes = nil
			if !tc.reordered {
				order = []string{"PARTITION OF", "CONSTRAINT attached", "ADD CONSTRAINT a_own"}
			}
		}
	}
}

// Where a partition's indexes are made anew, its own keys like one of them are
// added after that, under names free by then; in a database's script by an item
// of their own, with all that the key has.
func TestRemadeKeys(t *testing.T) {
	up := ObjectName{Schema: "s", Name: "up"}
	parts := func(remake bool) *tableParts {
		p := &tableParts{table: &Table{OID: 30000, Schema: "s", Name: "t", Kind: RelationPartitionedTable, IsPartition: true,
			Parents: []ObjectName{{"s", "p"}}, PartitionBound: "DEFAULT", PrivilegesDefault: true},
			attached: map[OID]attachedChange{1: {remake: remake}}}
		for k, x := range []struct {
			name, column string
			parent       ObjectName
		}{{"copy", "a", up}, {"plain copy", "b", up}, {"t_a_key", "a", ObjectName{}}, {"b_own", "b", ObjectName{}}, {"other", "c", ObjectName{}}} {
			oid := OID(k + 1)
			p.indexes = append(p.indexes, &Index{OID: oid, Name: x.name, Constraint: x.name, Unique: true, Valid: true, KeyColumns: []string{x.column},
				Parent: x.parent, Root: x.parent, ReplicaIdentity: x.name == "b_own", Comment: map[string]string{"b_own": "ix"}[x.name]})
			p.constraints = append(p.constraints, &Constraint{OID: 100 + oid, Name: x.name, Kind: ConstraintUnique, Columns: []string{x.column},
				IsLocal: x.parent.Name == "", Validated: true, Definition: "UNIQUE (" + x.column + ")", Comment: map[string]string{"b_own": "co"}[x.name]})
		}
		p.setKeys()
		return p
	}
	if p := parts(false); p.remade != nil || !slices.Equal(p.late, []string{"t_a_key"}) {
		t.Errorf("nothing made anew: remade %q, late %q", p.remade, p.late)
	}
	p := parts(true)
	if want := []string{"t_a_key", "b_own"}; !slices.Equal(p.remade, want) || len(p.late) != 0 {
		t.Fatalf("remade %q, late %q, want %q and none", p.remade, p.late, want)
	}
	sc := &Scripter{opts: DefaultScriptOptions(), db: &Database{server: &Server{}}}
	inOrder := func(script string, order ...string) {
		t.Helper()
		last := -1
		for _, w := range order {
			at := strings.Index(script, w)
			if at <= last || strings.Count(script, w) != 1 {
				t.Errorf("%s: missing, repeated or out of order in\n%s", w, script)
			}
			last = at
		}
	}
	script, err := sc.tableScript(p)
	if err != nil {
		t.Fatal(err)
	}
	inOrder(script, "CONSTRAINT other", "DETACH PARTITION", "made, 'plain copy')", "ADD CONSTRAINT t_a_key", "ADD CONSTRAINT b_own",
		"REPLICA IDENTITY USING INDEX b_own", "COMMENT ON CONSTRAINT b_own", "COMMENT ON INDEX s.b_own")

	b := fakeScript()
	b.sc.db.server = &Server{}
	b.addTable(p)
	b.linkAttached()
	b.linkPartitionIndexes()
	table, key, remake := b.byAddr[addr("pg_class", 30000)], b.byAddr[addr("pg_constraint", 104)], b.remakes["s.t"].item
	if key == table || b.g.needs[key][remake] == nil || b.g.needs[key][b.indexStates[addr("pg_class", 2)]] == nil {
		t.Fatalf("the key's item %d needs %v; the table is %d, the indexes are made anew by %d", key, b.g.needs[key], table, remake)
	}
	if script, err = b.g.items[table].gen(); err != nil || strings.Contains(script, "b_own") || strings.Contains(script, "t_a_key") {
		t.Errorf("the table's item: %v\n%s", err, script)
	}
	if script, err = b.g.items[key].gen(); err != nil {
		t.Fatal(err)
	}
	inOrder(script, "ADD CONSTRAINT b_own", "COMMENT ON CONSTRAINT b_own", "REPLICA IDENTITY USING INDEX b_own", "COMMENT ON INDEX s.b_own")
	for _, n := range b.named {
		if want := map[string]int{"other": table, "b_own": key, "t_a_key": b.byAddr[addr("pg_constraint", 103)]}[n.name]; n.item != want {
			t.Errorf("%s is made by item %d, want %d", n.name, n.item, want)
		}
	}
}

// A key of the partition's own attached to a plain index above is added after
// the indexes made anew too, and before the index it is attached to.
func TestRemadeAttachedKey(t *testing.T) {
	index := func(oid OID, name, constraint, parent string) *Index {
		x := &Index{OID: oid, Name: name, Constraint: constraint, Unique: true, Valid: true, KeyColumns: []string{"a"},
			Definition: "CREATE UNIQUE INDEX " + name + " ON ONLY s.t USING btree (a)"}
		if parent != "" {
			x.Parent, x.Root = ObjectName{"s", parent}, ObjectName{"s", parent}
		}
		return x
	}
	// The copy has the name the server gives it, and so no item of its own.
	build := func(remake bool) (b *dbScript, table, top int) {
		p := &tableParts{table: &Table{OID: 30000, Schema: "s", Name: "t", Kind: RelationPartitionedTable, IsPartition: true,
			Parents: []ObjectName{{"s", "p"}}, PartitionBound: "DEFAULT", PrivilegesDefault: true},
			attached: map[OID]attachedChange{1: {remake: remake}},
			indexes:  []*Index{index(1, "copy", "", "first"), index(2, "held", "held", "top")},
			constraints: []*Constraint{{OID: 102, Name: "held", Kind: ConstraintUnique, Columns: []string{"a"}, IsLocal: true,
				Validated: true, Definition: "UNIQUE (a)"}}}
		p.indexes[0].Name = defaultIndexName("t", p.indexes[0])
		p.setKeys()
		b = fakeScript()
		b.sc.db.server = &Server{}
		b.addTable(p)
		b.addTable(&tableParts{table: &Table{OID: 30010, Schema: "s", Name: "p", Kind: RelationPartitionedTable, PrivilegesDefault: true},
			indexes: []*Index{index(3, "first", "", ""), index(4, "top", "", "")}})
		b.owner[addr("pg_class", 1)], b.owner[addr("pg_class", 2)] = addr("pg_class", 3), addr("pg_class", 4)
		b.linkAttached()
		b.linkPartitionIndexes()
		return b, b.byAddr[addr("pg_class", 30000)], b.byAddr[addr("pg_class", 4)]
	}
	b, table, top := build(false)
	if _, ok := b.byAddr[addr("pg_constraint", 102)]; ok || b.g.needs[top][table] == nil {
		t.Errorf("nothing made anew: the index above needs %v, the table is %d", b.g.needs[top], table)
	}
	b, table, top = build(true)
	key, ok := b.byAddr[addr("pg_constraint", 102)]
	if !ok {
		t.Fatal("the key has no item of its own")
	}
	if remake := b.remakes["s.t"].item; b.g.needs[key][remake] == nil || b.g.needs[top][key] == nil || b.g.needs[top][table] != nil {
		t.Errorf("the key's item %d needs %v, the index above %v; the table is %d, the indexes are made anew by %d",
			key, b.g.needs[key], b.g.needs[top], table, remake)
	}
	if script, err := b.g.items[table].gen(); err != nil || strings.Contains(script, "held") {
		t.Errorf("the table's item: %v\n%s", err, script)
	}
	if script, err := b.g.items[key].gen(); err != nil || !strings.Contains(script, "ADD CONSTRAINT held UNIQUE (a)") {
		t.Errorf("the key's item: %v\n%s", err, script)
	}
}

// A partition's own key is late where the server may give its name to an index
// made with the parent's, and only there.
func TestLateKeys(t *testing.T) {
	up := ObjectName{Schema: "s", Name: "up"}
	copied := func(name, constraint, column string) *Index {
		return &Index{Name: name, Constraint: constraint, KeyColumns: []string{column}, Parent: up}
	}
	one := []*Index{copied("x", "x", "a")}
	two := append(one, copied("y", "y", "a"))
	for _, tc := range []struct {
		key     string
		indexes []*Index
		want    bool
	}{
		{"t_a_key", one, true},
		{"t_a_key1", one, false},
		{"t_a_key1", two, true},
		{"t_b_key", two, false},
		{"t_a_idx", one, false},
		{"t_a_idx", []*Index{copied("x", "", "a")}, true},
		{"t_pkey", []*Index{{Name: "x", Constraint: "x", Primary: true, KeyColumns: []string{"a"}, Parent: up}}, true},
		{"t_A_key2", []*Index{copied("x", "x", `"A"`)}, true},
		{"mine", []*Index{copied("x", "x", `"A"`)}, false},
		{"t_a_key", []*Index{{Name: "x", Constraint: "x", KeyColumns: []string{"a"}}}, false}, // no copy
	} {
		p := &tableParts{table: &Table{Name: "t", IsPartition: true},
			constraints: []*Constraint{{Name: tc.key, Kind: ConstraintUnique, IsLocal: true, Validated: true}},
			indexes:     append([]*Index{{Name: tc.key, Constraint: tc.key, KeyColumns: []string{"a"}}}, tc.indexes...)}
		if got := len(p.lateKeys()) == 1; got != tc.want {
			t.Errorf("%s beside %+v: late %v, want %v", tc.key, *tc.indexes[0], got, tc.want)
		}
		p.late = p.lateKeys()
		if alone := p.standalone(); alone.addedKey(alone.constraints[0]) {
			t.Errorf("%s: late in a table to attach", tc.key)
		}
		p.table.IsPartition = false
		if got := p.lateKeys(); got != nil {
			t.Errorf("%s: late %q in a table that is no partition", tc.key, got)
		}
	}
	// The copy itself, under the server's name, stays as it is made.
	p := &tableParts{table: &Table{Name: "t", IsPartition: true}, indexes: []*Index{copied("t_a_key", "t_a_key", "a")}}
	if got := p.lateKeys(); got != nil {
		t.Errorf("a copy is late: %q", got)
	}
}

// A key of a partition's own attached to a plain index and like another attached
// one: the partition's script makes every attached index, once and under its
// name, before ATTACH PARTITION, and none anew.
func TestAttachedFirst(t *testing.T) {
	up := func(name string) ObjectName { return ObjectName{Schema: "s", Name: name} }
	parts := func(copied string) *tableParts {
		p := &tableParts{table: &Table{Schema: "s", Name: "t", Kind: RelationPartitionedTable, PartitionKey: "LIST (a)", IsPartition: true,
			Parents: []ObjectName{up("p")}, PartitionBound: "DEFAULT"},
			columns: []*Column{{Name: "a", Type: "integer", Inherited: &InheritedColumn{Number: 1}}}}
		for i, k := range []struct {
			name, column string
			parent       ObjectName
		}{{"a_free", "a", ObjectName{}}, {"b_copy", copied, up("pk")}, {"c_own", "a", up("pi")}} {
			p.indexes = append(p.indexes, &Index{OID: OID(i + 1), Name: k.name, Constraint: k.name, Unique: true, KeyColumns: []string{k.column}, Parent: k.parent, Root: k.parent})
			p.constraints = append(p.constraints, &Constraint{Name: k.name, Kind: ConstraintUnique, Columns: []string{k.column},
				IsLocal: k.name != "b_copy", Validated: true, Definition: "UNIQUE (" + k.column + ")"})
		}
		p.indexes = append(p.indexes, &Index{OID: 9, Name: "plain", Parent: up("pp"), Root: up("pp"), KeyColumns: []string{"a"}, Definition: "CREATE INDEX plain ON ONLY s.t USING btree (a)"})
		p.attached = map[OID]attachedChange{2: {remake: true}}
		p.setKeys()
		return p
	}
	sc := &Scripter{opts: DefaultScriptOptions(), db: &Database{server: &Server{}}}
	p := parts("a")
	p.remade = append(p.remade, "c_own") // however it is sorted, it is made once
	script, err := sc.tableScript(p)
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, w := range []string{"CREATE TABLE s.t", "('s.pk', 'ALTER TABLE s.t ADD CONSTRAINT b_copy UNIQUE (a)')", "('s.pi', 'ALTER TABLE s.t ADD CONSTRAINT c_own UNIQUE (a)')",
		"('s.pp', 'CREATE INDEX plain ON s.t USING btree (a)')", "ATTACH PARTITION", "ADD CONSTRAINT a_free"} {
		at := strings.Index(script, w)
		if at <= last || strings.Count(script, w) != 1 {
			t.Errorf("%s: missing, repeated or out of order in\n%s", w, script)
		}
		last = at
	}
	if strings.Contains(script, "DETACH") || strings.Count(script, "CONSTRAINT c_own") != 1 {
		t.Errorf("made anew or twice:\n%s", script)
	}

	// An exclusion constraint too, in its tablespace, where the server attaches
	// one; one that does not makes its own.
	for version, want := range map[ServerVersion]int{PostgreSQL18 + 5: 1, PostgreSQL18 + 4: 0} {
		p = parts("a")
		p.table.db = &Database{server: &Server{version: version}}
		p.indexes = append(p.indexes, &Index{OID: 10, Name: "x", Constraint: "x", Exclusion: true, KeyColumns: []string{"a"}, Parent: up("px"), Root: up("px"), Tablespace: "T s"})
		p.constraints = append(p.constraints, &Constraint{Name: "x", Kind: ConstraintExclusion, Columns: []string{"a"}, Validated: true, Deferrable: true,
			Definition: "EXCLUDE USING btree (a WITH =) WITH (fillfactor='60') DEFERRABLE"})
		if script, err = sc.tableScript(p); err != nil {
			t.Fatal(err)
		}
		before, _, _ := strings.Cut(script, "ATTACH PARTITION")
		w := `('s.px', 'ALTER TABLE s.t ADD CONSTRAINT x EXCLUDE USING btree (a WITH =) WITH (fillfactor=''60'') USING INDEX TABLESPACE "T s" DEFERRABLE')`
		if strings.Count(before, w) != want || strings.Count(script, "EXCLUDE") != want {
			t.Errorf("%s: want %d of %s before ATTACH PARTITION in\n%s", version, want, w, script)
		}
	}

	// Unlike the copy, the key is added as any other.
	p = parts("b")
	p.attached = nil
	if script, err = sc.tableScript(p); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "\nALTER TABLE s.t ADD CONSTRAINT c_own UNIQUE (a);") || strings.Contains(script, "v.make") {
		t.Errorf("a key unlike the copy:\n%s", script)
	}
}
