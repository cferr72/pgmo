package pgmo

import (
	"context"
	"fmt"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Extended statistics objects
// ============================================================
//
// statistics.go reads extended statistics objects (CREATE STATISTICS,
// PLAN.md P5.2) from pg_statistic_ext: statistics the planner keeps over
// several columns or expressions of one table or materialized view. Unlike
// SQL Server's statistics, a statistics object is not part of its table: it
// lives in a schema of its own (often the table's), has an owner, and is
// named without the table. The statistics gathered for it (pg_statistic_ext
// _data, readable through pg_stats_ext) are ANALYZE's, not read here.

// StatisticsKind is one pg_statistic_ext.stxkind code: a statistic the
// object gathers.
type StatisticsKind string

const (
	StatisticsNDistinct    StatisticsKind = "d" // ndistinct: distinct counts of column combinations
	StatisticsDependencies StatisticsKind = "f" // dependencies: functional dependencies
	StatisticsMCV          StatisticsKind = "m" // mcv: most-common-value lists
	StatisticsExpressions  StatisticsKind = "e" // per-expression statistics, kept whenever there is an expression
)

// String names the kind as CREATE STATISTICS's kind list spells it:
// ndistinct, dependencies, mcv; expressions, which has no keyword (the
// server adds it); an unknown code reads StatisticsKind("x").
func (k StatisticsKind) String() string {
	switch k {
	case StatisticsNDistinct:
		return "ndistinct"
	case StatisticsDependencies:
		return "dependencies"
	case StatisticsMCV:
		return "mcv"
	case StatisticsExpressions:
		return "expressions"
	}
	return fmt.Sprintf("StatisticsKind(%q)", string(k))
}

// StatisticsObject is one extended statistics object, as
// Table.StatisticsObjects, MaterializedView.StatisticsObjects or
// Database.StatisticsObjectByName read it; Database.StatisticsObjectRef is
// a handle holding the names alone.
type StatisticsObject struct {
	db *Database

	// Origin is the object's own: IsSystem for one in a system schema,
	// Extension for one an extension owns.
	Origin

	OID    OID
	Schema string
	Name   string
	Owner  string

	// Table is the table or materialized view it is on, and TableKind says
	// which.
	Table     ObjectName
	TableKind RelationKind

	// Kinds are the statistics gathered, in stored order.
	Kinds []StatisticsKind

	// Columns are its plain columns in attnum order, nil for none;
	// Expressions its expressions as pg_get_statisticsobjdef_expressions
	// renders them, nil for none.
	Columns     []string
	Expressions []string

	// StatisticsTarget is ALTER STATISTICS … SET STATISTICS's value, -1 for
	// the default (the largest of its columns' targets).
	StatisticsTarget int

	// Definition is the CREATE STATISTICS statement as
	// pg_get_statisticsobjdef renders it: the object's own name always
	// schema-qualified, the table as the session's search_path sees it.
	Definition string

	// Comment is COMMENT ON STATISTICS's text, empty for none.
	Comment string
}

// Database is the database holding the statistics object.
func (s *StatisticsObject) Database() *Database { return s.db }

// QualifiedName is the object's name quoted for a statement: schema.name.
func (s *StatisticsObject) QualifiedName() string { return pgsql.QualifiedName(s.Schema, s.Name) }

// Address is the statistics object's address: pg_statistic_ext, its OID.
func (s *StatisticsObject) Address() ObjectAddress {
	return ObjectAddress{Catalog: "pg_statistic_ext", OID: s.OID}
}

// statisticsObjectSelect reads statistics objects with their table's
// names; a caller adds the WHERE clause and the order. stxstattarget is
// int4 to 16 and a nullable int2 from 17 (NULL the default, -1 before):
// COALESCE reads both.
var statisticsObjectSelect = `SELECT s.oid, n.nspname::pg_catalog.text, s.stxname::pg_catalog.text,
	` + originJoinColumns("n.nspname") + `,
	pg_catalog.pg_get_userbyid(s.stxowner)::pg_catalog.text,
	tn.nspname::pg_catalog.text, c.relname::pg_catalog.text, c.relkind::pg_catalog.text,
	ARRAY(SELECT k::pg_catalog.text FROM pg_catalog.unnest(s.stxkind) WITH ORDINALITY AS u(k, i) ORDER BY u.i),
	ARRAY(SELECT a.attname::pg_catalog.text
		FROM pg_catalog.unnest(s.stxkeys::pg_catalog.int2[]) WITH ORDINALITY AS u(num, i)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = s.stxrelid AND a.attnum = u.num
		ORDER BY u.i),
	COALESCE(pg_catalog.pg_get_statisticsobjdef_expressions(s.oid), '{}'),
	COALESCE(s.stxstattarget::pg_catalog.int4, -1),
	pg_catalog.pg_get_statisticsobjdef(s.oid),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_statistic_ext s
JOIN pg_catalog.pg_namespace n ON n.oid = s.stxnamespace
JOIN pg_catalog.pg_class c ON c.oid = s.stxrelid
JOIN pg_catalog.pg_namespace tn ON tn.oid = c.relnamespace
` + originJoin(catalogStatisticExt, "s.oid") + `
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = s.oid
	AND ds.classoid = 'pg_catalog.pg_statistic_ext'::pg_catalog.regclass AND ds.objsubid = 0`

// relationStatisticsObjectsQuery reads the statistics objects on the
// relation $1, by schema then name.
var relationStatisticsObjectsQuery = statisticsObjectSelect + `
WHERE s.stxrelid = $1
ORDER BY n.nspname, s.stxname`

// scanStatisticsObject builds a *StatisticsObject of d from one
// statisticsObjectSelect row.
func scanStatisticsObject(d *Database, scan func(...any) error) (*StatisticsObject, error) {
	s := &StatisticsObject{db: d}
	var kind string
	var kinds []string
	dest := []any{&s.OID, &s.Schema, &s.Name}
	dest = append(dest, scanOrigin(&s.Origin)...)
	dest = append(dest, &s.Owner, &s.Table.Schema, &s.Table.Name, &kind, &kinds, &s.Columns, &s.Expressions,
		&s.StatisticsTarget, &s.Definition, &s.Comment)
	if err := scan(dest...); err != nil {
		return nil, err
	}
	s.TableKind = RelationKind(kind)
	for _, k := range kinds {
		s.Kinds = append(s.Kinds, StatisticsKind(k))
	}
	if len(s.Columns) == 0 {
		s.Columns = nil
	}
	if len(s.Expressions) == 0 {
		s.Expressions = nil
	}
	return s, nil
}

// relationStatisticsObjects reads the statistics objects on the relation
// oid in d; what names the read.
func relationStatisticsObjects(ctx context.Context, d *Database, oid OID, what string) ([]*StatisticsObject, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, what, func(scan func(...any) error) (*StatisticsObject, error) {
		return scanStatisticsObject(d, scan)
	}, relationStatisticsObjectsQuery, oid)
}

// StatisticsObjects reads the extended statistics objects on the table, by
// schema then name; they may live in a schema other than the table's. A
// TableRef is refused (ErrHandleNotLoaded).
func (t *Table) StatisticsObjects(ctx context.Context) ([]*StatisticsObject, error) {
	if err := t.requireLoaded("list statistics objects of table"); err != nil {
		return nil, err
	}
	return relationStatisticsObjects(ctx, t.db, t.OID, "list statistics objects of table "+t.QualifiedName())
}

// StatisticsObjects reads the extended statistics objects on the
// materialized view, as a table's are read (Table.StatisticsObjects). A
// MaterializedViewRef is refused (ErrHandleNotLoaded).
func (m *MaterializedView) StatisticsObjects(ctx context.Context) ([]*StatisticsObject, error) {
	if err := m.requireLoaded("list statistics objects of materialized view"); err != nil {
		return nil, err
	}
	return relationStatisticsObjects(ctx, m.db, m.OID, "list statistics objects of materialized view "+m.QualifiedName())
}

// StatisticsObjects reads the extended statistics objects on the foreign
// table, as a table's are read (Table.StatisticsObjects). A ForeignTableRef is
// refused (ErrHandleNotLoaded).
func (f *ForeignTable) StatisticsObjects(ctx context.Context) ([]*StatisticsObject, error) {
	if err := f.requireLoaded("list statistics objects of foreign table"); err != nil {
		return nil, err
	}
	return relationStatisticsObjects(ctx, f.db, f.OID, "list statistics objects of foreign table "+f.QualifiedName())
}

// StatisticsObjectByName reads the statistics object schema.name — stored
// names, matched exactly (fold typed input with pgsql.FoldIdent first).
// schema is required (ErrSchemaRequired); one the database does not hold is
// ErrNotFound. Use StatisticsObjectRef instead when only a handle is
// needed.
func (d *Database) StatisticsObjectByName(ctx context.Context, schema, name string) (*StatisticsObject, error) {
	desc := pgsql.QualifiedName(schema, name)
	if schema == "" {
		return nil, fmt.Errorf("pgmo: read statistics object %s: %w", desc, ErrSchemaRequired)
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readByName(ctx, q, d, scanStatisticsObject, statisticsObjectSelect+`
WHERE n.nspname = $1::pg_catalog.text AND s.stxname = $2::pg_catalog.text`,
		[]any{schema, name},
		notFoundf("pgmo: statistics object %s not found in database %q", desc, d.Name),
		fmt.Sprintf("read statistics object %s of database %q", desc, d.Name))
}

// StatisticsObjectRef returns a handle for the statistics object
// schema.name without reading the catalog: Schema and Name are set and
// every other field is zero, OID included. It is not interchangeable with
// StatisticsObjectByName.
func (d *Database) StatisticsObjectRef(schema, name string) *StatisticsObject {
	return &StatisticsObject{db: d, Schema: schema, Name: name}
}
