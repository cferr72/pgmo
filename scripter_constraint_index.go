package pgmo

import (
	"context"
	"slices"
	"strings"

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
	comment string      // its constraint's
	key     *Constraint // that constraint, as a script needs it, nil for none
	change  attachedChange
	taken   bool // the parent's, made anew, would take another of its table's for it

	partitioned bool // its table is
}

// copyIndexesQuery reads the indexes attached, at any depth, to the index $1,
// itself attached to none, each after those above it. It asks each index for
// its root: a recursive read of thousands is estimated over jit_above_cost, and
// compiled for a second. taken is the rest of an EXISTS over pg_index x, true
// for an index i that x would be taken for.
func copyIndexesQuery(taken string) string {
	return indexSelect(`,
	tn.nspname::pg_catalog.text, tc.relname::pg_catalog.text, tc.relkind = 'p',
	COALESCE(pg_catalog.obj_description(co.oid, 'pg_constraint'), ''),
	COALESCE(co.contype::pg_catalog.text, ''), COALESCE(pg_catalog.pg_get_constraintdef(co.oid), ''),
	COALESCE(co.condeferrable, false), COALESCE(co.condeferred, false),
	EXISTS (SELECT FROM pg_catalog.pg_index x`+taken+`)`) + `
JOIN pg_catalog.pg_class tc ON tc.oid = i.indrelid
JOIN pg_catalog.pg_namespace tn ON tn.oid = tc.relnamespace
WHERE ih.inhrelid IS NOT NULL AND pg_catalog.pg_partition_root(ih.inhrelid)::pg_catalog.oid = $1
ORDER BY (SELECT pg_catalog.count(*) FROM pg_catalog.pg_partition_ancestors(i.indexrelid)), tn.nspname, tc.relname`
}

// constraintCopyIndexesQuery is copyIndexesQuery for a key's index: taken is
// one whose table has another key on the same columns, or a copy of a
// partition's, that no index of the table $2 is above: ADD CONSTRAINT takes that
// one for the copy, under its name, and makes none (addKeyApart).
var constraintCopyIndexesQuery = copyIndexesQuery(`
		JOIN pg_catalog.pg_constraint xc ON xc.conindid = x.indexrelid AND xc.conrelid = x.indrelid AND xc.contype IN ('p', 'u', 'x')
		WHERE x.indrelid = i.indrelid AND x.indexrelid <> i.indexrelid AND x.indisexclusion = i.indisexclusion
			AND x.indkey::pg_catalog.text = i.indkey::pg_catalog.text
			AND NOT EXISTS (SELECT FROM pg_catalog.pg_partition_ancestors(x.indexrelid) a
				JOIN pg_catalog.pg_index ti ON ti.indexrelid = a.relid WHERE ti.indrelid = $2)`)

// plainCopyIndexesQuery is copyIndexesQuery for an index no constraint creates:
// taken is one whose table has another index like it, a key's too, attached to
// none. CREATE INDEX takes that one for the copy (createIndexApart), whatever
// its name, its sort order and its storage parameters. Operator classes,
// collations and NULLS NOT DISTINCT also count there, and are left out: made
// apart, the indexes are the same.
var plainCopyIndexesQuery = copyIndexesQuery(`
		JOIN pg_catalog.pg_class xc ON xc.oid = x.indexrelid AND NOT xc.relispartition
		WHERE x.indrelid = i.indrelid AND x.indisunique = i.indisunique AND NOT x.indisexclusion
			AND xc.relam = ic.relam AND x.indnkeyatts = i.indnkeyatts
			AND x.indkey::pg_catalog.text = i.indkey::pg_catalog.text
			AND pg_catalog.pg_get_expr(x.indexprs, x.indrelid) IS NOT DISTINCT FROM pg_catalog.pg_get_expr(i.indexprs, i.indrelid)
			AND pg_catalog.pg_get_expr(x.indpred, x.indrelid) IS NOT DISTINCT FROM pg_catalog.pg_get_expr(i.indpred, i.indrelid)`)

// copyIndexes reads the indexes t's partitions have for one of t's with query, a
// copyIndexesQuery, and its args. Their change is not set.
func (t *Table) copyIndexes(ctx context.Context, op, query string, args ...any) ([]copyIndex, error) {
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, op, func(scan func(...any) error) (copyIndex, error) {
		x, key, kind := copyIndex{table: &Table{}}, &Constraint{}, ""
		var err error
		x.index, err = scanIndex(func(dest ...any) error {
			return scan(append(dest, &x.table.Schema, &x.table.Name, &x.partitioned, &x.comment,
				&kind, &key.Definition, &key.Deferrable, &key.InitiallyDeferred, &x.taken)...)
		})
		if err == nil && x.index.Constraint != "" {
			key.Name, key.Kind, key.Comment = x.index.Constraint, ConstraintKind(kind), x.comment
			x.key = key
		}
		return x, err
	}, query, args...)
}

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
	rows, err := t.copyIndexes(ctx, "list the partitions' indexes of constraint "+c.Name+" on "+t.QualifiedName(), constraintCopyIndexesQuery, indexes[k].OID, t.OID)
	if err != nil {
		return nil, err
	}
	top := indexSettings{parent: true, tablespace: indexes[k].Tablespace, options: indexes[k].Options}
	if c.Kind == ConstraintExclusion {
		top.tablespace = "" // its definition leaves it out
	}
	apart := c.Kind != ConstraintExclusion || attachesExclusions(t.db.server.version)
	for k := range rows {
		rows[k].taken = rows[k].taken && apart
	}
	return rows, setCopyChanges(ObjectName{Schema: t.Schema, Name: indexes[k].Name}, top, rows)
}

// plainCopyIndexes reads the indexes t's partitions have for i, an index of t's
// no constraint creates and attached to none. apart says that CREATE INDEX on t
// would not make them all as they are, whatever follows it: it would take
// another for one (plainCopyIndexesQuery), or one is partitioned with storage
// parameters of its own, or is a key's, or has its columns in another order or
// with other operator classes, as one made by hand and attached may.
func (t *Table) plainCopyIndexes(ctx context.Context, i *Index) (copies []copyIndex, apart bool, err error) {
	copies, err = t.copyIndexes(ctx, "list the partitions' indexes of "+i.Name+" on "+t.QualifiedName(), plainCopyIndexesQuery, i.OID)
	if err != nil {
		return nil, false, err
	}
	top := indexSettings{parent: true, tablespace: i.Tablespace, options: i.Options}
	if err := setCopyChanges(ObjectName{Schema: t.Schema, Name: i.Name}, top, copies); err != nil {
		return nil, false, err
	}
	for _, x := range copies {
		if x.key != nil {
			if err := withIndexParameters([]*Constraint{x.key}, []*Index{x.index}); err != nil {
				return nil, false, err
			}
		}
	}
	keys := indexKeys(i.Definition)
	return copies, slices.ContainsFunc(copies, func(x copyIndex) bool {
		return x.taken || x.change.remake || x.key != nil || indexKeys(x.index.Definition) != keys
	}), nil
}

// indexKeys is the part of an index's definition naming its method and columns.
func indexKeys(def string) string {
	if at := topLevelKeyword(def, "USING"); at >= 0 {
		def = def[at:]
	}
	for _, kw := range []string{"WITH", "WHERE"} {
		if at := topLevelKeyword(def, kw); at >= 0 {
			def = def[:at]
		}
	}
	return strings.TrimSpace(def)
}

// setCopyChanges sets the change of each of copies, the indexes made with the
// one named name, whose settings are top, each after those above it.
func setCopyChanges(name ObjectName, top indexSettings, copies []copyIndex) error {
	above := map[ObjectName][]indexSettings{name: {top}}
	for k := range copies {
		x := &copies[k]
		over := above[x.index.Parent]
		if x.partitioned {
			under := slices.Clone(over)
			for j := range under {
				under[j].parent = false
			}
			above[ObjectName{Schema: x.table.Schema, Name: x.index.Name}] = append(under,
				indexSettings{parent: true, tablespace: x.index.Tablespace, options: x.index.Options})
		}
		var err error
		if x.change, err = attachedDifference(x.index, over, x.partitioned); err != nil {
			return err
		}
	}
	return nil
}

// copyIndexStatements restate what each of copies, made with a key or an index
// of a table in schema, has of its own. Nothing for one with only the name the
// server gives it, unless it gives another of them the same, or may where that
// is not certain (copyName.takes): which one gets it then depends on the order
// they are made in. named says that they were made under their names
// (addKeyApart).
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

// dropWithKeys is DROP INDEX for the index name, no constraint's, of the
// partitioned table rel, some of whose copies are partitions' own keys'. The
// server drops neither without the other (2BP01) but with CASCADE, which would
// take a foreign key to such a key too, or a view that needs it: a DO block
// refuses where there is any, as DROP does. The lock is DROP INDEX's own, taken
// before the look.
func (o ScriptOptions) dropWithKeys(rel, name string) string {
	o.Cascade = true
	return "DO " + pgsql.QuoteDollar(`
DECLARE
    others pg_catalog.text;
BEGIN
    LOCK TABLE `+rel+` IN ACCESS EXCLUSIVE MODE;
    SELECT pg_catalog.string_agg(DISTINCT pg_catalog.pg_describe_object(d.classid, d.objid, d.objsubid), ', ') INTO others
    FROM pg_catalog.pg_partition_tree(pg_catalog.to_regclass(`+pgsql.QuoteLiteral(name)+`)) t
    LEFT JOIN pg_catalog.pg_constraint c ON c.conindid = t.relid AND c.contype IN ('p', 'u', 'x')
    JOIN pg_catalog.pg_depend d ON d.deptype = 'n'
        AND (d.refclassid = 'pg_catalog.pg_class'::pg_catalog.regclass AND d.refobjid = t.relid
            OR d.refclassid = 'pg_catalog.pg_constraint'::pg_catalog.regclass AND d.refobjid = c.oid);
    IF others IS NOT NULL THEN
        RAISE EXCEPTION USING ERRCODE = 'dependent_objects_still_exist',
            MESSAGE = pg_catalog.format('cannot drop index %s and the keys attached to it because other objects depend on them', `+pgsql.QuoteLiteral(name)+`),
            DETAIL = others;
    END IF;
    `+o.drop("INDEX", name)+`;
END
`)
}

// createIndexApart creates top, an index no constraint creates, on the
// partitioned table rel alone, then each of copies, or the key it is of, on its
// own table, and attaches them, as pg_dump does. Created on rel and its
// partitions at once, the server would take for a partition's copy any index
// like it the partition has of its own (plainCopyIndexesQuery), and the
// partition would be left with one index of its two. Beside a foreign table, which has no index to attach, top
// stays marked invalid, as from pg_dump. path is the script's schema.
func (sc *Scripter) createIndexApart(path, rel string, top *Index, copies []copyIndex) []string {
	o := sc.opts
	stmts := sc.indexStatements([]*Index{top}, rel, false)
	for _, x := range copies {
		table, name := o.nameIn(path, x.table.Schema, x.table.Name), o.nameIn(path, x.table.Schema, x.index.Name)
		create := sc.indexCreate(x.index, false)
		if x.key != nil {
			create = "ALTER TABLE ONLY " + table + " ADD CONSTRAINT " + pgsql.QuoteIdent(x.key.Name) + " " + x.key.Definition
		}
		stmts = append(stmts, create,
			"ALTER INDEX "+o.nameIn(path, x.index.Parent.Schema, x.index.Parent.Name)+" ATTACH PARTITION "+name)
		stmts = append(stmts, indexMarks(x.index, table)...)
		stmts = append(stmts, columnStatistics(x.index, name)...)
		stmts = append(stmts, o.comment("INDEX "+name, x.index.Comment))
		if x.key != nil {
			stmts = append(stmts, o.comment("CONSTRAINT "+pgsql.QuoteIdent(x.key.Name)+" ON "+table, x.key.Comment))
		}
	}
	return stmts
}
