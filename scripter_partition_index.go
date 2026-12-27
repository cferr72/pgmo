package pgmo

import "slices"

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
// it, before the key; but one like an index of the same table made anew has an
// item of its own (remadeKeys), and so have those of setKeysApart.

// ownIndex is a partition's own index like copied, one made with its parent's.
type ownIndex struct {
	copied ObjectAddress
	table  string // the partition's qualified name
	// item makes the index, or the whole table for a key's; state restates
	// what copied has of its own, its name first; -1 for none.
	item, state int
}

// earlyTable is a partition that the index above index, one of its own, has to
// follow: index is a key's of its own, attached, and item makes it, the whole
// table unless the key has an item of its own (tableParts.remade).
type earlyTable struct {
	index ObjectAddress
	item  int
}

// setKeysApart adds to p.remade, for a database's script, the keys of the
// partition's own that no place in the table's item suits. There the parent's
// plain indexes are made after a key attached to one, and each takes the first
// index that fits, as ATTACH PARTITION does for those made before. A key
// attached to a plain index comes apart where it is like another attached one,
// if that is such a key too or the table is made apart and attached; so do the
// table's other keys like it. An item of its own comes between the indexes above.
func (p *tableParts) setKeysApart() {
	reordered := p.reordered()
	var apart []*Index
	for _, x := range p.indexes {
		if p.ownAttachedKey(x) && slices.ContainsFunc(p.indexes, func(i *Index) bool {
			return i != x && i.Parent.Name != "" && (reordered || p.ownAttachedKey(i)) && likeIndexes(x, i)
		}) {
			apart = append(apart, x)
		}
	}
	for _, x := range p.indexes {
		if x.Constraint != "" && !p.madeWithParent(x) && !slices.Contains(p.remade, x.Constraint) &&
			slices.ContainsFunc(apart, func(i *Index) bool { return likeIndexes(x, i) }) {
			p.remade = append(p.remade, x.Constraint)
		}
	}
	remade := func(k string) bool { return slices.Contains(p.remade, k) }
	p.late, p.last = slices.DeleteFunc(slices.Clone(p.late), remade), slices.DeleteFunc(slices.Clone(p.last), remade)
}

// ownAttachedKey reports the index of a key of p's own that is attached to a
// plain index of its parent's.
func (p *tableParts) ownAttachedKey(i *Index) bool {
	return i.Parent.Name != "" && !p.madeWithParent(i)
}

// addPartitionIndexes records what linkPartitionIndexes needs of the indexes of
// p's table, which is the item table. made is, by OID, the item making each
// index of its own that the table's does not, and states the one restating each
// made with its parent's.
func (b *dbScript) addPartitionIndexes(table int, p *tableParts, made, states map[OID]int) {
	if !p.table.IsPartition {
		return
	}
	for _, x := range p.indexes {
		if p.madeWithParent(x) {
			continue
		}
		own := ownIndex{table: p.table.QualifiedName(), item: table}
		remade := p.remadeKey(x) != nil
		if x.Constraint == "" || remade {
			i, ok := made[x.OID]
			if !ok {
				continue
			}
			own.item = i
		}
		if x.Parent.Name != "" {
			b.earlyTables = append(b.earlyTables, earlyTable{x.Address(), own.item})
		}
		for _, c := range p.indexes {
			// A key attached above and made by an item of its own is taken
			// before x only if it is there first.
			if c == x || !p.madeWithParent(c) && (c.Parent.Name == "" || p.remadeKey(c) == nil) || !likeIndexes(x, c) {
				continue
			}
			own.copied, own.state = c.Address(), -1
			if i, ok := states[c.OID]; ok {
				own.state = i
			}
			if x.Parent.Name != "" && !remade {
				b.attachedKeys = append(b.attachedKeys, own)
			} else {
				b.ownIndexes = append(b.ownIndexes, own)
			}
		}
	}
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
	for _, e := range b.earlyTables {
		if maker, _, ok := b.node(e.index); ok {
			b.afterUnlessLoop(maker, e.item)
		}
	}
	b.linkOwnIndexes(b.ownIndexes)
}

// linkAttachedKeys orders the partitions with attachedKeys as
// linkPartitionIndexes does those with other keys. It comes after every other
// order: one of these takes the place of none of those, where both would close
// a loop.
func (b *dbScript) linkAttachedKeys() { b.linkOwnIndexes(b.attachedKeys) }

// linkOwnIndexes orders each of own after what makes and names the index like
// it, and after what makes anew those of its table and of the tables above.
func (b *dbScript) linkOwnIndexes(own []ownIndex) {
	for _, x := range own {
		if maker, _, ok := b.node(x.copied); ok {
			b.afterUnlessLoop(x.item, maker)
		}
		if x.state >= 0 {
			b.afterUnlessLoop(x.item, x.state) // the copy may have had this one's name until then
		}
		for table := x.table; table != ""; table = b.partitionOf[table] {
			if r, ok := b.remakes[table]; ok {
				b.afterUnlessLoop(x.item, r.item)
			}
		}
	}
}

// afterUnlessLoop orders item i after need, unless need already follows i.
func (b *dbScript) afterUnlessLoop(i, need int) {
	if !b.g.reaches(need, i) {
		b.g.add(i, need, nil)
	}
}
