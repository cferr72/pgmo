package pgmo

import (
	"slices"

	"github.com/radix29/pgmo/pgsql"
)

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

// keepPartitionKeys is the statements to run before and after a partitioned
// table's foreign key is dropped and added again, for its partitions to keep
// own, their foreign keys like it: the server would take each for the copy of
// the new one (linkPartitionKeys). They are given another deferrability
// meanwhile, which makes them unlike it and, unlike dropping them too, checks no
// row again and keeps their comments. They come before the DROP, so that one
// refused leaves the table its key. path is the script's schema.
func (o ScriptOptions) keepPartitionKeys(path string, own []*Constraint) (before, after []string) {
	for _, k := range own {
		alter := "ALTER TABLE " + o.nameIn(path, k.Table.Schema, k.Table.Name) + " ALTER CONSTRAINT " + pgsql.QuoteIdent(k.Name)
		other, back := " DEFERRABLE", " NOT DEFERRABLE"
		if k.Deferrable {
			other, back = back, other
			if k.InitiallyDeferred {
				back += " INITIALLY DEFERRED"
			}
		}
		before, after = append(before, alter+other), append(after, alter+back)
	}
	return before, after
}

// addForeignKeyCopies adds each of copies, a partitioned table's foreign key as
// partitions have it under names of their own, to its table, before the key
// itself. The server names the copies it makes with a key after it, but takes
// for one a key like it that a partition already has, whatever its name. Not
// ALTER TABLE … RENAME CONSTRAINT after it: where another constraint of the
// partition has the key's name, the server chooses the copy's. path is the
// script's schema.
func (o ScriptOptions) addForeignKeyCopies(path string, copies []*Constraint) []string {
	var stmts []string
	for _, c := range copies {
		stmts = append(stmts, "ALTER TABLE "+o.nameIn(path, c.Table.Schema, c.Table.Name)+
			" ADD CONSTRAINT "+pgsql.QuoteIdent(c.Name)+" "+c.Definition)
	}
	return stmts
}
