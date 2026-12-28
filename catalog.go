package pgmo

import (
	"context"
	"fmt"
)

// catalog.go is gosmo's Database.Catalog: one database's names in bulk, for
// a SQL editor's completion — every schema, every relation a query can
// read with its columns, every routine with its arguments and the columns a
// call in FROM returns, every type a cast or column can name, every foreign key a join can
// follow, and the search_path a bare name resolves through. One cheap snapshot, read in a few statements,
// rather than every family's full listing: nothing in it is a handle, and
// nothing in it is meant to be written through.
//
// Unlike gosmo, system schemas are part of the one snapshot: pg_catalog is
// on every search_path, so pg_class and now() are as much the editor's
// names as the user's tables, and information_schema is a schema like any
// other. Other sessions' temporary schemas and the TOAST schemas are left
// out: nothing a query names lives there.

// Catalog is a database's names, as Database.Catalog reads them.
type Catalog struct {
	// SearchPath is the schemas a bare name resolves through, in order, as
	// current_schemas(true) reports them on the database's pool: the
	// implicit pg_catalog included where the path does not name it, $user
	// expanded, and schemas that do not exist left out. A session that
	// changes its search_path resolves differently; its caller passes that
	// session's path instead.
	SearchPath []string

	// Schemas is every schema's name, sorted.
	Schemas []string

	// Relations is every table (partitioned too), view, materialized view
	// and foreign table, ordered by schema and name.
	Relations []CatalogRelation

	// Sequences is every sequence, ordered by schema and name: with Relations,
	// all a FROM can name without calling it. Apart because a sequence is
	// seldom what a query means to read.
	Sequences []ObjectName

	// IdentitySequences are the ones of Sequences that belong to an identity
	// column. The server refuses to drop one, CASCADE or not, or to give it
	// another owner or schema.
	IdentitySequences []ObjectName

	// Routines is every function, procedure, aggregate and window function,
	// ordered by schema, name and OID; overloads are one entry each.
	Routines []CatalogRoutine

	// Types is every type a column or cast can name, ordered by schema and
	// name: base, enum, range, multirange and composite types and domains,
	// without the implicit array types and the row types of relations other
	// than composite types (as Database.Types lists them).
	Types []CatalogType

	// ForeignKeys is every foreign key, ordered by schema, table and name.
	// The copies the server keeps for partitions are left out: a key of a
	// partitioned table, or one referencing it, holds for each partition
	// (CatalogRelation.PartitionOf) under the same column names.
	ForeignKeys []CatalogForeignKey

	// ForeignKeysErr is why ForeignKeys could not be read. It costs the rest
	// of the snapshot nothing: Catalog itself still succeeds.
	ForeignKeysErr error
}

// CatalogRelation is one relation in a Catalog.
type CatalogRelation struct {
	Schema, Name string

	// Kind is "table", "partitioned table", "view", "materialized view" or
	// "foreign table".
	Kind string

	// PartitionOf is the partitioned table a partition is attached to; zero
	// for any other relation.
	PartitionOf ObjectName

	// Columns are the relation's columns in attnum order, dropped and
	// system columns left out.
	Columns []CatalogColumn
}

// CatalogForeignKey is one foreign key in a Catalog.
type CatalogForeignKey struct {
	Name string

	// Table is the table the key is on, Referenced the one it references.
	Table, Referenced ObjectName

	// Columns and ReferencedColumns pair by position, in the key's order.
	Columns, ReferencedColumns []string

	// Period reports a temporal key (18+): its last column pair is ranges,
	// matched by containment (PERIOD) rather than equality.
	Period bool
}

// CatalogConstraint is one constraint of a table, by name: what ALTER TABLE ...
// DROP CONSTRAINT and ON CONFLICT ON CONSTRAINT name. Table.Constraints has the
// full definitions.
type CatalogConstraint struct {
	// Table is the table, partitioned or foreign ones included, it is on.
	Table ObjectName
	Name  string
	Kind  ConstraintKind

	// Inherited reports a constraint a parent table has too (coninhcount), a
	// partition's copy included: the server refuses to drop it here, even when
	// the table also declares it itself.
	Inherited bool

	// Deferrable reports a DEFERRABLE one, which no ON CONFLICT can name.
	Deferrable bool
}

// CatalogColumn is one column of a CatalogRelation or of a routine's
// result.
type CatalogColumn struct {
	Name string

	// Type is format_type's text: "integer", "character varying(40)",
	// "public.mood" — schema-qualified only where the session's
	// search_path does not find the type.
	Type string

	// NotNull is attnotnull; always false for a routine's result column.
	NotNull bool

	// Identity and Generated are the column's kinds of each, IdentityNone and
	// GeneratedNone for a routine's result column. An INSERT gives no value to
	// a column that is IdentityAlways or generated; a view's column does not
	// say what the column under it is.
	Identity  IdentityKind
	Generated GeneratedKind
}

// CatalogRoutine is one routine in a Catalog.
type CatalogRoutine struct {
	OID          OID
	Schema, Name string

	// Kind is "function", "procedure", "aggregate" or "window function".
	Kind string

	// Returns is format_type's text for the result type ("integer",
	// "record", "void"); empty for a procedure.
	Returns string

	// ReturnsSet reports a set-returning function (RETURNS SETOF, RETURNS
	// TABLE).
	ReturnsSet bool

	// Arguments are the routine's arguments in declaration order, the outputs
	// (OUT, TABLE) included; nil when it has none.
	Arguments []CatalogArgument

	// Columns are what a call in FROM yields as columns: the OUT, INOUT and
	// TABLE parameters in order, or, for a function returning a composite
	// type, that type's attributes. Nil when the result is one unnamed
	// column (a scalar) or a bare record.
	Columns []CatalogColumn
}

// CatalogArgument is one argument of a CatalogRoutine.
type CatalogArgument struct {
	// Name is empty for an unnamed argument.
	Name string

	// Type is format_type's text, as CatalogColumn.Type.
	Type string

	Mode ArgumentMode

	// HasDefault reports an input a call may leave out.
	HasDefault bool
}

// CatalogType is one type in a Catalog.
type CatalogType struct {
	Schema, Name string

	// Domain reports a domain rather than a type.
	Domain bool
}

// catalogNotSchema excludes the schemas nothing a query names lives in:
// TOAST tables and other sessions' temporary objects.
func catalogNotSchema(nspname string) string {
	return fmt.Sprintf("%s !~ '^pg_(toast|temp_|toast_temp_)'", nspname)
}

var catalogSearchPathSelect = `SELECT pg_catalog.current_schemas(true)::pg_catalog.text[]`

var catalogSchemasSelect = `SELECT n.nspname::pg_catalog.text
FROM pg_catalog.pg_namespace n
WHERE ` + catalogNotSchema("n.nspname") + `
ORDER BY 1`

// catalogRelationsSelect aggregates each relation's columns into arrays, so
// a relation is one row however many columns it has.
var catalogRelationsSelect = `SELECT n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	CASE c.relkind WHEN 'p' THEN 'partitioned table' WHEN 'v' THEN 'view'
		WHEN 'm' THEN 'materialized view' WHEN 'f' THEN 'foreign table' ELSE 'table' END,
	COALESCE(pn.nspname::pg_catalog.text, ''), COALESCE(pc.relname::pg_catalog.text, ''),
	COALESCE(a.names, '{}'), COALESCE(a.types, '{}'), COALESCE(a.nonnull, '{}'),
	COALESCE(a.identities, '{}'), COALESCE(a.generated, '{}')
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_inherits i ON i.inhrelid = c.oid AND c.relispartition
LEFT JOIN pg_catalog.pg_class pc ON pc.oid = i.inhparent
LEFT JOIN pg_catalog.pg_namespace pn ON pn.oid = pc.relnamespace
LEFT JOIN LATERAL (
	SELECT pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum),
		pg_catalog.array_agg(pg_catalog.format_type(a.atttypid, a.atttypmod) ORDER BY a.attnum),
		pg_catalog.array_agg(a.attnotnull ORDER BY a.attnum),
		pg_catalog.array_agg(a.attidentity::pg_catalog.text ORDER BY a.attnum),
		pg_catalog.array_agg(a.attgenerated::pg_catalog.text ORDER BY a.attnum)
	FROM pg_catalog.pg_attribute a
	WHERE a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
) AS a(names, types, nonnull, identities, generated) ON true
WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND ` + catalogNotSchema("n.nspname") + `
ORDER BY 1, 2`

var catalogSequencesSelect = `SELECT n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	EXISTS (SELECT FROM pg_catalog.pg_depend dep
		WHERE dep.classid = 'pg_catalog.pg_class'::pg_catalog.regclass AND dep.objid = c.oid AND dep.objsubid = 0
			AND dep.refclassid = 'pg_catalog.pg_class'::pg_catalog.regclass AND dep.deptype = 'i')
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'S' AND ` + catalogNotSchema("n.nspname") + `
ORDER BY 1, 2`

// catalogRoutinesSelect reads a routine's result columns from its OUT,
// INOUT and TABLE parameters (proargmodes o, b, t) or, with none, from the
// composite type it returns. unnest with several arguments is grammar, not
// a function, and cannot be schema-qualified: ROWS FROM over three
// qualified unnest calls is the same zip. Its arguments are proallargtypes,
// NULL (as proargmodes is) when every one is IN: proargtypes has them then.
var catalogRoutinesSelect = `SELECT p.oid, n.nspname::pg_catalog.text, p.proname::pg_catalog.text,
	CASE p.prokind WHEN 'p' THEN 'procedure' WHEN 'a' THEN 'aggregate' WHEN 'w' THEN 'window function' ELSE 'function' END,
	CASE WHEN p.prokind = 'p' THEN '' ELSE pg_catalog.format_type(p.prorettype, NULL) END,
	p.proretset,
	COALESCE(o.names, r.names, '{}'), COALESCE(o.types, r.types, '{}'),
	COALESCE(g.names, '{}'), COALESCE(g.types, '{}'), COALESCE(g.modes, '{}'), p.pronargdefaults::integer
FROM pg_catalog.pg_proc p
JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
LEFT JOIN LATERAL (
	SELECT pg_catalog.array_agg(COALESCE(a.name, '') ORDER BY a.n),
		pg_catalog.array_agg(pg_catalog.format_type(a.type, NULL) ORDER BY a.n)
	FROM ROWS FROM (pg_catalog.unnest(p.proargnames), pg_catalog.unnest(p.proargmodes),
		pg_catalog.unnest(p.proallargtypes)) WITH ORDINALITY AS a(name, mode, type, n)
	WHERE a.mode IN ('o', 'b', 't')
) AS o(names, types) ON true
LEFT JOIN LATERAL (
	SELECT pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum),
		pg_catalog.array_agg(pg_catalog.format_type(a.atttypid, a.atttypmod) ORDER BY a.attnum)
	FROM pg_catalog.pg_type t
	JOIN pg_catalog.pg_attribute a ON a.attrelid = t.typrelid
	WHERE t.oid = p.prorettype AND t.typrelid <> 0 AND a.attnum > 0 AND NOT a.attisdropped
) AS r(names, types) ON true
LEFT JOIN LATERAL (
	SELECT pg_catalog.array_agg(COALESCE(a.name, '') ORDER BY a.n),
		pg_catalog.array_agg(pg_catalog.format_type(a.type, NULL) ORDER BY a.n),
		pg_catalog.array_agg(COALESCE(a.mode, 'i')::pg_catalog.text ORDER BY a.n)
	FROM ROWS FROM (pg_catalog.unnest(COALESCE(p.proallargtypes, p.proargtypes::pg_catalog.oid[])),
		pg_catalog.unnest(p.proargnames), pg_catalog.unnest(p.proargmodes)) WITH ORDINALITY AS a(type, name, mode, n)
) AS g(names, types, modes) ON true
WHERE ` + catalogNotSchema("n.nspname") + `
ORDER BY 2, 3, 1`

// catalogTypesSelect leaves out what Database.Types does: an array type
// (the typarray of its element) and a relation's row type.
var catalogTypesSelect = `SELECT n.nspname::pg_catalog.text, t.typname::pg_catalog.text, t.typtype = 'd'
FROM pg_catalog.pg_type t
JOIN pg_catalog.pg_namespace n ON n.oid = t.typnamespace
LEFT JOIN pg_catalog.pg_class r ON r.oid = t.typrelid
WHERE (t.typrelid = 0 OR r.relkind = 'c')
	AND NOT EXISTS (SELECT FROM pg_catalog.pg_type e WHERE e.typarray = t.oid)
	AND ` + catalogNotSchema("n.nspname") + `
ORDER BY 1, 2`

// catalogForeignKeysQuery reads the foreign keys but a partition's copies
// (conparentid), for a server at num: conperiod is 18+.
func catalogForeignKeysQuery(num int) string {
	return `SELECT co.conname::pg_catalog.text,
	n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	fn.nspname::pg_catalog.text, fc.relname::pg_catalog.text,
	` + constraintColumns("co.conkey", "co.conrelid") + `,
	` + constraintColumns("co.confkey", "co.confrelid") + `,
	` + colSince(num, PostgreSQL18, "co.conperiod", "false") + `
FROM pg_catalog.pg_constraint co
JOIN pg_catalog.pg_class c ON c.oid = co.conrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_class fc ON fc.oid = co.confrelid
JOIN pg_catalog.pg_namespace fn ON fn.oid = fc.relnamespace
WHERE co.contype = 'f' AND co.conparentid = 0 AND ` + catalogNotSchema("n.nspname") + `
ORDER BY 2, 3, 1`
}

// tableConstraintsSelect leaves out constraint triggers ('t'), which are
// triggers, and a domain's constraints, which have no conrelid. NOT NULL ones
// ('n') have rows from 18.
var tableConstraintsSelect = `SELECT n.nspname::pg_catalog.text, c.relname::pg_catalog.text, co.conname::pg_catalog.text,
	co.contype::pg_catalog.text, co.coninhcount > 0, co.condeferrable
FROM pg_catalog.pg_constraint co
JOIN pg_catalog.pg_class c ON c.oid = co.conrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE co.contype <> 't' AND NOT ` + systemSchema("n.nspname") + `
ORDER BY 1, 2, 3`

// TableConstraints lists the constraints of every table in the database's
// non-system schemas, ordered by table then name: keys, unique, foreign key,
// check and exclusion constraints and, from 18, NOT NULL ones. It is apart from
// Catalog, so that a failure of either leaves the other usable, and like it
// sees every name whatever the role's privileges.
func (d *Database) TableConstraints(ctx context.Context) ([]CatalogConstraint, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("list table constraints of database %q", d.Name), func(scan func(...any) error) (CatalogConstraint, error) {
		var c CatalogConstraint
		var kind string
		err := scan(&c.Table.Schema, &c.Table.Name, &c.Name, &kind, &c.Inherited, &c.Deferrable)
		c.Kind = ConstraintKind(kind)
		return c, err
	}, tableConstraintsSelect)
}

// Catalog reads the database's names in bulk (see Catalog), through the
// database's own pool. The catalogs are readable by every role, so it sees
// every name whatever the role's privileges; whether the role may read a
// relation is the server's to say when the query runs.
func (d *Database) Catalog(ctx context.Context) (*Catalog, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	what := fmt.Sprintf("read the catalog of database %q", d.Name)
	cat := &Catalog{}
	if err := queryRowScan(ctx, q, catalogSearchPathSelect, nil, &cat.SearchPath); err != nil {
		return nil, wrapRead(what, err)
	}
	if cat.Schemas, err = scanRows(ctx, q, what, func(scan func(...any) error) (string, error) {
		var s string
		err := scan(&s)
		return s, err
	}, catalogSchemasSelect); err != nil {
		return nil, err
	}
	if cat.Relations, err = scanRows(ctx, q, what, func(scan func(...any) error) (CatalogRelation, error) {
		var r CatalogRelation
		var names, types, identities, generated []string
		var notNull []bool
		if err := scan(&r.Schema, &r.Name, &r.Kind, &r.PartitionOf.Schema, &r.PartitionOf.Name, &names, &types, &notNull,
			&identities, &generated); err != nil {
			return r, err
		}
		r.Columns = catalogColumns(names, types, notNull)
		for i := range r.Columns[:min(len(r.Columns), len(identities), len(generated))] {
			r.Columns[i].Identity, r.Columns[i].Generated = IdentityKind(identities[i]), GeneratedKind(generated[i])
		}
		return r, nil
	}, catalogRelationsSelect); err != nil {
		return nil, err
	}
	if cat.Sequences, err = scanRows(ctx, q, what, func(scan func(...any) error) (ObjectName, error) {
		var n ObjectName
		var identity bool
		err := scan(&n.Schema, &n.Name, &identity)
		if identity {
			cat.IdentitySequences = append(cat.IdentitySequences, n)
		}
		return n, err
	}, catalogSequencesSelect); err != nil {
		return nil, err
	}
	if cat.Routines, err = scanRows(ctx, q, what, func(scan func(...any) error) (CatalogRoutine, error) {
		var r CatalogRoutine
		var names, types, argNames, argTypes, argModes []string
		var defaults int
		if err := scan(&r.OID, &r.Schema, &r.Name, &r.Kind, &r.Returns, &r.ReturnsSet, &names, &types,
			&argNames, &argTypes, &argModes, &defaults); err != nil {
			return r, err
		}
		r.Columns = catalogColumns(names, types, nil)
		r.Arguments = catalogArguments(argNames, argTypes, argModes, defaults)
		return r, nil
	}, catalogRoutinesSelect); err != nil {
		return nil, err
	}
	if cat.Types, err = scanRows(ctx, q, what, func(scan func(...any) error) (CatalogType, error) {
		var t CatalogType
		err := scan(&t.Schema, &t.Name, &t.Domain)
		return t, err
	}, catalogTypesSelect); err != nil {
		return nil, err
	}
	// Last, so that a read cut short by ctx has cost the others nothing.
	cat.ForeignKeys, cat.ForeignKeysErr = scanRows(ctx, q, fmt.Sprintf("read the foreign keys of database %q", d.Name),
		func(scan func(...any) error) (CatalogForeignKey, error) {
			var k CatalogForeignKey
			err := scan(&k.Name, &k.Table.Schema, &k.Table.Name, &k.Referenced.Schema, &k.Referenced.Name,
				&k.Columns, &k.ReferencedColumns, &k.Period)
			return k, err
		}, catalogForeignKeysQuery(int(d.server.version)))
	return cat, nil
}

// catalogColumns zips the per-column arrays a catalog row aggregates. A
// short array (never, from the queries above) yields fewer columns rather
// than an index panic; a missing notNull reads false.
func catalogColumns(names, types []string, notNull []bool) []CatalogColumn {
	n := min(len(names), len(types))
	if n == 0 {
		return nil
	}
	cols := make([]CatalogColumn, n)
	for i := range n {
		cols[i] = CatalogColumn{Name: names[i], Type: types[i]}
		if i < len(notNull) {
			cols[i].NotNull = notNull[i]
		}
	}
	return cols
}

// catalogArguments zips a routine's argument arrays. The defaults are those of
// its last inputs.
func catalogArguments(names, types, modes []string, defaults int) []CatalogArgument {
	n := min(len(names), len(types), len(modes))
	if n == 0 {
		return nil
	}
	args := make([]CatalogArgument, n)
	for i := n - 1; i >= 0; i-- {
		args[i] = CatalogArgument{Name: names[i], Type: types[i], Mode: ArgumentMode(modes[i])}
		if defaults > 0 && args[i].Mode.IsInput() {
			args[i].HasDefault = true
			defaults--
		}
	}
	return args
}
