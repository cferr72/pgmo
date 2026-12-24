package pgmo

import (
	"context"
	"fmt"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Access methods
// ============================================================
//
// access_method.go reads a database's index and table access methods from
// pg_am, through the database's own pool. An access method belongs to no
// schema and has neither owner nor ACL; every role reads them all.

// AccessMethodKind is pg_am.amtype.
type AccessMethodKind string

const (
	AccessMethodIndex AccessMethodKind = "i" // TYPE INDEX
	AccessMethodTable AccessMethodKind = "t" // TYPE TABLE
)

// Keyword is what CREATE ACCESS METHOD … TYPE takes for the kind: INDEX or
// TABLE; "" for an unknown one.
func (k AccessMethodKind) Keyword() string {
	switch k {
	case AccessMethodIndex:
		return "INDEX"
	case AccessMethodTable:
		return "TABLE"
	}
	return ""
}

// AccessMethod is one access method of a database. Read it with
// Database.AccessMethods or Database.AccessMethodByName;
// Database.AccessMethodRef is a handle holding the name alone.
type AccessMethod struct {
	db *Database

	// Origin: IsSystem for initdb's (btree, heap …); Extension for one an
	// extension owns.
	Origin

	OID  OID
	Name string
	Kind AccessMethodKind

	// Handler is the handler function (amhandler).
	Handler ObjectName

	// Comment is COMMENT ON ACCESS METHOD's text, empty for none.
	Comment string
}

// Database is the Database the access method was read from.
func (a *AccessMethod) Database() *Database { return a.db }

// QualifiedName is the access method's name quoted for a statement. It has no
// schema.
func (a *AccessMethod) QualifiedName() string { return pgsql.QuoteIdent(a.Name) }

// accessMethodSelect is the pg_am read an *AccessMethod is built from, ending
// in WHERE true without an ORDER BY; scanAccessMethod reads its row.
var accessMethodSelect = `SELECT am.oid, am.amname::pg_catalog.text,
	am.oid < 16384, COALESCE(ext.extname::pg_catalog.text, ''),
	am.amtype::pg_catalog.text, ` + procedureName("fh") + `,
	COALESCE(ds.description, '')
FROM pg_catalog.pg_am am
` + procedureJoin("am.amhandler", "fh") + `
` + originJoin(catalogAccessMethod, "am.oid") + `
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = am.oid
	AND ds.classoid = 'pg_catalog.pg_am'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true`

// scanAccessMethod builds an *AccessMethod of d from one accessMethodSelect
// row.
func scanAccessMethod(d *Database, scan func(...any) error) (*AccessMethod, error) {
	a := &AccessMethod{db: d}
	var kind string
	var handler []string
	dest := []any{&a.OID, &a.Name}
	dest = append(dest, scanOrigin(&a.Origin)...)
	dest = append(dest, &kind, &handler, &a.Comment)
	if err := scan(dest...); err != nil {
		return nil, err
	}
	a.Kind, a.Handler = AccessMethodKind(kind), objectNameOf(handler)
	return a, nil
}

// accessMethodFilterColumns are an access method listing's ObjectFilter
// columns: no schema; System on the OID.
var accessMethodFilterColumns = filterColumns{
	name:      "am.amname",
	system:    "am.oid < 16384",
	extension: isExtensionMember(catalogAccessMethod, "am.oid"),
}

// AccessMethods lists the database's access methods by name, narrowed by f:
// Name on the method's name, System for initdb's, ExtensionMember for those an
// extension owns; a Schema criterion is ignored, as an access method has none.
// They are read through the database's own pool.
func (d *Database) AccessMethods(ctx context.Context, f ObjectFilter) ([]*AccessMethod, error) {
	where, args, err := f.clause(accessMethodFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("list access methods of database %q", d.Name), func(scan func(...any) error) (*AccessMethod, error) {
		return scanAccessMethod(d, scan)
	}, accessMethodSelect+where+`
ORDER BY am.amname`, args...)
}

// AccessMethodByName reads the access method name — a stored name, matched
// exactly. One the database does not hold is ErrNotFound. Use AccessMethodRef
// instead when only a handle is needed.
func (d *Database) AccessMethodByName(ctx context.Context, name string) (*AccessMethod, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readByName(ctx, q, d, scanAccessMethod, accessMethodSelect+`
	AND am.amname = $1::pg_catalog.text`, []any{name},
		notFoundf("pgmo: access method %s not found in database %q", pgsql.QuoteIdent(name), d.Name),
		fmt.Sprintf("read access method %s of database %q", pgsql.QuoteIdent(name), d.Name))
}

// AccessMethodRef returns a handle for the access method name without reading
// the catalog: Name is set and every other field is zero, OID included. It is
// not interchangeable with AccessMethodByName.
func (d *Database) AccessMethodRef(name string) *AccessMethod {
	return &AccessMethod{db: d, Name: name}
}
