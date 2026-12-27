package pgmo

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// graphItems are items named by label, ranked as given, with a gen
// writing the label.
func graphItems(specs ...struct {
	label string
	rank  int
}) *orderGraph {
	g := &orderGraph{}
	for _, s := range specs {
		lb := s.label
		g.addItem(item(ScriptedFunction, s.rank, "s", lb, lb, lb, func() (string, error) { return lb + "\n", nil }))
	}
	return g
}

type spec = struct {
	label string
	rank  int
}

func labels(g *orderGraph, order []int) []string {
	out := make([]string, len(order))
	for k, i := range order {
		out[k] = g.items[i].obj.Label
	}
	return out
}

func noDetach(*dbItem, []orderPart) *dbItem { return nil }

// Ready items go by rank, then schema and name; each after what it needs.
func TestOrderGraphSortTies(t *testing.T) {
	g := graphItems(spec{"c", 1}, spec{"b", 1}, spec{"a", 2}, spec{"d", 0})
	g.add(3, 2, nil) // d needs a
	order, warnings := g.sort(noDetach)
	if got, want := labels(g, order), []string{"b", "c", "a", "d"}; !slices.Equal(got, want) {
		t.Errorf("order %q, want %q", got, want)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings %q", warnings)
	}
}

// A loop no repair applies to is broken at its lowest item, with a
// warning naming the need given up; items outside it wait as they should.
func TestOrderGraphBreaksLoop(t *testing.T) {
	g := graphItems(spec{"x", 0}, spec{"p", 1}, spec{"q", 1}, spec{"r", 1})
	g.add(0, 3, nil) // x needs r
	g.add(1, 2, nil) // p needs q
	g.add(2, 3, nil) // q needs r
	g.add(3, 1, nil) // r needs p
	order, warnings := g.sort(noDetach)
	// p first, then r (needing p), then x (rank 0) before q.
	if got, want := labels(g, order), []string{"p", "r", "x", "q"}; !slices.Equal(got, want) {
		t.Errorf("order %q, want %q", got, want)
	}
	if want := []string{"dependency loop broken: p needs q, which the script creates after it; the replay may fail there"}; !slices.Equal(warnings, want) {
		t.Errorf("warnings %q, want %q", warnings, want)
	}
}

// Default privileges and event triggers come after a loop's items too: what
// is created after them is given the privileges, or fires the trigger.
func TestOrderGraphLateItemsFollowLoops(t *testing.T) {
	g := graphItems(spec{"p", 1}, spec{"q", 1}, spec{"acl", rankDefaultPrivileges}, spec{"evt", rankEventTrigger})
	g.add(0, 1, nil)
	g.add(1, 0, nil)
	order, warnings := g.sort(noDetach)
	if got, want := labels(g, order), []string{"p", "q", "acl", "evt"}; !slices.Equal(got, want) {
		t.Errorf("order %q, want %q", got, want)
	}
	if len(warnings) != 1 {
		t.Errorf("warnings %q, want the loop's", warnings)
	}
}

// A table needing a function only through a detachable part, the function
// needing the table: the part is detached into an item after the function,
// with every need it had, and nothing is warned.
func TestOrderGraphDetaches(t *testing.T) {
	g := graphItems(spec{"table", rankTable}, spec{"f", rankFunction}, spec{"type", rankType})
	g.items[0].table = &tableItem{}
	def := orderPart{name: "a", detachable: true}
	g.add(0, 1, &def) // the table's default calls f
	g.add(0, 2, &def) // … and names type
	g.add(0, 2, nil)  // the table needs type itself too
	g.add(1, 0, nil)  // f reads the table
	var got []orderPart
	detach := func(it *dbItem, parts []orderPart) *dbItem {
		if it != g.items[0] {
			t.Errorf("detach %s", it.obj.Label)
		}
		got = parts
		return item(ScriptedDefault, rankDetached, "s", "a", "a", "default", statements("ALTER"))
	}
	order, warnings := g.sort(detach)
	if want := []string{"type", "table", "f", "default"}; !slices.Equal(labels(g, order), want) {
		t.Errorf("order %q, want %q", labels(g, order), want)
	}
	if !slices.Equal(got, []orderPart{def}) || len(warnings) != 0 {
		t.Errorf("detached %v, warnings %q", got, warnings)
	}
}

// A part that cannot be detached (a generated column's expression), a
// need of the table itself alongside the part's, or a detacher refusing:
// the loop is broken instead.
func TestOrderGraphDetachRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		part  orderPart
		whole bool
		ok    bool
	}{
		"generated": {orderPart{name: "g"}, false, true},
		"whole too": {orderPart{name: "a", detachable: true}, true, true},
		"refused":   {orderPart{name: "a", detachable: true}, false, false},
	} {
		g := graphItems(spec{"table", rankTable}, spec{"f", rankFunction})
		g.items[0].table = &tableItem{}
		g.add(0, 1, &tc.part)
		if tc.whole {
			g.add(0, 1, nil)
		}
		g.add(1, 0, nil)
		called := false
		_, warnings := g.sort(func(*dbItem, []orderPart) *dbItem {
			called = true
			if tc.ok {
				return item(ScriptedDefault, rankDetached, "s", "d", "d", "d", statements("x"))
			}
			return nil
		})
		if len(warnings) != 1 || len(g.items) != 2 {
			t.Errorf("%s: warnings %q, %d items", name, warnings, len(g.items))
		}
		if called != (name == "refused") {
			t.Errorf("%s: detacher called %v", name, called)
		}
	}
}

// fakeScript is a dbScript over items alone, as link and script see them.
func fakeScript() *dbScript {
	return &dbScript{sc: &Scripter{db: &Database{Name: "d"}, opts: DefaultScriptOptions()}, ctx: context.Background(),
		g: &orderGraph{}, byAddr: map[ObjectAddress]int{}, owner: map[ObjectAddress]ObjectAddress{},
		parts: map[ObjectAddress]orderPartRow{}, ownedBy: map[int]int{}, shells: map[int]int{}}
}

func addr(cat string, oid OID) ObjectAddress { return ObjectAddress{Catalog: cat, OID: oid} }

// link maps each edge's ends to items: a folded object to what it is part
// of, a part to its table with the part named, a base type's I/O function
// to its shell, a sequence's edge to its table to its OWNED BY, and an
// object no item creates to the needing item's unscripted list.
func TestLinkMapsEdges(t *testing.T) {
	b := fakeScript()
	tbl := b.put(addr("pg_class", 20000), item(ScriptedTable, rankTable, "s", "t", "t", "table s.t", nil))
	b.g.items[tbl].table = &tableItem{}
	fn := b.put(addr("pg_proc", 20001), item(ScriptedFunction, rankFunction, "s", "f", "f()", "function s.f()", nil))
	typ := b.put(addr("pg_type", 20002), item(ScriptedType, rankType, "s", "bt", "bt", "type s.bt", nil))
	shell := b.put(ObjectAddress{}, item(ScriptedShellType, rankShellType, "s", "bt", "bt", "shell type s.bt", nil))
	b.shells[typ] = shell
	io := b.put(addr("pg_proc", 20003), item(ScriptedFunction, rankFunction, "s", "bt_in", "bt_in(cstring)", "function s.bt_in(cstring)", nil))
	seq := b.put(addr("pg_class", 20004), item(ScriptedSequence, rankSequence, "s", "q", "q", "sequence s.q", nil))
	owned := b.put(ObjectAddress{}, item(ScriptedSequenceOwnedBy, rankOwnedBy, "s", "q", "q", "sequence s.q owned by", nil))
	b.ownedBy[seq] = owned
	idx := b.put(addr("pg_class", 20005), item(ScriptedIndex, rankIndex, "s", "i", "i", "index s.i", nil))
	state := b.put(ObjectAddress{}, item(ScriptedIndex, rankIndex, "s", "a", "a", "index s.a", nil))
	b.indexStates = map[ObjectAddress]int{addr("pg_class", 20012): state}
	b.g.items[state].obj.Table = "low"
	mid := b.put(ObjectAddress{}, item(ScriptedIndex, rankIndex, "s", "", "mid", "indexes of s.mid", nil))
	top := b.put(ObjectAddress{}, item(ScriptedIndex, rankIndex, "s", "", "top", "indexes of s.top", nil))
	b.partitionOf = map[string]string{"s.low": "s.mid", "s.mid": "s.top", "s.top": "s.t"}
	b.remakes = map[string]indexRemake{"s.mid": {item: mid}, "s.top": {item: top, indexes: []ObjectAddress{addr("pg_class", 20012)}}}

	edges := []orderEdgeRow{
		{addr("pg_type", 20010), addr("pg_class", 20000), "i"},       // t's rowtype
		{addr("pg_type", 20011), addr("pg_type", 20010), "i"},        // its array
		{addr("pg_class", 20012), addr("pg_class", 20005), "P"},      // a partition's index
		{addr("pg_attrdef", 20020), addr("pg_proc", 20001), "n"},     // t's default calls f
		{addr("pg_constraint", 20021), addr("pg_proc", 20001), "n"},  // t's CHECK calls f
		{addr("pg_constraint", 20022), addr("pg_type", 20002), "n"},  // a constraint that is no CHECK: not detachable
		{addr("pg_attrdef", 20023), addr("pg_type", 20002), "n"},     // a generated column's expression: not detachable
		{addr("pg_proc", 20001), addr("pg_type", 20011), "n"},        // f takes t[]: needs t
		{addr("pg_type", 20002), addr("pg_proc", 20003), "n"},        // bt's INPUT
		{addr("pg_proc", 20003), addr("pg_type", 20002), "n"},        // bt_in returns bt
		{addr("pg_class", 20000), addr("pg_type", 20002), "n"},       // t has a bt column
		{addr("pg_class", 20004), addr("pg_class", 20000), "a"},      // q owned by t
		{addr("pg_class", 20012), addr("pg_class", 20000), "S"},      // the partition index needs t
		{addr("pg_class", 20005), addr("pg_transform", 20030), "n"},  // i's transform
		{addr("pg_class", 20005), addr("pg_transform", 20030), "a"},  // twice
		{addr("pg_class", 20099), addr("pg_class", 20000), "n"},      // from nothing scripted
		{addr("pg_class", 20000), addr("pg_namespace", 2200), "n"},   // never read: below 16384
		{addr("pg_constraint", 20041), addr("pg_proc", 20001), "n"},  // a domain's constraint
		{addr("pg_constraint", 20042), addr("pg_class", 20000), "n"}, // a part naming its own table: dropped
	}
	b.fold(edges, []orderPartRow{
		{addr("pg_attrdef", 20020), addr("pg_class", 20000), "a", "d"},
		{addr("pg_constraint", 20021), addr("pg_class", 20000), "c1", "c"},
		{addr("pg_constraint", 20022), addr("pg_class", 20000), "g", "o"},
		{addr("pg_attrdef", 20023), addr("pg_class", 20000), "gc", "g"},
		{addr("pg_constraint", 20041), addr("pg_type", 20002), "dc", "c"},
		{addr("pg_constraint", 20042), addr("pg_class", 20000), "fk", "o"},
	})
	if err := b.link(edges); err != nil {
		t.Fatal(err)
	}
	need := func(from, to int) *orderWait { return b.g.needs[from][to] }
	if w := need(tbl, fn); w == nil || w.whole || !slices.Equal(w.parts, []orderPart{{name: "a", detachable: true}, {name: "c1", constraint: true, detachable: true}}) {
		t.Errorf("t → f = %+v, want the default and the CHECK, detachable", w)
	}
	if w := need(fn, tbl); w == nil || !w.whole {
		t.Errorf("f → t = %+v, want whole (through t's array type)", w)
	}
	if w := need(tbl, typ); w == nil || !w.whole || !slices.Equal(w.parts, []orderPart{{name: "g", constraint: true}, {name: "gc"}}) {
		t.Errorf("t → bt = %+v, want whole, the constraint's and the generated column's parts, none detachable", w)
	}
	if need(io, typ) != nil || need(io, shell) == nil || need(typ, io) == nil {
		t.Errorf("bt_in → bt %v, → shell %v, bt → bt_in %v: want the shell", need(io, typ), need(io, shell), need(typ, io))
	}
	if need(seq, tbl) != nil || need(owned, tbl) == nil {
		t.Errorf("q → t %v, owned by → t %v: want the OWNED BY", need(seq, tbl), need(owned, tbl))
	}
	if need(idx, tbl) == nil {
		t.Error("the partition's index folded into i: i → t missing")
	}
	if need(state, mid) == nil || need(state, top) == nil || need(mid, top) == nil || need(top, mid) != nil || need(top, idx) == nil {
		t.Error("indexes made anew: want i, then top's, then mid's, then the settings")
	}
	if need(state, idx) == nil {
		t.Error("the partition's index's settings do not wait for i")
	}
	if want := []ObjectAddress{addr("pg_transform", 20030)}; !slices.Equal(b.g.items[idx].unscripted, want) {
		t.Errorf("i unscripted = %v, want %v", b.g.items[idx].unscripted, want)
	}
	if need(typ, fn) == nil {
		t.Error("bt's constraint, a part of a type, → f missing")
	}
	for i, it := range b.g.items {
		if i != idx && len(it.unscripted) > 0 {
			t.Errorf("%s unscripted %v", it.obj.Label, it.unscripted)
		}
	}
}

// script writes the wanted items in order; an item failing with
// ErrUnsupported is a note, and so is everything needing it, excluded
// kinds included in the propagation; progress counts the wanted ones;
// another error ends the script.
func TestScriptQueue(t *testing.T) {
	b := fakeScript()
	gen := func(sql string) func() (string, error) { return func() (string, error) { return sql, nil } }
	a := b.put(ObjectAddress{}, item(ScriptedType, rankType, "s", "a", "a", "type s.a",
		func() (string, error) { return "", unsupportedf("pgmo: script type s.a: no") }))
	v := b.put(ObjectAddress{}, item(ScriptedView, rankView, "s", "v", "v", "view s.v", gen("CREATE VIEW v;\n")))
	w := b.put(ObjectAddress{}, item(ScriptedTable, rankTable, "s", "w", "w", "table s.w", gen("CREATE TABLE w;\n")))
	b.put(ObjectAddress{}, item(ScriptedTable, rankTable, "s", "x", "x", "table s.x", gen("CREATE TABLE x;\n")))
	b.g.add(v, a, nil)
	b.g.add(w, v, nil)
	b.o.Kinds = []ScriptedKind{ScriptedType, ScriptedTable}
	var progress [][2]int
	b.o.Progress = func(done, total int) { progress = append(progress, [2]int{done, total}) }
	order, _ := b.g.sort(noDetach)
	objs, err := b.script(order)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range objs {
		got = append(got, o.Label+"|"+o.SQL+"|"+o.Note)
	}
	want := []string{
		"type s.a|-- not scripted: pgmo: script type s.a: no\n|pgmo: script type s.a: no",
		"table s.x|CREATE TABLE x;\n|",
		"table s.w|-- not scripted: pgmo: script table s.w: needs view s.v, which is not scripted\n|pgmo: script table s.w: needs view s.v, which is not scripted",
	}
	if !slices.Equal(got, want) {
		t.Errorf("objects\n%q\nwant\n%q", got, want)
	}
	if want := [][2]int{{0, 3}, {1, 3}, {2, 3}, {3, 3}}; !slices.Equal(progress, want) {
		t.Errorf("progress %v, want %v", progress, want)
	}

	b = fakeScript()
	boom := errors.New("boom")
	b.put(ObjectAddress{}, item(ScriptedType, rankType, "s", "a", "a", "type s.a", func() (string, error) { return "", boom }))
	order, _ = b.g.sort(noDetach)
	if _, err := b.script(order); !errors.Is(err, boom) {
		t.Errorf("script = %v, want boom", err)
	}

	// With SchemaQualify off each object starts by setting its path; a
	// schema-less one the qualifying path.
	b = fakeScript()
	b.sc.opts.SchemaQualify = false
	b.put(ObjectAddress{}, item(ScriptedTable, rankTable, "S s", "t", "t", "table", gen("CREATE TABLE t;\n")))
	st := item(ScriptedStatisticsObject, rankStatistics, "pub", "st", "st", "stats", gen("CREATE STATISTICS pub.st;\n"))
	st.path = "S s"
	b.put(ObjectAddress{}, st)
	b.put(ObjectAddress{}, item(ScriptedExtension, rankExtension, "", "e", "e", "ext", gen("CREATE EXTENSION e;\n")))
	order, _ = b.g.sort(noDetach)
	objs, err = b.script(order)
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	for _, o := range objs {
		got = append(got, o.SQL)
	}
	want = []string{
		"SELECT pg_catalog.set_config('search_path', 'pg_catalog, pg_temp', false);\n\nCREATE EXTENSION e;\n",
		"SELECT pg_catalog.set_config('search_path', '\"S s\", pg_catalog, pg_temp', false);\n\nCREATE TABLE t;\n",
		"SELECT pg_catalog.set_config('search_path', '\"S s\", pg_catalog, pg_temp', false);\n\nCREATE STATISTICS pub.st;\n",
	}
	if !slices.Equal(got, want) {
		t.Errorf("bare\n%q\nwant\n%q", got, want)
	}

	// A done context ends the script.
	b = fakeScript()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.ctx = ctx
	b.put(ObjectAddress{}, item(ScriptedTable, rankTable, "s", "t", "t", "table", gen("x")))
	order, _ = b.g.sort(noDetach)
	if _, err := b.script(order); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// own leaves out of the table's own script every part written on its own
// and the detached ones; detach writes those after it.
func TestTableItemOwnAndDetach(t *testing.T) {
	tbl := &Table{Schema: "s", Name: "t", Kind: RelationTable}
	check := &Constraint{Name: "c1", Kind: ConstraintCheck, IsLocal: true, Validated: true, Definition: "CHECK (s.f(a))", Comment: "cc"}
	keep := &Constraint{Name: "c2", Kind: ConstraintCheck, IsLocal: true, Validated: true, Definition: "CHECK (a > 0)"}
	fk := &Constraint{Name: "fk", Kind: ConstraintForeignKey, IsLocal: true, Validated: true, Definition: "FOREIGN KEY (a) REFERENCES s.u(a)"}
	nn := &Constraint{Name: "t_a_not_null", Kind: ConstraintNotNull, IsLocal: true, Validated: true}
	inh := &Constraint{Name: "inh", Kind: ConstraintCheck, IsLocal: false, Validated: true}
	colA := &Column{Name: "a", Default: "s.next()"}
	colB := &Column{Name: "b", Default: "1"}
	p := &tableParts{table: tbl, columns: []*Column{colA, colB}, constraints: []*Constraint{check, keep, fk, nn, inh},
		indexes: []*Index{{Name: "i"}}, triggers: []*Trigger{{Name: "tr"}}, policies: []*Policy{{Name: "p"}},
		rules: []*Rule{{Name: "r"}}, statistics: []*StatisticsObject{{Name: "st"}}}
	ti := &tableItem{parts: p, rel: "s.t"}
	own := ti.own()
	if own.indexes != nil || own.triggers != nil || own.policies != nil || own.rules != nil || own.statistics != nil {
		t.Error("own keeps a part written on its own")
	}
	if !slices.Equal(own.constraints, []*Constraint{check, keep, nn, inh}) {
		t.Errorf("own constraints = %v", own.constraints)
	}

	b := fakeScript()
	it := b.detach(&dbItem{table: ti}, []orderPart{{name: "a", detachable: true}, {name: "c1", constraint: true, detachable: true}})
	own = ti.own()
	if !slices.Equal(own.constraints, []*Constraint{keep, nn, inh}) || own.columns[0].Default != "" || own.columns[1] != colB || colA.Default == "" {
		t.Errorf("own after detach: constraints %v, columns %+v %+v", own.constraints, own.columns[0], own.columns[1])
	}
	sql, err := it.gen()
	if err != nil {
		t.Fatal(err)
	}
	want := "ALTER TABLE ONLY s.t ALTER COLUMN a SET DEFAULT s.next();\n\nALTER TABLE s.t ADD CONSTRAINT c1 CHECK (s.f(a));\n\nCOMMENT ON CONSTRAINT c1 ON s.t IS 'cc';\n"
	if sql != want || it.obj.Kind != ScriptedConstraint || it.obj.Table != "t" || it.rank != rankDetached ||
		it.obj.Label != `default of s.t.a, constraint c1 on s.t` {
		t.Errorf("detached %+v:\n%s\nwant\n%s", it.obj, sql, want)
	}
	// A NOT NULL not validated is an item of its own: the column's is not
	// written in the CREATE, which could not say NOT VALID.
	ti = &tableItem{rel: "s.t", parts: &tableParts{table: tbl, columns: []*Column{{Name: "a", NotNull: true}, {Name: "b", NotNull: true}},
		constraints: []*Constraint{{Name: "nv", Kind: ConstraintNotNull, Columns: []string{"a"}, IsLocal: true}}}}
	if own := ti.own(); own.columns[0].NotNull || !own.columns[1].NotNull || len(own.constraints) != 0 || !ti.parts.columns[0].NotNull {
		t.Errorf("own with a NOT VALID NOT NULL: %+v %+v, constraints %v", own.columns[0], own.columns[1], own.constraints)
	}
	if b.detach(&dbItem{}, []orderPart{{name: "a"}}) != nil {
		t.Error("detach of an item with no detachable part")
	}
}

// loopScript is a dbScript of a view reading function f, which reads the
// view, and a domain whose CHECK calls g, which takes the domain, linked.
func loopScript(t *testing.T) (b *dbScript, view, domain int) {
	t.Helper()
	b = fakeScript()
	b.sc.db.server = &Server{}
	v := &View{OID: 40000, Schema: "s", Name: "v", Owner: "o", Definition: " SELECT s.f() AS a;", Comment: "vc",
		Options: []ParameterSetting{{Name: "security_barrier", Value: "true"}}}
	b.addView(&viewParts{view: v,
		columns: []*Column{{Name: "a", Type: "bigint", Default: "s.f()"}, {Name: "B", Type: "text", Collation: ObjectName{Schema: "pg_catalog", Name: "C"}}},
		rules:   []*Rule{{OID: 40003, Name: "r", Definition: "CREATE RULE r AS ON DELETE TO s.v DO INSTEAD NOTHING;"}}})
	view = b.byAddr[addr("pg_class", 40000)]
	b.put(addr("pg_proc", 40010), item(ScriptedFunction, rankFunction, "s", "f", "f()", "function s.f()", statements("F")))
	dom := item(ScriptedDomain, rankType+1, "s", "d", "d", "domain s.d", statements("D"))
	dom.domain, dom.awaited = &domainItem{schema: "s", name: "d"}, true
	domain = b.put(addr("pg_type", 40020), dom)
	b.put(addr("pg_proc", 40021), item(ScriptedFunction, rankFunction, "s", "g", "g(s.d)", "function s.g(s.d)", statements("G")))
	// Both rank before what they must follow: a type of the domain, a
	// function reading the view.
	b.put(addr("pg_type", 40030), item(ScriptedType, rankType, "s", "row", "row", "type s.row", statements("T")))
	b.put(addr("pg_proc", 40031), item(ScriptedFunction, rankFunction, "s", "a", "a()", "function s.a()", statements("A")))
	edges := []orderEdgeRow{
		{addr("pg_rewrite", 40001), addr("pg_class", 40000), "i"},
		{addr("pg_rewrite", 40001), addr("pg_class", 40000), "n"},
		{addr("pg_rewrite", 40001), addr("pg_proc", 40010), "n"},
		{addr("pg_attrdef", 40002), addr("pg_proc", 40010), "n"},
		{addr("pg_proc", 40010), addr("pg_class", 40000), "n"},
		{addr("pg_proc", 40031), addr("pg_class", 40000), "n"},
		{addr("pg_constraint", 40022), addr("pg_type", 40020), "a"},
		{addr("pg_constraint", 40022), addr("pg_proc", 40021), "n"},
		{addr("pg_proc", 40021), addr("pg_type", 40020), "n"},
		{addr("pg_type", 40030), addr("pg_type", 40020), "n"},
	}
	b.fold(edges, []orderPartRow{
		{addr("pg_rewrite", 40001), addr("pg_class", 40000), "", ""},
		{addr("pg_attrdef", 40002), addr("pg_class", 40000), "a", "d"},
		{addr("pg_constraint", 40022), addr("pg_type", 40020), "ck", "c"},
	})
	if err := b.link(edges); err != nil {
		t.Fatal(err)
	}
	return b, view, domain
}

// A view and a function reading each other: a dummy of the view, the
// function, the view over the dummy. A domain and a function its CHECK
// calls: the domain, the function, the constraint. What else needs either
// follows the detached item, and nothing is warned.
func TestViewAndDomainLoops(t *testing.T) {
	b, view, domain := loopScript(t)
	order, warnings := b.g.sort(b.detach)
	want := []string{"domain s.d", "function s.g(s.d)", "constraint ck on domain s.d", "type s.row",
		"dummy view s.v", "function s.f()", "view s.v", "function s.a()", "rule r on s.v"}
	if got := labels(b.g, order); !slices.Equal(got, want) || len(warnings) != 0 {
		t.Errorf("order\n%q\nwant\n%q\nwarnings %q", got, want, warnings)
	}
	if got := b.g.items[domain].domain.detached; !slices.Equal(got, []string{"ck"}) {
		t.Errorf("detached from the domain: %q", got)
	}
	gen := func(label string) string {
		for _, it := range b.g.items {
			if it.obj.Label == label {
				s, err := it.gen()
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
		}
		t.Fatalf("no item %s", label)
		return ""
	}
	if got, want := gen("dummy view s.v"), "CREATE VIEW s.v AS\nSELECT\n    NULL::bigint AS a,\n    NULL::text COLLATE pg_catalog.\"C\" AS \"B\";\n"; got != want {
		t.Errorf("dummy\n%s\nwant\n%s", got, want)
	}
	if k := b.g.items[view].obj.Kind; k != ScriptedDummyView {
		t.Errorf("the dummy's kind is %s", k)
	}
	got := gen("view s.v")
	if !strings.HasPrefix(got, "CREATE OR REPLACE VIEW s.v WITH (security_barrier = 'true') AS\nSELECT s.f() AS a;\n") ||
		!strings.Contains(got, "ALTER VIEW s.v ALTER COLUMN a SET DEFAULT s.f();") || !strings.Contains(got, "COMMENT ON VIEW s.v IS 'vc';") {
		t.Errorf("the view over its dummy:\n%s", got)
	}
}

// Outside a loop a view is one CREATE VIEW, and a materialized view's
// query, which nothing can stand in for, is no detachable part.
func TestViewNotInALoop(t *testing.T) {
	b, view, _ := loopScript(t)
	if s, err := b.g.items[view].gen(); err != nil || !strings.HasPrefix(s, "CREATE VIEW s.v WITH (") {
		t.Errorf("view: %v\n%s", err, s)
	}
	b = fakeScript()
	mv := b.put(addr("pg_class", 41000), item(ScriptedMaterializedView, rankMaterializedView, "s", "m", "m", "materialized view s.m", nil))
	b.fold([]orderEdgeRow{{addr("pg_rewrite", 41001), addr("pg_class", 41000), "i"}}, nil)
	if i, part, ok := b.node(addr("pg_rewrite", 41001)); i != mv || part != nil || !ok {
		t.Errorf("a materialized view's query: item %d, part %v, %v", i, part, ok)
	}
}

// The public schema is left out only as CREATE DATABASE makes it.
func TestPublicUnchanged(t *testing.T) {
	std := func() *Schema {
		return &Schema{Name: "public", Owner: "pg_database_owner", Comment: "standard public schema", Privileges: []PrivilegeGrant{
			{Grantee: "pg_database_owner", Grantor: "pg_database_owner", Privilege: PrivilegeUsage},
			{Grantee: "pg_database_owner", Grantor: "pg_database_owner", Privilege: PrivilegeCreate},
			{Grantee: "", Grantor: "pg_database_owner", Privilege: PrivilegeUsage},
		}}
	}
	if !publicUnchanged(std()) {
		t.Error("the standard public schema is changed")
	}
	for name, change := range map[string]func(*Schema){
		"owner":     func(s *Schema) { s.Owner = "app" },
		"comment":   func(s *Schema) { s.Comment = "" },
		"no create": func(s *Schema) { s.Privileges = s.Privileges[:1] },
		"grantable": func(s *Schema) { s.Privileges[2].Grantable = true },
		"more": func(s *Schema) {
			s.Privileges = append(s.Privileges, PrivilegeGrant{Grantee: "x", Privilege: PrivilegeUsage})
		},
	} {
		s := std()
		change(s)
		if publicUnchanged(s) {
			t.Errorf("%s: unchanged", name)
		}
	}
}

// String writes the preamble, the warnings as comments made safe again,
// and every object.
func TestDatabaseObjectScriptString(t *testing.T) {
	r := &DatabaseObjectScript{Preamble: "SET x = 1;\n", Warnings: []string{"a\rb"},
		Objects: []ScriptedObject{{SQL: "CREATE A;\n"}, {SQL: "CREATE B;"}}}
	got := r.String()
	if want := "SET x = 1;\n\n-- a b\n\nCREATE A;\n\nCREATE B;\n"; got != want {
		t.Errorf("String =\n%q\nwant\n%q", got, want)
	}
	if p := scriptPreamble(ScriptOptions{SchemaQualify: true}); !strings.HasPrefix(p, "SET check_function_bodies = false;\n") ||
		!strings.HasSuffix(p, "set_config('search_path', 'pg_catalog, pg_temp', false);\n") {
		t.Errorf("preamble %q", p)
	}
}

// Only the parts through which the table needs the next item of the loop
// are detached; a need through another part stays the table's.
func TestOrderGraphDetachesOnlyTheLoopsParts(t *testing.T) {
	g := graphItems(spec{"table", rankTable}, spec{"f", rankFunction}, spec{"g", rankFunction + 1})
	g.items[0].table = &tableItem{}
	def := orderPart{name: "a", detachable: true}
	other := orderPart{name: "c", constraint: true}
	g.add(0, 1, &def)   // the table's default calls f
	g.add(0, 2, &other) // its (undetachable) constraint calls g
	g.add(2, 1, nil)    // g calls f
	g.add(1, 0, nil)    // f reads the table
	var detached [][]orderPart
	order, warnings := g.sort(func(_ *dbItem, parts []orderPart) *dbItem {
		detached = append(detached, parts)
		return item(ScriptedDefault, rankDetached, "s", "a", "a", "default", statements("x"))
	})
	// The second loop (table → g → f → table) goes through the constraint,
	// which cannot be detached: it is broken.
	if !slices.Equal(detached[0], []orderPart{def}) || len(warnings) != 1 {
		t.Errorf("detached %v, warnings %q (order %q)", detached, warnings, labels(g, order))
	}
}

// addTable makes an item of every part written on its own — a foreign
// key, a NOT VALID constraint, an index no constraint or parent's index
// creates, a statistics object no extension owns, a rule, a trigger but a
// partition's copy without a comment, a policy — each needing the table.
func TestAddTableParts(t *testing.T) {
	b := fakeScript()
	tbl := &Table{OID: 30000, Schema: "s", Name: "t", Kind: RelationTable}
	member := &StatisticsObject{OID: 30008, Schema: "s", Name: "m"}
	member.Extension = "e"
	b.addTable(&tableParts{table: tbl,
		constraints: []*Constraint{
			{OID: 30001, Name: "pk", Kind: ConstraintPrimaryKey, IsLocal: true, Validated: true},
			{OID: 30002, Name: "fk", Kind: ConstraintForeignKey, IsLocal: true, Validated: true, Definition: "FOREIGN KEY (a) REFERENCES s.u(a)"},
			{OID: 30003, Name: "nv", Kind: ConstraintCheck, IsLocal: true, Definition: "CHECK (a > 0) NOT VALID"},
			{OID: 30004, Name: "inh", Kind: ConstraintForeignKey, Validated: true},
		},
		indexes: []*Index{
			{OID: 30005, Name: "own", Valid: true, Definition: "CREATE INDEX own ON s.t USING btree (a)"},
			{OID: 30006, Name: "pk", Valid: true, Constraint: "pk"},
			{OID: 30014, Name: "failed", Definition: "CREATE INDEX failed ON s.t USING btree (a)"},
			{OID: 30007, Name: "t_a_idx", KeyColumns: []string{"a"}, Valid: true, Parent: ObjectName{Schema: "s", Name: "p_i"}},
			{OID: 30015, Name: "state", Valid: true, Clustered: true, Parent: ObjectName{Schema: "s", Name: "p_j"}, Root: ObjectName{Schema: "s", Name: "p_j"}},
		},
		statistics: []*StatisticsObject{member, {OID: 30009, Schema: "s", Name: "st", Definition: "CREATE STATISTICS s.st ON a, b FROM s.t", StatisticsTarget: -1}},
		rules:      []*Rule{{OID: 30010, Name: "r", Definition: "CREATE RULE r AS ON DELETE TO s.t DO INSTEAD NOTHING;"}},
		triggers: []*Trigger{{OID: 30011, Name: "tr", Definition: "CREATE TRIGGER tr …"}, {OID: 30012, Name: "copy", Inherited: true},
			{OID: 30016, Name: "commented", Inherited: true, Comment: "c"}},
		policies: []*Policy{{OID: 30013, Name: "pol", Permissive: true}},
	})
	var got []string
	for i, it := range b.g.items {
		got = append(got, string(it.obj.Kind)+" "+it.obj.Label)
		if i > 0 && b.g.needs[i][0] == nil {
			t.Errorf("%s does not need the table", it.obj.Label)
		}
	}
	want := []string{"table table s.t", "foreign key foreign key fk on s.t", "constraint constraint nv on s.t",
		"index index s.own", "index index s.failed", "index index s.state", "statistics object statistics object s.st", "rule rule r on s.t", "trigger trigger tr on s.t",
		"trigger trigger commented on s.t",
		"policy policy pol on s.t"}
	if !slices.Equal(got, want) {
		t.Errorf("items\n%q\nwant\n%q", got, want)
	}
	if _, err := b.g.items[b.byAddr[addr("pg_class", 30014)]].gen(); !errors.Is(err, ErrUnsupported) {
		t.Errorf("the invalid index: %v, want a note", err)
	}
	if i, ok := b.byAddr[addr("pg_class", 30007)]; ok {
		t.Errorf("the attached index is item %d", i)
	}
}

// linkAttached makes a partition's own index after every item over its others,
// one of which may have its name until then; not the item of a key's index, made
// with the table, nor another table's index.
func TestLinkOwnIndexAfterStates(t *testing.T) {
	b := fakeScript()
	add := func(a ObjectAddress, table, name string) int {
		it := item(ScriptedIndex, rankIndex, "s", name, table+"\x00"+name, "index s."+name, nil)
		it.obj.Table = table
		return b.put(a, it)
	}
	own := add(addr("pg_class", 20000), "p1", "a")
	key := add(addr("pg_class", 20001), "p1", "k")
	other := add(addr("pg_class", 20002), "p2", "b")
	first, second := add(ObjectAddress{}, "p1", "y"), add(ObjectAddress{}, "p1", "z")
	b.owner[addr("pg_class", 20001)] = addr("pg_constraint", 20003)
	b.indexStates = map[ObjectAddress]int{addr("pg_class", 20004): first, addr("pg_class", 20005): second}
	b.linkAttached()
	for _, state := range []int{first, second} {
		if _, ok := b.g.needs[own][state]; !ok {
			t.Errorf("the own index does not follow item %d: %v", state, b.g.needs[own])
		}
	}
	if len(b.g.needs[key]) > 0 || len(b.g.needs[other]) > 0 {
		t.Errorf("the key's index needs %v, the other table's %v; want nothing", b.g.needs[key], b.g.needs[other])
	}
}
