package pgmo

import (
	"strings"
	"testing"
)

// takes knows the names the server may give a partition's index.
func TestCopyNameTakes(t *testing.T) {
	long := strings.Repeat("p", 63)
	def := defaultObjectName(long, "a", "key")
	for _, c := range []struct {
		copied copyName
		name   string
		want   bool
	}{
		{copyName{"s", "p1", "p1_a_key", "key"}, "p1_a_key", true},
		{copyName{"s", "p1", "p1_a_key", "key"}, "p1_a_key12", true},
		{copyName{"s", "p1", "p1_a_key", "key"}, "p1_b_key", false},
		{copyName{"s", "p1", "p1_a_key", "key"}, "p1_a_key_1", false},
		// An index on an expression.
		{copyName{"s", "p1", "", "idx"}, "p1_expr_idx1", true},
		{copyName{"s", "p1", "", "idx"}, "p2_expr_idx", false},
		{copyName{"s", "p1", "", "idx"}, "p1_expr_key", false},
		// Cut, and by one more for the number.
		{copyName{"s", long, def, "key"}, def, true},
		{copyName{"s", long, def, "key"}, defaultObjectName(long, "a", "key1"), true},
		{copyName{"s", long, def, "key"}, "q" + def[1:], false},
	} {
		if got := c.copied.takes(c.name); got != c.want {
			t.Errorf("%+v takes %q: %v, want %v", c.copied, c.name, got, c.want)
		}
	}
}

// linkCopyNames makes a relation named as the server names a partition's index
// follow all the items over that partition's, but for a loop.
func TestLinkCopyNames(t *testing.T) {
	b := fakeScript()
	b.renames = map[[2]string][]int{}
	oid := OID(20000)
	add := func(kind ScriptedKind, rank int, schema, name string) int {
		oid++
		return b.put(addr("pg_class", oid), item(kind, rank, schema, name, name, name, nil))
	}
	first := b.put(ObjectAddress{}, item(ScriptedIndex, rankIndex, "s", "zz", "zz", "zz", nil))
	second := b.put(ObjectAddress{}, item(ScriptedIndex, rankIndex, "s", "yy", "yy", "yy", nil))
	b.copyNames = []copyName{{"s", "p1", "p1_a_key", "key"}}
	b.renames[[2]string{"s", "p1"}] = []int{first, second}

	index := add(ScriptedIndex, rankIndex, "s", "p1_a_key")
	table := add(ScriptedTable, rankTable, "s", "p1_a_key1")
	view := add(ScriptedView, rankView, "s", "p1_a_key2")
	sequence := add(ScriptedSequence, rankSequence, "s", "p1_a_key3")
	elsewhere := add(ScriptedTable, rankTable, "r", "p1_a_key")
	other := add(ScriptedTable, rankTable, "s", "p1_b_key")
	needed := add(ScriptedTable, rankTable, "s", "p1_a_key4")
	b.g.add(first, needed, nil)
	b.g.add(second, needed, nil)
	// A key's index with an item of its own: the table makes it.
	keyed := add(ScriptedTable, rankTable, "s", "t")
	key := add(ScriptedIndex, rankIndex, "s", "p1_a_key5")
	b.owner[addr("pg_class", oid)] = addr("pg_constraint", 30000)
	b.named = []namedRelation{{"s", "p1_a_key5", keyed}}

	// A materialized view's index, made with it.
	matview := add(ScriptedMaterializedView, rankMaterializedView, "s", "m")
	matviewAddr := addr("pg_class", oid)
	b.parts[addr("pg_class", 30001)] = orderPartRow{part: addr("pg_class", 30001), owner: matviewAddr, name: "p1_a_key6"}
	// Not another part of one, nor a table's index, which has its own item.
	ruled := add(ScriptedMaterializedView, rankMaterializedView, "s", "m2")
	b.parts[addr("pg_rewrite", 30002)] = orderPartRow{part: addr("pg_rewrite", 30002), owner: addr("pg_class", oid), name: "p1_a_key7"}
	indexed := add(ScriptedTable, rankTable, "s", "t2")
	b.parts[addr("pg_class", 30003)] = orderPartRow{part: addr("pg_class", 30003), owner: addr("pg_class", oid), name: "p1_a_key8"}

	b.linkCopyNames()
	for what, i := range map[string]int{"index": index, "table": table, "view": view, "key's table": keyed, "index's materialized view": matview} {
		for _, state := range []int{first, second} {
			if b.g.needs[i][state] == nil || !b.g.follows[[2]int{i, state}] {
				t.Errorf("the %s does not follow item %d: %v", what, state, b.g.needs[i])
			}
		}
	}
	for what, i := range map[string]int{"sequence": sequence, "other schema": elsewhere, "other name": other, "loop": needed, "key": key,
		"other part": ruled, "index's table": indexed} {
		if len(b.g.needs[i]) > 0 {
			t.Errorf("%s: needs %v, want nothing", what, b.g.needs[i])
		}
	}
}

// What follows an item is scripted though that one is not; what needs it is
// not, whichever of the two is recorded first.
func TestFollowIsNotNeed(t *testing.T) {
	b := fakeScript()
	failing := b.put(ObjectAddress{}, item(ScriptedTable, rankTable, "s", "a", "a", "a", func() (string, error) {
		return "", unsupportedf("no")
	}))
	add := func(name string) int {
		return b.put(ObjectAddress{}, item(ScriptedTable, rankTable, "s", name, name, name, statements("SELECT 1")))
	}
	follower, dependent := add("0"), add("1")
	b.g.follow(follower, failing)
	b.g.add(dependent, failing, nil)
	b.g.follow(dependent, failing)
	order, _ := b.g.sort(func(*dbItem, []orderPart) *dbItem { return nil })
	if order[0] != failing {
		t.Errorf("order %v, want %d first", order, failing)
	}
	objs, err := b.script(order)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range objs {
		if scripted := o.Note == ""; scripted != (o.Name == "0") {
			t.Errorf("%s: note %q", o.Name, o.Note)
		}
	}
}

// addDefaultNames gives an item to a partition's index with the server's name for
// it only where an index that is renamed may get that name first.
func TestAddDefaultNames(t *testing.T) {
	for _, c := range []struct {
		what    string
		renamed copyName
		want    bool
	}{
		{"one default name", copyName{"s", "p1", "p1_a_b_key", "key"}, true},
		{"other schema", copyName{"r", "p1", "p1_a_b_key", "key"}, false},
		{"other name", copyName{"s", "p1", "p1_b_key", "key"}, false},
		{"uncertain name", copyName{"s", "p1", "", "key"}, true},
		{"uncertain name, other kind", copyName{"s", "p1", "", "idx"}, false},
		{"uncertain name, other schema", copyName{"r", "p1", "", "key"}, false},
	} {
		b := fakeScript()
		table := b.put(addr("pg_class", 20000), item(ScriptedTable, rankTable, "s", "p1_a", "p1_a", "p1_a", nil))
		x := &Index{OID: 20001, Name: "p1_a_b_key", Constraint: "p1_a_b_key", KeyColumns: []string{"b"},
			Parent: ObjectName{"s", "w_b_key"}, Root: ObjectName{"s", "w_b_key"}}
		b.copyNames = []copyName{c.renamed}
		b.addNames(table, &tableParts{table: &Table{Schema: "s", Name: "p1_a"}, indexes: []*Index{x}}, nil, nil)
		b.addDefaultNames()
		state, ok := b.indexStates[x.Address()]
		if ok != c.want {
			t.Errorf("%s: item %v, want %v", c.what, ok, c.want)
		}
		if !ok {
			continue
		}
		if b.g.needs[state][table] == nil {
			t.Errorf("%s: the item does not need the table", c.what)
		}
		if got := b.renames[[2]string{"s", "p1_a"}]; len(got) != 1 || got[0] != state || len(b.copyNames) != 2 {
			t.Errorf("%s: renames %v of %v, want item %d", c.what, got, b.copyNames, state)
		}
	}
}
