package pgmo

import "testing"

func TestPartitionNotNulls(t *testing.T) {
	column := func(parent string, unvalidated bool) []*Column {
		return []*Column{{Name: "a", NotNull: true, Inherited: &InheritedColumn{NotNullName: parent, NotNullUnvalidated: unvalidated}}}
	}
	notNull := func(name string, local, validated bool) *Constraint {
		return &Constraint{Name: name, Kind: ConstraintNotNull, Columns: []string{"a"}, IsLocal: local, Validated: validated}
	}
	for _, tc := range []struct {
		name            string
		columns         []*Column
		constraint      *Constraint
		attached, local bool
	}{
		{"the parent's name", column("n", false), notNull("n", false, true), false, false},
		{"another name", column("n", false), notNull("x", false, true), true, false},
		{"the parent's not validated", column("n", true), notNull("n", false, true), true, false},
		{"not validated", column("n", true), notNull("x", false, false), false, false},
		{"its own too", column("n", false), notNull("x", true, true), false, true},
		{"its own too, the parent's name", column("n", false), notNull("n", true, true), false, true},
		{"its own alone", column("", false), notNull("x", true, true), false, false},
		{"no parent", []*Column{{Name: "a", NotNull: true}}, notNull("x", true, true), false, false},
		{"another column's", column("n", false), &Constraint{Name: "x", Kind: ConstraintNotNull, Columns: []string{"b"}, Validated: true}, false, false},
		{"a CHECK", column("n", false), &Constraint{Name: "x", Kind: ConstraintCheck, Columns: []string{"a"}, IsLocal: true, Validated: true}, false, false},
	} {
		cs := []*Constraint{tc.constraint}
		if got := attachedNotNull(tc.columns, cs); got != tc.attached {
			t.Errorf("%s: attachedNotNull = %v", tc.name, got)
		}
		if got := len(localNotNulls(tc.columns, cs)) == 1; got != tc.local {
			t.Errorf("%s: localNotNulls has it: %v", tc.name, got)
		}
	}
}
