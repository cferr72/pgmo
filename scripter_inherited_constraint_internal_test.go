package pgmo

import (
	"slices"
	"strings"
	"testing"
)

// The comment of a constraint taken from a parent is written apart but for a
// key's, which its index's statements have, and a NOT NULL's under a name the
// table does not get.
func TestInheritedComment(t *testing.T) {
	columns := func(name string, unvalidated bool) []*Column {
		return []*Column{{Name: "a", NotNull: true, Inherited: &InheritedColumn{NotNull: true, NotNullName: name, NotNullUnvalidated: unvalidated}}}
	}
	con := func(k ConstraintKind, local, validated bool, comment string) *Constraint {
		return &Constraint{Name: "c", Kind: k, Columns: []string{"a"}, IsLocal: local, Validated: validated, Comment: comment}
	}
	for name, tc := range map[string]struct {
		columns []*Column
		c       *Constraint
		want    bool
	}{
		"check":                           {nil, con(ConstraintCheck, false, true, "x"), true},
		"check, not validated":            {nil, con(ConstraintCheck, false, false, "x"), true},
		"no comment":                      {nil, con(ConstraintCheck, false, true, ""), false},
		"local":                           {nil, con(ConstraintCheck, true, true, "x"), false},
		"foreign key":                     {nil, con(ConstraintForeignKey, false, true, "x"), true},
		"primary key":                     {nil, con(ConstraintPrimaryKey, false, true, "x"), false},
		"unique":                          {nil, con(ConstraintUnique, false, true, "x"), false},
		"not null":                        {columns("c", false), con(ConstraintNotNull, false, true, "x"), true},
		"not null, written by the CREATE": {columns("p", false), con(ConstraintNotNull, false, true, "x"), false},
		"not null, validated here alone":  {columns("c", true), con(ConstraintNotNull, false, true, "x"), false},
		"not null, validated nowhere":     {columns("c", true), con(ConstraintNotNull, false, false, "x"), true},
		"not null, validated nowhere, other name": {columns("p", true), con(ConstraintNotNull, false, false, "x"), false},
	} {
		if got := inheritedComment(tc.columns, tc.c); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// In a database script the comment follows what makes the constraint: the
// foreign key or NOT VALID constraint added to a table above, at any depth,
// and a CHECK a loop detached from one. The table's own item leaves it out.
func TestInheritedCommentsOrder(t *testing.T) {
	b := fakeScript()
	b.sc.db.server = &Server{}
	table := func(oid OID, schema, name string, parents []ObjectName, cs ...*Constraint) {
		b.addTable(&tableParts{table: &Table{OID: oid, Schema: schema, Name: name, Kind: RelationTable, Parents: parents, PrivilegesDefault: true},
			constraints: cs})
	}
	con := func(oid OID, name string, k ConstraintKind, local, validated bool, comment string) *Constraint {
		return &Constraint{OID: oid, Name: name, Kind: k, Definition: "D", IsLocal: local, Validated: validated, Comment: comment}
	}
	table(30000, "s", "top", nil,
		con(30001, "ck", ConstraintCheck, true, true, ""),
		con(30002, "nv", ConstraintCheck, true, false, ""),
		con(30003, "fk", ConstraintForeignKey, true, true, ""))
	table(30010, "a", "mid", []ObjectName{{"s", "top"}}, con(30011, "ck", ConstraintCheck, false, true, ""),
		con(30012, "alike", ConstraintForeignKey, true, true, ""))
	leaf := []*Constraint{
		con(30021, "ck", ConstraintCheck, false, true, "one"),
		con(30022, "nv", ConstraintCheck, false, true, "two"),
		con(30023, "fk", ConstraintForeignKey, false, true, "three"),
		con(30024, "alike", ConstraintForeignKey, true, true, "")}
	table(30020, "a", "leaf", []ObjectName{{"a", "mid"}}, leaf...) // sorts before those above
	b.put(addr("pg_proc", 30030), item(ScriptedFunction, rankFunction, "s", "f", "f()", "function s.f()", statements("F")))
	// The function waits for an item ranked after the constraints.
	b.put(addr("pg_class", 30040), item(ScriptedPublication, rankPublication, "s", "z", "z", "last z", statements("Z")))
	edges := []orderEdgeRow{
		{addr("pg_class", 30010), addr("pg_class", 30000), "n"},
		{addr("pg_class", 30020), addr("pg_class", 30010), "n"},
		{addr("pg_constraint", 30001), addr("pg_proc", 30030), "n"},
		{addr("pg_proc", 30030), addr("pg_class", 30000), "n"},
		{addr("pg_proc", 30030), addr("pg_class", 30040), "n"},
		{addr("pg_class", 30040), addr("pg_class", 30000), "n"},
	}
	b.fold(edges, []orderPartRow{{addr("pg_constraint", 30001), addr("pg_class", 30000), "ck", "c"}})
	if err := b.link(edges); err != nil {
		t.Fatal(err)
	}
	order, warnings := b.g.sort(b.detach)
	got := labels(b.g, order)
	if len(warnings) != 0 {
		t.Errorf("warnings %q", warnings)
	}
	for _, name := range []string{"constraint ck", "constraint nv", "foreign key fk"} {
		maker, comment := slices.Index(got, name+" on s.top"), slices.Index(got, name+" on a.leaf")
		if maker < 0 || comment < maker {
			t.Errorf("%s: made at %d, its copy's comment at %d of %q", name, maker, comment, got)
		}
	}
	// A key like the parent's on a table below would be taken for its copy.
	for _, name := range []string{"a.mid", "a.leaf"} {
		if key, alike := slices.Index(got, "foreign key fk on s.top"), slices.Index(got, "foreign key alike on "+name); alike < key {
			t.Errorf("the key of %s is added at %d, its parent's at %d of %q", name, alike, key, got)
		}
	}
	for _, i := range order {
		it := b.g.items[i]
		sql, err := it.gen()
		if err != nil {
			t.Fatal(err)
		}
		if has := strings.Contains(sql, "COMMENT"); has != (it.obj.Table == "leaf" && it.obj.Name != "alike") {
			t.Errorf("%s:\n%s", it.obj.Label, sql)
		}
	}
	if leaf[0].Comment != "one" {
		t.Error("the constraint as read was changed")
	}
}
