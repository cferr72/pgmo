package pgmo

import (
	"context"
	"fmt"
)

// catalog_names.go lists by name what DDL names and no query does: a
// database's indexes and triggers (gosmo's Database.NamedObjects). Apart from
// Catalog, so a caller reads them only when a statement asks for one; the rest
// of an index or a trigger is Table.Indexes' and Database.Triggers'.

// CatalogIndex is one index of a database, by name.
type CatalogIndex struct {
	// Table is the table, partitioned table or materialized view it is on,
	// whose schema is the index's too.
	Table ObjectName
	Name  string

	// Method is the access method: "btree", "gin".
	Method string

	// Partitioned reports a partitioned table's index, which has no storage:
	// the server takes no storage parameters for it.
	Partitioned bool

	// Constraint reports an index a primary key, unique or exclusion
	// constraint is made of, Attached a partition's part of its parent's
	// index. The server refuses to drop either by itself.
	Constraint, Attached bool

	// Clusterable reports an index CLUSTER ... USING takes: of a method that
	// keeps an order, not partial. ALTER TABLE ... CLUSTER ON takes it too,
	// unless it is Partitioned.
	Clusterable bool

	// Identity reports an index REPLICA IDENTITY USING INDEX takes: unique,
	// not deferrable, not partial, of columns only, all NOT NULL, validated.
	Identity bool

	// Constrainable reports an index ADD UNIQUE or ADD PRIMARY KEY USING INDEX
	// makes a constraint of: a table's unique B-tree index, not a constraint's
	// already, not partial, of columns only, each in its default order. From
	// 16 on a primary key takes none that is NullsNotDistinct.
	Constrainable, NullsNotDistinct bool

	// An invalid index is none of the three.
}

// CatalogTrigger is one trigger of a database, by name.
type CatalogTrigger struct {
	// Table is the table, view or foreign table it is on.
	Table ObjectName
	Name  string

	// Cloned reports a partition's copy of its parent's trigger: the server
	// refuses to drop or rename it there.
	Cloned bool
}

var indexNamesSelect = `SELECT n.nspname::pg_catalog.text, t.relname::pg_catalog.text, c.relname::pg_catalog.text,
	am.amname::pg_catalog.text, c.relkind = 'I',
	EXISTS (SELECT FROM pg_catalog.pg_constraint co
		WHERE co.conindid = i.indexrelid AND co.conrelid = i.indrelid AND co.contype IN ('p', 'u', 'x')),
	c.relispartition,
	i.indisvalid AND i.indpred IS NULL AND COALESCE(pg_catalog.pg_index_has_property(i.indexrelid, 'clusterable'), false),
	i.indisvalid AND i.indpred IS NULL AND i.indexprs IS NULL AND i.indisunique AND i.indimmediate
		AND NOT EXISTS (SELECT FROM pg_catalog.generate_series(0, i.indnkeyatts - 1) k
			JOIN pg_catalog.pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[k]
			WHERE NOT a.attnotnull OR EXISTS (SELECT FROM pg_catalog.pg_constraint nn
				WHERE nn.conrelid = i.indrelid AND nn.contype = 'n' AND nn.conkey[1] = a.attnum AND NOT nn.convalidated)),
	i.indisvalid AND i.indpred IS NULL AND i.indexprs IS NULL AND i.indisunique AND am.amname = 'btree' AND t.relkind = 'r'
		AND NOT EXISTS (SELECT FROM pg_catalog.pg_constraint co
			WHERE co.conindid = i.indexrelid AND co.conrelid = i.indrelid AND co.contype IN ('p', 'u', 'x'))
		AND NOT EXISTS (SELECT FROM pg_catalog.generate_series(0, i.indnkeyatts - 1) k
			JOIN pg_catalog.pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[k]
			JOIN pg_catalog.pg_opclass o ON o.oid = i.indclass[k]
			WHERE NOT o.opcdefault OR a.attcollation <> i.indcollation[k] OR i.indoption[k] <> 0),
	i.indnullsnotdistinct
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
JOIN pg_catalog.pg_class t ON t.oid = i.indrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_am am ON am.oid = c.relam
WHERE ` + catalogNotSchema("n.nspname") + `
ORDER BY 1, 2, 3`

// IndexNames lists the database's indexes by name, the system schemas' too,
// ordered by schema, table and name. Those of TOAST and temporary tables are
// left out. Any role may read it.
func (d *Database) IndexNames(ctx context.Context) ([]CatalogIndex, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("list index names of database %q", d.Name), func(scan func(...any) error) (CatalogIndex, error) {
		var x CatalogIndex
		err := scan(&x.Table.Schema, &x.Table.Name, &x.Name, &x.Method, &x.Partitioned, &x.Constraint, &x.Attached,
			&x.Clusterable, &x.Identity, &x.Constrainable, &x.NullsNotDistinct)
		return x, err
	}, indexNamesSelect)
}

// triggerNamesSelect leaves out the server's own triggers, which enforce a
// constraint.
var triggerNamesSelect = `SELECT n.nspname::pg_catalog.text, c.relname::pg_catalog.text, t.tgname::pg_catalog.text, t.tgparentid <> 0
FROM pg_catalog.pg_trigger t
JOIN pg_catalog.pg_class c ON c.oid = t.tgrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE NOT t.tgisinternal AND ` + catalogNotSchema("n.nspname") + `
ORDER BY 1, 2, 3`

// TriggerNames lists the database's triggers by name, constraint triggers
// included, ordered by schema, table and name. Those of temporary tables are
// left out. Any role may read it.
func (d *Database) TriggerNames(ctx context.Context) ([]CatalogTrigger, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("list trigger names of database %q", d.Name), func(scan func(...any) error) (CatalogTrigger, error) {
		var x CatalogTrigger
		err := scan(&x.Table.Schema, &x.Table.Name, &x.Name, &x.Cloned)
		return x, err
	}, triggerNamesSelect)
}
