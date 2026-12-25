package pgmo

import (
	"slices"
	"strings"
)

// ============================================================
// A partition's own index beside its copy of one like it
// ============================================================
//
// CREATE INDEX on a partitioned table takes for its copy, in each partition,
// an index like it that the partition already has, whatever its name and
// though a key's, and the partition would be left with one index of its two.
// So does making anew the indexes of a partitioned partition (remakeAttached).
// An index of the partition's own follows both; one of a key, written in
// CREATE TABLE, takes the whole table after them, whose copy is then made with
// it, before the key.

// ownIndex is a partition's own index like copied, one made with its parent's.
type ownIndex struct {
	copied ObjectAddress
	table  string // the partition's qualified name
	// item makes the index, or the whole table for a key's; state restates
	// what copied has of its own, its name first; -1 for none.
	item, state int
}

// earlyTable is a partition that the index above index, one of its own, has to
// follow: index is a key's of its own, made with the table and attached, or a
// copy whose name such a key may take.
type earlyTable struct {
	index ObjectAddress
	table int // the item
}

// addPartitionIndexes records what linkPartitionIndexes needs of the indexes of
// p's table, which is the item table. made is, by OID, the item making each
// plain index of its own, and states the one restating each made with its
// parent's.
func (b *dbScript) addPartitionIndexes(table int, p *tableParts, made, states map[OID]int) {
	if !p.table.IsPartition {
		return
	}
	for _, x := range p.indexes {
		if x.Parent.Name != "" {
			if !p.madeWithParent(x) || p.keyTakesName(x) {
				b.earlyTables = append(b.earlyTables, earlyTable{x.Address(), table})
			}
			continue
		}
		own := ownIndex{table: p.table.QualifiedName(), item: table}
		if x.Constraint == "" {
			i, ok := made[x.OID]
			if !ok {
				continue
			}
			own.item = i
		}
		for _, c := range p.indexes {
			if !p.madeWithParent(c) || !likeIndexes(x, c) {
				continue
			}
			own.copied, own.state = c.Address(), -1
			if i, ok := states[c.OID]; ok {
				own.state = i
			}
			b.ownIndexes = append(b.ownIndexes, own)
		}
	}
}

// keyTakesName reports that a key of p's own has the name the server would give
// c, or may: made with the table, c would take it first, and CREATE TABLE fail.
func (p *tableParts) keyTakesName(c *Index) bool {
	def := defaultIndexName(p.table.Name, c)
	return slices.ContainsFunc(p.indexes, func(x *Index) bool {
		return x.Constraint != "" && !p.madeWithParent(x) && (x.Name == def || def == "" && strings.HasSuffix(x.Name, "_idx"))
	})
}

// likeIndexes reports indexes of one table that the server may take one for the
// other. Operator classes, collations and NULLS NOT DISTINCT also count there,
// and are left out: the order does no harm.
func likeIndexes(a, b *Index) bool {
	return a.Method == b.Method && a.Unique == b.Unique && a.Exclusion == b.Exclusion && a.Predicate == b.Predicate &&
		slices.Equal(a.KeyColumns, b.KeyColumns) && slices.Equal(a.IncludedColumns, b.IncludedColumns)
}

// linkPartitionIndexes orders a partition's own indexes after what makes its
// copies of those like them. Not where that would close a loop: the partition,
// or one below, may have to come before the same index (earlyTable); and a key's
// table is made before its copy is given its name.
func (b *dbScript) linkPartitionIndexes() {
	after := func(i, need int) {
		if !b.g.reaches(need, i) {
			b.g.add(i, need, nil)
		}
	}
	for _, e := range b.earlyTables {
		if maker, _, ok := b.node(e.index); ok {
			after(maker, e.table)
		}
	}
	for _, x := range b.ownIndexes {
		if maker, _, ok := b.node(x.copied); ok {
			after(x.item, maker)
		}
		if x.state >= 0 {
			after(x.item, x.state) // the copy may have had this one's name until then
		}
		for table := x.table; table != ""; table = b.partitionOf[table] {
			if r, ok := b.remakes[table]; ok {
				after(x.item, r.item)
			}
		}
	}
}
