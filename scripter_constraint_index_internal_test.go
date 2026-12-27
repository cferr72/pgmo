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
	if got := sc.copyIndexStatements("s", []copyIndex{index("s", "t", "t_a_key"), index("o", "t", "t_a_key")}, false); got != nil {
		t.Errorf("indexes as made: %q", got)
	}
	here, there := index("s", "t", "mine"), index("O o", "t", "mine")
	here.comment, there.comment = "here", "there"
	there.index.ReplicaIdentity = true
	got := slices.DeleteFunc(sc.copyIndexStatements("s", []copyIndex{here, there}, false), func(s string) bool { return strings.HasPrefix(s, "DO ") })
	want := []string{`COMMENT ON CONSTRAINT mine ON t IS 'here'`,
		`ALTER TABLE ONLY "O o".t REPLICA IDENTITY USING INDEX mine`, `COMMENT ON CONSTRAINT mine ON "O o".t IS 'there'`}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	long := strings.Repeat("t", 60)
	name := defaultIndexName(long+"1", here.index)
	got = sc.copyIndexStatements("s", []copyIndex{index("s", long+"1", name), index("s", long+"2", name+"1")}, false)
	if len(got) != 2 || !strings.Contains(got[0], "to_regclass('"+name+"')") || !strings.Contains(got[1], "to_regclass('"+name+"1')") {
		t.Errorf("names given twice: %q", got)
	}
	// The server cuts é's table to the same name, which pgmo does not tell: that
	// index may take the other's name until it is renamed. Not in another schema.
	for schema, want := range map[string]int{"s": 2, "o": 1} {
		got = sc.copyIndexStatements("s", []copyIndex{index(schema, long+"é", "mine"), index("s", long+"1", name)}, false)
		if len(got) != want || want == 2 && !strings.Contains(got[1], "to_regclass('"+name+"')") {
			t.Errorf("beside a name not certain in %s: %q", schema, got)
		}
	}
}

// The key is added to each table alone, under the copies' names and with its
// own definition, and each index attached to the one right above it; what the
// copies have of their own follows without a rename.
func TestAddKeyApart(t *testing.T) {
	sc := &Scripter{opts: ScriptOptions{IncludeComments: true}}
	index := func(schema, table, name string, parent ObjectName) copyIndex {
		return copyIndex{table: &Table{Schema: schema, Name: table},
			index: &Index{Name: name, Constraint: name, KeyColumns: []string{"a"}, Parent: parent, Root: ObjectName{"s", "k"}}}
	}
	copies := []copyIndex{index("s", "mid", "M m", ObjectName{"s", "k"}), index("O o", "t", "t_a_key", ObjectName{"s", "M m"}),
		index("s", "deep", "d", ObjectName{"O o", "t_a_key"})}
	copies[1].comment = "there"
	got := append(sc.opts.addKeyApart("s", "p", &Constraint{Name: "k", Definition: "UNIQUE (a)"}, copies), sc.copyIndexStatements("s", copies, true)...)
	want := []string{
		`ALTER TABLE ONLY p ADD CONSTRAINT k UNIQUE (a)`,
		`ALTER TABLE ONLY mid ADD CONSTRAINT "M m" UNIQUE (a)`,
		`ALTER INDEX k ATTACH PARTITION "M m"`,
		`ALTER TABLE ONLY "O o".t ADD CONSTRAINT t_a_key UNIQUE (a)`,
		`ALTER INDEX "M m" ATTACH PARTITION "O o".t_a_key`,
		`ALTER TABLE ONLY deep ADD CONSTRAINT d UNIQUE (a)`,
		`ALTER INDEX "O o".t_a_key ATTACH PARTITION d`,
		`COMMENT ON CONSTRAINT t_a_key ON "O o".t IS 'there'`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A plain index is created on each table alone, as its own definition has it,
// and attached to the one right above it, with what the definition leaves out.
func TestCreateIndexApart(t *testing.T) {
	sc := &Scripter{opts: ScriptOptions{IncludeComments: true, IfNotExists: true}}
	copies := []copyIndex{
		{table: &Table{Schema: "s", Name: "mid"}, index: &Index{Name: "M m", Definition: `CREATE INDEX "M m" ON ONLY mid USING btree (a)`,
			Parent: ObjectName{"s", "i"}, Comment: "here"}},
		{table: &Table{Schema: "O o", Name: "t"}, index: &Index{Name: "t_a_idx", Definition: `CREATE INDEX t_a_idx ON "O o".t USING btree (a) WITH (fillfactor='50')`,
			Parent: ObjectName{"s", "M m"}, Tablespace: "ts", Clustered: true, ColumnStatistics: []IndexColumnStatistics{{Column: 1, Target: 7}}}},
	}
	got := slices.DeleteFunc(sc.createIndexApart("s", "p", &Index{Name: "i", Definition: "CREATE INDEX i ON ONLY p USING btree (a)"}, copies),
		func(s string) bool { return s == "" })
	want := []string{
		`CREATE INDEX IF NOT EXISTS i ON ONLY p USING btree (a)`,
		`CREATE INDEX IF NOT EXISTS "M m" ON ONLY mid USING btree (a)`,
		`ALTER INDEX i ATTACH PARTITION "M m"`,
		`COMMENT ON INDEX "M m" IS 'here'`,
		`CREATE INDEX IF NOT EXISTS t_a_idx ON "O o".t USING btree (a) WITH (fillfactor='50') TABLESPACE ts`,
		`ALTER INDEX "M m" ATTACH PARTITION "O o".t_a_idx`,
		`ALTER TABLE "O o".t CLUSTER ON t_a_idx`,
		`ALTER INDEX "O o".t_a_idx ALTER COLUMN 1 SET STATISTICS 7`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The keys attached to a plain index are added back with what their definition
// leaves out.
func TestAttachedKeys(t *testing.T) {
	sc := &Scripter{opts: ScriptOptions{IncludeComments: true}}
	index := func(name, parent string) *Index {
		return &Index{Name: name, Parent: ObjectName{"s", parent}, Constraint: name}
	}
	plain := index("plain", "i")
	plain.Constraint, plain.Definition = "", "CREATE UNIQUE INDEX plain ON ONLY q USING btree (a)"
	copies := []copyIndex{
		{table: &Table{Schema: "s", Name: "mid"}, partitioned: true, index: index("M m", "i"), key: &Constraint{Name: "M m", Definition: "PRIMARY KEY (a)", Comment: "here"}},
		{table: &Table{Schema: "s", Name: "q"}, partitioned: true, index: plain},
		{table: &Table{Schema: "s", Name: "low"}, index: index("low_pkey", "M m"), key: &Constraint{Name: "low_pkey", Definition: "PRIMARY KEY (a)"}},
		{table: &Table{Schema: "O o", Name: "t"}, index: index("k", "plain"), key: &Constraint{Name: "k", Definition: "UNIQUE (a) DEFERRABLE"}},
	}
	got := slices.DeleteFunc(sc.createIndexApart("s", "p", &Index{Name: "i", Definition: "CREATE UNIQUE INDEX i ON ONLY p USING btree (a)"}, copies),
		func(s string) bool { return s == "" })
	want := []string{
		`CREATE UNIQUE INDEX i ON ONLY p USING btree (a)`,
		`ALTER TABLE ONLY mid ADD CONSTRAINT "M m" PRIMARY KEY (a)`,
		`ALTER INDEX i ATTACH PARTITION "M m"`,
		`COMMENT ON CONSTRAINT "M m" ON mid IS 'here'`,
		`CREATE UNIQUE INDEX plain ON ONLY q USING btree (a)`,
		`ALTER INDEX i ATTACH PARTITION plain`,
		`ALTER TABLE ONLY low ADD CONSTRAINT low_pkey PRIMARY KEY (a)`,
		`ALTER INDEX "M m" ATTACH PARTITION low_pkey`,
		`ALTER TABLE ONLY "O o".t ADD CONSTRAINT k UNIQUE (a) DEFERRABLE`,
		`ALTER INDEX plain ATTACH PARTITION "O o".k`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAttachesExclusions(t *testing.T) {
	for num, want := range map[ServerVersion]bool{170010: false, 170011: true, 180000: false, 180004: false, 180005: true, 190000: true} {
		if got := attachesExclusions(num); got != want {
			t.Errorf("%s: %v, want %v", num, got, want)
		}
	}
}

func TestIndexKeys(t *testing.T) {
	for def, want := range map[string]string{
		`CREATE INDEX i ON ONLY s.p USING btree (a, b)`:                                         `USING btree (a, b)`,
		`CREATE INDEX "USING x" ON p1 USING btree (a DESC) WITH (fillfactor='50')`:              `USING btree (a DESC)`,
		`CREATE INDEX i ON p USING btree (a) INCLUDE (b) NULLS NOT DISTINCT WHERE (b > 0)`:      `USING btree (a) INCLUDE (b) NULLS NOT DISTINCT`,
		`CREATE INDEX i ON p USING gin (a gin_x) WITH (fastupdate='off') WHERE (a IS NOT NULL)`: `USING gin (a gin_x)`,
	} {
		if got := indexKeys(def); got != want {
			t.Errorf("%s: got %q, want %q", def, got, want)
		}
	}
}

func TestSetCopyChanges(t *testing.T) {
	fill := func(v string) []ParameterSetting { return []ParameterSetting{{Name: "fillfactor", Value: v}} }
	copies := []copyIndex{
		{table: &Table{Schema: "s", Name: "mid"}, partitioned: true, index: &Index{Name: "m", Parent: ObjectName{"s", "i"}, Options: fill("60")}},
		{table: &Table{Schema: "s", Name: "t1"}, index: &Index{Name: "t1i", Parent: ObjectName{"s", "i"}, Options: fill("80")}},
		{table: &Table{Schema: "s", Name: "low"}, partitioned: true, index: &Index{Name: "l", Parent: ObjectName{"s", "m"}, Options: fill("60")}},
		{table: &Table{Schema: "s", Name: "t2"}, index: &Index{Name: "t2i", Parent: ObjectName{"s", "l"}, Options: fill("60"), Tablespace: "ts"}},
		{table: &Table{Schema: "s", Name: "own"}, partitioned: true, index: &Index{Name: "o", Parent: ObjectName{"s", "m"}, Options: fill("80")}},
	}
	if err := setCopyChanges(ObjectName{"s", "i"}, indexSettings{parent: true, options: fill("80")}, copies); err != nil {
		t.Fatal(err)
	}
	want := []attachedChange{{remake: true}, {}, {}, {tablespace: true, set: "(fillfactor = '60')"}, {remake: true}}
	for k, x := range copies {
		if x.change != want[k] {
			t.Errorf("%s: got %+v, want %+v", x.index.Name, x.change, want[k])
		}
	}
}
