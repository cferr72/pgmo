package pgmo

import (
	"context"
	"fmt"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Transforms
// ============================================================
//
// transform.go reads a database's transforms from pg_transform, through the
// database's own pool: how a procedural language takes and returns values of a
// type. A transform has neither a name nor a schema nor an owner: it is the
// pair of its type and its language, unique in the database. Every role reads
// them all.

// Transform is one transform of a database. Read it with Database.Transforms
// or Database.TransformByType; Database.TransformRef is a handle holding the
// type's and the language's names alone.
type Transform struct {
	db *Database

	// Origin: IsSystem for initdb's (none is built in); Extension for one an
	// extension owns.
	Origin

	OID OID

	// TypeOID is the type's OID; Type names it as DDL writes it, qualified
	// outside pg_catalog whatever the session's search_path.
	TypeOID OID
	Type    string

	// Language is the procedural language's name.
	Language string

	// FromSQL converts a value for the language and ToSQL one back; zero for
	// none, which leaves the language's own conversion. Each takes one argument
	// of type internal.
	FromSQL, ToSQL ObjectName

	// Comment is COMMENT ON TRANSFORM's text, empty for none.
	Comment string
}

// Database is the Database the transform was read from.
func (t *Transform) Database() *Database { return t.db }

// Signature is the transform's identity as DROP TRANSFORM and COMMENT ON
// TRANSFORM take it: "FOR app.mood LANGUAGE plperl".
func (t *Transform) Signature() string {
	return "FOR " + t.Type + " LANGUAGE " + pgsql.QuoteIdent(t.Language)
}

// transformSelect is the pg_transform read a *Transform is built from, ending
// in WHERE true without an ORDER BY; scanTransform reads its row.
var transformSelect = `SELECT tr.oid, tr.oid < 16384, COALESCE(ext.extname::pg_catalog.text, ''),
	tr.trftype, ` + typeName("tt") + `, l.lanname::pg_catalog.text,
	` + procedureName("ff") + `, ` + procedureName("tf") + `,
	COALESCE(ds.description, '')
FROM pg_catalog.pg_transform tr
` + typeJoins("JOIN", "tr.trftype", "tt") + `
JOIN pg_catalog.pg_language l ON l.oid = tr.trflang
` + procedureJoin("tr.trffromsql", "ff") + `
` + procedureJoin("tr.trftosql", "tf") + `
` + originJoin(catalogTransform, "tr.oid") + `
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = tr.oid
	AND ds.classoid = 'pg_catalog.pg_transform'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true`

// scanTransform builds a *Transform of d from one transformSelect row.
func scanTransform(d *Database, scan func(...any) error) (*Transform, error) {
	t := &Transform{db: d}
	var from, to []string
	dest := []any{&t.OID}
	dest = append(dest, scanOrigin(&t.Origin)...)
	dest = append(dest, &t.TypeOID, &t.Type, &t.Language, &from, &to, &t.Comment)
	if err := scan(dest...); err != nil {
		return nil, err
	}
	t.FromSQL, t.ToSQL = objectNameOf(from), objectNameOf(to)
	return t, nil
}

// transformFilterColumns are a transform listing's ObjectFilter columns: it has
// neither name nor schema, so only System (by OID) and ExtensionMember narrow
// it.
var transformFilterColumns = filterColumns{
	system:    "tr.oid < 16384",
	extension: isExtensionMember(catalogTransform, "tr.oid"),
}

// Transforms lists the database's transforms by type then language name,
// narrowed by f: System for initdb's, ExtensionMember for those an extension
// owns; Name and Schema criteria are ignored, as a transform has neither. They
// are read through the database's own pool.
func (d *Database) Transforms(ctx context.Context, f ObjectFilter) ([]*Transform, error) {
	where, args, err := f.clause(transformFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("list transforms of database %q", d.Name), func(scan func(...any) error) (*Transform, error) {
		return scanTransform(d, scan)
	}, transformSelect+where+`
ORDER BY 5, 6`, args...)
}

// TransformByType reads the transform of the type typ, by OID, for language —
// a stored name, matched exactly. A pair the database holds no transform for is
// ErrNotFound. Use TransformRef instead when only a handle is needed.
func (d *Database) TransformByType(ctx context.Context, typ OID, language string) (*Transform, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readByName(ctx, q, d, scanTransform, transformSelect+`
	AND tr.trftype = $1::pg_catalog.oid AND l.lanname = $2::pg_catalog.text`, []any{typ, language},
		notFoundf("pgmo: transform for type %d language %s not found in database %q", typ, pgsql.QuoteIdent(language), d.Name),
		fmt.Sprintf("read transform for type %d language %s of database %q", typ, pgsql.QuoteIdent(language), d.Name))
}

// TransformRef returns a handle for the transform of the type typ for language
// without reading the catalog: Type and Language are set and every other field
// is zero, OIDs included. typ is a type name as DDL writes it, qualified as the
// caller wants it resolved. It is not interchangeable with TransformByType.
func (d *Database) TransformRef(typ, language string) *Transform {
	return &Transform{db: d, Type: typ, Language: language}
}
