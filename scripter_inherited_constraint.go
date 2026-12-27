package pgmo

import (
	"context"
	"slices"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// The comments of constraints a table takes from its parents
// ============================================================
//
// A partition's or an inheritance child's copy of its parent's constraint is
// made with the table, or with the parent's constraint when that is added
// later, and has a comment of its own. A script of the table writes it after
// the CREATE; in a database script it is an item, after whatever makes the
// constraint. A key's (primary, unique, exclusion) is written with its index
// (attachedIndexStatements).

// writtenNotNull reports c a NOT NULL constraint that the CREATE of the table
// of columns writes though the column inherits it (columnNotNull).
func writtenNotNull(columns []*Column, c *Constraint) bool {
	return c.Kind == ConstraintNotNull && c.Validated && slices.ContainsFunc(columns, func(x *Column) bool {
		return len(c.Columns) == 1 && x.Name == c.Columns[0] && differsFromInherited(x, c)
	})
}

// attachedNotNull reports a NOT NULL constraint that the partition of columns
// only inherits and PARTITION OF cannot give it (differsFromInherited): written
// there it is the partition's own too, and stays when the parent's is dropped.
// ATTACH PARTITION leaves it inherited alone.
func attachedNotNull(columns []*Column, constraints []*Constraint) bool {
	return slices.ContainsFunc(constraints, func(c *Constraint) bool {
		return !c.IsLocal && writtenNotNull(columns, c)
	})
}

// localNotNulls are the NOT NULL constraints that the partition of columns both
// inherits and has as its own. ATTACH PARTITION leaves them inherited alone;
// ADD CONSTRAINT under the same name makes them its own again.
func localNotNulls(columns []*Column, constraints []*Constraint) []*Constraint {
	var out []*Constraint
	for _, c := range constraints {
		if c.Kind == ConstraintNotNull && c.IsLocal && c.Validated && slices.ContainsFunc(columns, func(x *Column) bool {
			return len(c.Columns) == 1 && x.Name == c.Columns[0] && x.Inherited != nil && x.Inherited.NotNullName != ""
		}) {
			out = append(out, c)
		}
	}
	return out
}

// inheritedComment reports a comment on c, a constraint the table of columns
// takes from a parent and no statement of its script writes, under the name it
// gets there.
func inheritedComment(columns []*Column, c *Constraint) bool {
	if c.IsLocal || c.Comment == "" {
		return false
	}
	switch c.Kind {
	case ConstraintCheck, ConstraintForeignKey:
		return true
	case ConstraintNotNull:
		return !writtenNotNull(columns, c) && slices.ContainsFunc(columns, func(x *Column) bool {
			return len(c.Columns) == 1 && x.Name == c.Columns[0] && x.Inherited != nil && x.Inherited.NotNullName == c.Name
		})
	}
	return false
}

// inheritedComments is the constraints inheritedComment reports.
func inheritedComments(columns []*Column, cs []*Constraint) []*Constraint {
	var out []*Constraint
	for _, c := range cs {
		if inheritedComment(columns, c) {
			out = append(out, c)
		}
	}
	return out
}

// withoutComments is cs with those of commented as copies without a comment.
func withoutComments(cs, commented []*Constraint) []*Constraint {
	if len(commented) == 0 {
		return cs
	}
	out := slices.Clone(cs)
	for i, c := range out {
		if slices.ContainsFunc(commented, func(x *Constraint) bool { return x.OID == c.OID }) {
			bare := *c
			bare.Comment = ""
			out[i] = &bare
		}
	}
	return out
}

// renamedKeyCopiesQuery tells whether the table $1 has a copy of its parent's
// foreign key under another name than its parent's.
const renamedKeyCopiesQuery = `SELECT EXISTS (SELECT
	FROM pg_catalog.pg_constraint co
	JOIN pg_catalog.pg_constraint up ON up.oid = co.conparentid AND up.conrelid <> co.conrelid
	WHERE co.conrelid = $1 AND co.contype = 'f' AND co.conname <> up.conname)`

// partitionKeyCopies is the foreign keys among cs, t's, that are copies of its
// parent's, if one of them has another name than its parent's; nil otherwise.
// The server gives a copy it makes its parent's name, but takes for one a key
// like it that the partition already has, whatever its name: a script adds
// these before what would make them. All of them, for one not to be taken for
// another like it. Nothing is sent when there is no copy.
func (t *Table) partitionKeyCopies(ctx context.Context, cs []*Constraint) ([]*Constraint, error) {
	var copies []*Constraint
	for _, c := range cs {
		if c.Kind == ConstraintForeignKey && !c.IsLocal {
			copies = append(copies, c)
		}
	}
	if len(copies) == 0 {
		return nil, nil
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	var renamed bool
	if err := queryRowScan(ctx, q, renamedKeyCopiesQuery, []any{t.OID}, &renamed); err != nil {
		return nil, wrapRead("read the inherited foreign keys of table "+t.QualifiedName(), err)
	}
	if !renamed {
		return nil, nil
	}
	return copies, nil
}

// lineage is a table or foreign table of a database script: its item, its
// parents, and its own constraints that are items after it.
type lineage struct {
	item    int
	parents []ObjectName
	added   []addedConstraint
}

// addedConstraint is a constraint and the item adding it to its table.
type addedConstraint struct {
	constraint *Constraint
	item       int
}

// inheritedItem is an item commenting on constraint, which table takes from a
// parent.
type inheritedItem struct {
	item       int
	table      string
	constraint *Constraint
}

// addLineage records the table schema.name, of the item i.
func (b *dbScript) addLineage(i int, schema, name string, parents []ObjectName) *lineage {
	if b.lineages == nil {
		b.lineages = map[string]*lineage{}
	}
	l := &lineage{item: i, parents: parents}
	b.lineages[pgsql.QualifiedName(schema, name)] = l
	return l
}

// addInheritedComments adds an item for the comment of each of cs, constraints
// the table of the item i, rel in the script, takes from its parents.
func (b *dbScript) addInheritedComments(i int, schema, table, rel string, cs []*Constraint) {
	qrel := pgsql.QualifiedName(schema, table)
	for _, c := range cs {
		cname := pgsql.QuoteIdent(c.Name)
		comment := b.sc.opts.comment("CONSTRAINT "+cname+" ON "+rel, c.Comment)
		if comment == "" {
			continue
		}
		kind, rank := ScriptedConstraint, rankConstraint
		if c.Kind == ConstraintForeignKey {
			kind, rank = ScriptedForeignKey, rankForeignKey
		}
		b.part(i, ObjectAddress{}, kind, rank, schema, table, c.Name, string(kind)+" "+cname+" on "+qrel, statements(comment))
		n := len(b.g.items) - 1
		b.g.items[n].awaits = true
		b.inherited = append(b.inherited, inheritedItem{n, qrel, c})
	}
}

// linkInheritedComments orders each comment on an inherited constraint after
// every table above its own, any of which may write the constraint in its
// CREATE or have it detached, and after the item adding it to one.
//
// A foreign key added to a partitioned table takes for its copy one alike that
// a partition already has, whatever its name: the keys of the tables from the
// comment's up to the key's follow it, for the copy to be made under its name.
// The nearest key of that name is the one copied: a table between may have an
// item for its own copy of one above (partitionKeyCopies).
func (b *dbScript) linkInheritedComments() {
	for _, x := range b.inherited {
		seen := map[string]bool{x.table: true}
		var below []int // the items adding a foreign key to a table already seen
		for queue := []string{x.table}; len(queue) > 0; queue = queue[1:] {
			l := b.lineages[queue[0]]
			if l == nil {
				continue
			}
			b.g.add(x.item, l.item, nil)
			made := false
			for _, a := range l.added {
				if sameInherited(a.constraint, x.constraint) {
					b.g.add(x.item, a.item, nil)
					if x.constraint.Kind == ConstraintForeignKey {
						made = true
						for _, i := range below {
							b.g.add(i, a.item, nil)
						}
					}
				}
			}
			if made {
				break
			}
			for _, a := range l.added {
				if a.constraint.Kind == ConstraintForeignKey {
					below = append(below, a.item)
				}
			}
			for _, p := range l.parents {
				if name := p.QualifiedName(); !seen[name] {
					seen[name] = true
					queue = append(queue, name)
				}
			}
		}
	}
}

// sameInherited reports that c, a table's, is what makes copied, a table's
// below it: a NOT NULL constraint goes by its column, any other by its name.
func sameInherited(c, copied *Constraint) bool {
	if c.Kind != copied.Kind {
		return false
	}
	return c.Name == copied.Name || c.Kind == ConstraintNotNull && slices.Equal(c.Columns, copied.Columns)
}
