package pgmo

import (
	"slices"
	"strings"
)

// ============================================================
// A relation named as the server names a partition's index
// ============================================================
//
// An index made with its parent's has the name the server gives it until the
// item restating what it has of its own renames it. Another table's index, a
// table or a view may have that name in the source, and its CREATE would fail
// in between: it follows those items.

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
		} else if x.Constraint != "" && !p.madeWithParent(x) {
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
