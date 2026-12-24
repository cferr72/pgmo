package pgmo

import (
	"context"
	"fmt"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Conversions
// ============================================================
//
// conversion.go reads a database's encoding conversions from pg_conversion,
// through the database's own pool. A conversion belongs to a schema and has an
// owner and no ACL; every role reads them all.

// Conversion is one encoding conversion of a database. Read it with
// Database.Conversions or Database.ConversionByName; Database.ConversionRef is
// a handle holding the names alone.
type Conversion struct {
	db *Database

	// Origin: IsSystem for one in a system schema (initdb's); Extension for
	// one an extension owns.
	Origin

	OID    OID
	Schema string
	Name   string

	// Owner is the owning role's name (conowner).
	Owner string

	// Source and Destination are the encodings' names, "UTF8" (conforencoding,
	// contoencoding).
	Source, Destination string

	// Function is the conversion function (conproc), whose arguments CREATE
	// CONVERSION fixes.
	Function ObjectName

	// Default reports the conversion its schema offers for the two encodings
	// (CREATE DEFAULT CONVERSION).
	Default bool

	// Comment is COMMENT ON CONVERSION's text, empty for none.
	Comment string
}

// Database is the Database the conversion was read from.
func (c *Conversion) Database() *Database { return c.db }

// QualifiedName is the conversion's name quoted for a statement: schema.name.
func (c *Conversion) QualifiedName() string { return pgsql.QualifiedName(c.Schema, c.Name) }

// conversionSelect is the pg_conversion read a *Conversion is built from,
// ending in WHERE true without an ORDER BY; scanConversion reads its row.
var conversionSelect = `SELECT cv.oid, n.nspname::pg_catalog.text, cv.conname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(cv.conowner)::pg_catalog.text,
	` + originJoinColumns("n.nspname") + `,
	pg_catalog.pg_encoding_to_char(cv.conforencoding)::pg_catalog.text,
	pg_catalog.pg_encoding_to_char(cv.contoencoding)::pg_catalog.text,
	` + procedureName("cf") + `, cv.condefault,
	COALESCE(ds.description, '')
FROM pg_catalog.pg_conversion cv
JOIN pg_catalog.pg_namespace n ON n.oid = cv.connamespace
` + procedureJoin("cv.conproc", "cf") + `
` + originJoin(catalogConversion, "cv.oid") + `
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = cv.oid
	AND ds.classoid = 'pg_catalog.pg_conversion'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true`

// scanConversion builds a *Conversion of d from one conversionSelect row.
func scanConversion(d *Database, scan func(...any) error) (*Conversion, error) {
	c := &Conversion{db: d}
	var function []string
	dest := []any{&c.OID, &c.Schema, &c.Name, &c.Owner}
	dest = append(dest, scanOrigin(&c.Origin)...)
	dest = append(dest, &c.Source, &c.Destination, &function, &c.Default, &c.Comment)
	if err := scan(dest...); err != nil {
		return nil, err
	}
	c.Function = objectNameOf(function)
	return c, nil
}

// conversionFilterColumns are a conversion listing's ObjectFilter columns.
var conversionFilterColumns = filterColumns{
	name:      "cv.conname",
	schema:    "n.nspname",
	system:    systemSchema("n.nspname"),
	extension: isExtensionMember(catalogConversion, "cv.oid"),
}

// Conversions lists the database's conversions by schema then name, narrowed
// by f: Name on the conversion's name, Schema on its schema's, System for
// those in a system schema (initdb's), ExtensionMember for those an extension
// owns. They are read through the database's own pool.
func (d *Database) Conversions(ctx context.Context, f ObjectFilter) ([]*Conversion, error) {
	where, args, err := f.clause(conversionFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("list conversions of database %q", d.Name), func(scan func(...any) error) (*Conversion, error) {
		return scanConversion(d, scan)
	}, conversionSelect+where+`
ORDER BY n.nspname, cv.conname`, args...)
}

// ConversionByName reads the conversion schema.name — stored names, matched
// exactly (fold typed input with pgsql.FoldIdent first). schema is required
// (ErrSchemaRequired). One the database does not hold is ErrNotFound. Use
// ConversionRef instead when only a handle is needed.
func (d *Database) ConversionByName(ctx context.Context, schema, name string) (*Conversion, error) {
	qualified := pgsql.QualifiedName(schema, name)
	if schema == "" {
		return nil, fmt.Errorf("pgmo: read conversion %q: %w", name, ErrSchemaRequired)
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readByName(ctx, q, d, scanConversion, conversionSelect+`
	AND n.nspname = $1::pg_catalog.text AND cv.conname = $2::pg_catalog.text`, []any{schema, name},
		notFoundf("pgmo: conversion %s not found in database %q", qualified, d.Name),
		fmt.Sprintf("read conversion %s of database %q", qualified, d.Name))
}

// ConversionRef returns a handle for the conversion schema.name without
// reading the catalog: Schema and Name are set and every other field is zero,
// OID included. It is not interchangeable with ConversionByName.
func (d *Database) ConversionRef(schema, name string) *Conversion {
	return &Conversion{db: d, Schema: schema, Name: name}
}
