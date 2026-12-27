package pgmo

import (
	"context"
	"slices"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// The indexes partitions have for a partitioned table's key
// ============================================================
//
// ALTER TABLE … DROP CONSTRAINT of a partitioned table's primary key, unique
// or exclusion constraint drops the partitions' copies and their indexes, and
// ADD CONSTRAINT makes them anew. What such an index had of its own follows
// (attachedIndexStatements), but for the storage parameters of a partitioned
// one, which only making it anew could give it (remakeAttached).

// copyIndex is a partition's index made with the key of a table above it.
type copyIndex struct {
	table   *Table // its Schema and Name alone
	index   *Index
	comment string // its constraint's
	change  attachedChange
	taken   bool // ADD CONSTRAINT would take another of its table's for it
}

// constraintCopyIndexesQuery reads the indexes attached, at any depth, to the
// index $2 of the table $1, itself attached to none, each after those above it.
// It asks each index for its root: a recursive read of thousands is estimated
// over jit_above_cost, and compiled for a second. The last column tells
// one whose table has another key on the same columns, or a copy of a
// partition's, that no index of $1 is above: ADD CONSTRAINT takes that one for
// the copy, under its name, and makes none (addKeyApart).
var constraintCopyIndexesQuery = indexSelect(`,
	tn.nspname::pg_catalog.text, tc.relname::pg_catalog.text, tc.relkind = 'p',
	COALESCE(pg_catalog.obj_description(co.oid, 'pg_constraint'), ''),
	EXISTS (SELECT FROM pg_catalog.pg_index x
		JOIN pg_catalog.pg_constraint xc ON xc.conindid = x.indexrelid AND xc.conrelid = x.indrelid AND xc.contype IN ('p', 'u', 'x')
		WHERE x.indrelid = i.indrelid AND x.indexrelid <> i.indexrelid AND x.indisexclusion = i.indisexclusion
			AND x.indkey::pg_catalog.text = i.indkey::pg_catalog.text
			AND NOT EXISTS (SELECT FROM pg_catalog.pg_partition_ancestors(x.indexrelid) a
				JOIN pg_catalog.pg_index ti ON ti.indexrelid = a.relid WHERE ti.indrelid = $1))`) + `
JOIN pg_catalog.pg_class tc ON tc.oid = i.indrelid
JOIN pg_catalog.pg_namespace tn ON tn.oid = tc.relnamespace
WHERE ih.inhrelid IS NOT NULL AND pg_catalog.pg_partition_root(ih.inhrelid)::pg_catalog.oid = $2
ORDER BY (SELECT pg_catalog.count(*) FROM pg_catalog.pg_partition_ancestors(i.indexrelid)), tn.nspname, tc.relname`

// constraintCopyIndexes reads the indexes t's partitions have for c, a key of
// t's, one of whose indexes is c's. nil unless t is partitioned and c a primary
// key, unique or exclusion constraint.
func (t *Table) constraintCopyIndexes(ctx context.Context, c *Constraint, indexes []*Index) ([]copyIndex, error) {
	if t.Kind != RelationPartitionedTable {
		return nil, nil
	}
	k := slices.IndexFunc(indexes, func(i *Index) bool { return i.Constraint == c.Name })
	if k < 0 {
		return nil, nil
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	type row struct {
		copyIndex
		partitioned bool
	}
	rows, err := scanRows(ctx, q, "list the partitions' indexes of constraint "+c.Name+" on "+t.QualifiedName(), func(scan func(...any) error) (row, error) {
		r := row{copyIndex: copyIndex{table: &Table{}}}
		var err error
		r.index, err = scanIndex(func(dest ...any) error {
			return scan(append(dest, &r.table.Schema, &r.table.Name, &r.partitioned, &r.comment, &r.taken)...)
		})
		return r, err
	}, constraintCopyIndexesQuery, t.OID, indexes[k].OID)
	if err != nil {
		return nil, err
	}
	top := indexSettings{tablespace: indexes[k].Tablespace, options: indexes[k].Options}
	if c.Kind == ConstraintExclusion {
		top.tablespace = "" // its definition leaves it out
	}
	apart := c.Kind != ConstraintExclusion || attachesExclusions(t.db.server.version)
	above := map[ObjectName][]indexSettings{{Schema: t.Schema, Name: indexes[k].Name}: {top}}
	var out []copyIndex
	for _, r := range rows {
		over := above[r.index.Parent]
		if r.partitioned {
			above[ObjectName{Schema: r.table.Schema, Name: r.index.Name}] = append(slices.Clone(over),
				indexSettings{tablespace: r.index.Tablespace, options: r.index.Options})
		}
		r.taken = r.taken && apart
		if r.change, err = attachedDifference(r.index, over, r.partitioned); err != nil {
			return nil, err
		}
		out = append(out, r.copyIndex)
	}
	return out, nil
}

// copyIndexStatements restate what each of copies, made with a key of a table
// in schema, has of its own. Nothing for one with only the name the server
// gives it, unless it gives another of them the same, or may where that is not
// certain (copyName.takes): which one gets it then depends on the order they
// are made in. named says that they were made under their names (addKeyApart).
func (sc *Scripter) copyIndexStatements(schema string, copies []copyIndex, named bool) []string {
	defaults := map[ObjectName]int{}
	var uncertain []copyName
	for _, x := range copies {
		def := defaultIndexName(x.table.Name, x.index)
		if def == "" {
			uncertain = append(uncertain, copyName{x.table.Schema, x.table.Name, def, indexLabel(x.index)})
		} else {
			defaults[ObjectName{Schema: x.table.Schema, Name: def}]++
		}
	}
	shared := func(x copyIndex) bool {
		return defaults[ObjectName{Schema: x.table.Schema, Name: x.index.Name}] > 1 ||
			slices.ContainsFunc(uncertain, func(c copyName) bool { return c.schema == x.table.Schema && c.takes(x.index.Name) })
	}
	var stmts []string
	for _, x := range copies {
		in := *sc
		if x.table.Schema != schema {
			in.opts.SchemaQualify = true // as nameIn
		}
		rel := in.opts.name(x.table.Schema, x.table.Name)
		p := &tableParts{
			table:       x.table,
			indexes:     []*Index{x.index},
			constraints: []*Constraint{{Name: x.index.Constraint, Comment: x.comment}},
			attached:    map[OID]attachedChange{x.index.OID: x.change},
		}
		own := in.attachedIndexStatements(p, x.index, rel)
		if named {
			if len(own) > 0 {
				own = own[1:] // renameAttached
			}
		} else if len(own) == 0 && shared(x) {
			own = []string{renameAttached(x.index, rel, in.opts.name(x.table.Schema, x.index.Name))}
		}
		stmts = append(stmts, own...)
	}
	return stmts
}

// addKeyApart adds c, a primary key, unique or exclusion constraint, to the
// partitioned table rel and to each of copies' tables alone, and attaches their
// indexes, as pg_dump does. Added to rel and its partitions at once, the server
// would take for a partition's copy any key on the same columns it has of its
// own, whatever its name and kind, and the partition would be left with one key
// of its two. path is the script's schema.
func (o ScriptOptions) addKeyApart(path, rel string, c *Constraint, copies []copyIndex) []string {
	add := func(rel, name string) string {
		return "ALTER TABLE ONLY " + rel + " ADD CONSTRAINT " + pgsql.QuoteIdent(name) + " " + c.Definition
	}
	stmts := []string{add(rel, c.Name)}
	for _, x := range copies {
		stmts = append(stmts, add(o.nameIn(path, x.table.Schema, x.table.Name), x.index.Constraint),
			"ALTER INDEX "+o.nameIn(path, x.index.Parent.Schema, x.index.Parent.Name)+
				" ATTACH PARTITION "+o.nameIn(path, x.table.Schema, x.index.Name))
	}
	return stmts
}
