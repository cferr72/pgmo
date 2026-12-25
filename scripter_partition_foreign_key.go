package pgmo

import "slices"

// foreignKeyItem is an item adding a table's own foreign key.
type foreignKeyItem struct {
	item int
	key  *Constraint
}

// linkPartitionKeys orders a partition's own foreign key after those like it of
// the tables above. A foreign key added to a partitioned table takes for its
// copy one like it that a partition already has, whatever its name, and the
// partition would be left with one key of its two.
//
// Not a key with the name of one above, like it or not: its table has the copy
// under another name, which the server chooses only when the name is taken. It
// is added in the order of the names, as it would fail after the other.
func (b *dbScript) linkPartitionKeys() {
	for table, own := range b.foreignKeys {
		var above []foreignKeyItem
		for t := b.partitionOf[table]; t != ""; t = b.partitionOf[t] {
			above = append(above, b.foreignKeys[t]...)
		}
		for _, k := range own {
			if slices.ContainsFunc(above, func(a foreignKeyItem) bool { return a.key.Name == k.key.Name }) {
				continue
			}
			for _, a := range above {
				if likeForeignKeys(k.key, a.key) {
					b.g.add(k.item, a.item, nil)
				}
			}
		}
	}
}

// likeForeignKeys reports foreign keys the server takes one for the other in a
// partition. Whether each is validated or enforced also counts there, by
// version, and is left out: the order does no harm.
func likeForeignKeys(a, b *Constraint) bool {
	return a.ReferencedTable == b.ReferencedTable &&
		slices.Equal(a.Columns, b.Columns) && slices.Equal(a.ReferencedColumns, b.ReferencedColumns) &&
		a.OnUpdate == b.OnUpdate && a.OnDelete == b.OnDelete && a.Match == b.Match &&
		a.Deferrable == b.Deferrable && a.InitiallyDeferred == b.InitiallyDeferred
}
