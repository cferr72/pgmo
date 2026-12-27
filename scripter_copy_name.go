package pgmo

import (
	"slices"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// A relation named as the server names a partition's index
// ============================================================
//
// An index made with its parent's has the name the server gives it until the
// item restating what it has of its own renames it. Another table's index, a
// table or a view may have that name in the source, and its CREATE would fail
// in between: it follows those items. Or another partition's index has it, which
// the server then gives another: that one needs an item too.

// copyName is what the server names a partition's index by, made with its
// parent's and renamed by an item.
type copyName struct {
	schema, table string
	def           string // defaultIndexName
	label         string // indexLabel
}

// namedRelation is a relation that the item it is part of makes under its name:
// the index of a table's key, or the sequence of its identity column.
type namedRelation struct {
	schema, name string
	item         int
}

// defaultName is a partition's index made with its parent's that has the name the
// server gives it and nothing else of its own, and so no item; table is its
// table's.
type defaultName struct {
	table int
	on    *Table
	index *Index
}

// takes reports that the server may give name to the index: its default one,
// a number after it where that is taken, or, where these are not certain, any
// that starts and ends as they do.
func (c copyName) takes(name string) bool {
	unnumbered := strings.TrimRight(name, "0123456789")
	if c.def != "" && (name == unnumbered || len(c.def)+len(name)-len(unnumbered) <= 63) {
		return unnumbered == c.def
	}
	// The table's name may be cut, but not to less than this.
	return strings.HasPrefix(name, c.table[:min(len(c.table), 24)]) && strings.HasSuffix(unnumbered, "_"+c.label)
}

// addNames records what linkCopyNames needs of p's table, which is the item
// table. made is, by OID, the item making each index of its own that the table's
// does not, and states the one renaming each made with its parent's.
func (b *dbScript) addNames(table int, p *tableParts, made, states map[OID]int) {
	t := p.table
	var items []int
	for _, x := range p.indexes {
		if i, ok := states[x.OID]; ok {
			items = append(items, i)
			b.copyNames = append(b.copyNames, copyName{t.Schema, t.Name, defaultIndexName(t.Name, x), indexLabel(x)})
		} else if p.madeWithParent(x) {
			b.defaultNames = append(b.defaultNames, defaultName{table, t, x})
		} else if x.Constraint != "" {
			maker := table
			if p.remadeKey(x) != nil {
				maker = made[x.OID]
			}
			b.named = append(b.named, namedRelation{t.Schema, x.Name, maker})
		}
	}
	if len(items) > 0 {
		if b.renames == nil {
			b.renames = map[[2]string][]int{}
		}
		b.renames[[2]string{t.Schema, t.Name}] = items
	}
	for _, c := range p.columns {
		if q := c.IdentitySequence; q != nil {
			b.named = append(b.named, namedRelation{q.Schema, q.Name, table})
		}
	}
}

// addDefaultNames adds an item giving its name back to each of defaultNames that
// the server may give to an index an item renames: which of the two gets it
// depends on the order they are made in. Two of defaultNames never have one
// name.
func (b *dbScript) addDefaultNames() {
	taken := map[[2]string]bool{} // by schema and name
	var uncertain []copyName
	for _, c := range b.copyNames {
		if c.def == "" {
			uncertain = append(uncertain, c)
		} else {
			taken[[2]string{c.schema, c.def}] = true
		}
	}
	for _, d := range b.defaultNames {
		t, x := d.on, d.index
		if !taken[[2]string{t.Schema, x.Name}] && !slices.ContainsFunc(uncertain, func(c copyName) bool {
			return c.schema == t.Schema && c.takes(x.Name)
		}) {
			continue
		}
		o := b.sc.opts
		b.part(d.table, ObjectAddress{}, ScriptedIndex, rankIndex, t.Schema, t.Name, x.Name,
			"index "+pgsql.QualifiedName(t.Schema, x.Name),
			statements(renameAttached(x, o.name(t.Schema, t.Name), o.name(t.Schema, x.Name))))
		state := len(b.g.items) - 1
		b.setIndexState(x.Address(), state)
		b.copyNames = append(b.copyNames, copyName{t.Schema, t.Name, x.Name, indexLabel(x)})
		if b.renames == nil {
			b.renames = map[[2]string][]int{}
		}
		on := [2]string{t.Schema, t.Name}
		b.renames[on] = append(b.renames[on], state)
	}
}

// linkCopyNames orders each relation that has a name the server may give a
// partition's index after every item renaming one of that partition's, which
// may swap their names. Not where that would close a loop: what makes the index
// then follows the relation, and the server gives it another name.
//
// The order is all these edges are for: a relation is scripted though the
// partition is not.
func (b *dbScript) linkCopyNames() {
	if len(b.copyNames) == 0 {
		return
	}
	named := slices.Clone(b.named)
	for a, i := range b.byAddr {
		// A sequence or a type is made before any partition, but for a type
		// that needs one.
		if it := b.g.items[i]; a.Catalog == "pg_class" && b.root(a) == a && it.rank >= rankTable {
			named = append(named, namedRelation{it.obj.Schema, it.obj.Name, i})
		}
	}
	for _, p := range b.parts {
		i, ok := b.byAddr[p.owner]
		if !ok || p.part.Catalog != "pg_class" {
			continue
		}
		// A materialized view's item makes its indexes.
		if o := b.g.items[i].obj; o.Kind == ScriptedMaterializedView {
			named = append(named, namedRelation{o.Schema, p.name, i})
		}
	}
	slices.SortFunc(named, func(a, b namedRelation) int { return a.item - b.item })
	copies := map[string][]copyName{} // by schema
	for _, c := range b.copyNames {
		copies[c.schema] = append(copies[c.schema], c)
	}
	for _, r := range named {
		for _, c := range copies[r.schema] {
			if !c.takes(r.name) {
				continue
			}
			for _, state := range b.renames[[2]string{c.schema, c.table}] {
				if !b.g.reaches(state, r.item) {
					b.g.follow(r.item, state)
				}
			}
		}
	}
}
