package pgmo

import (
	"context"
	"fmt"
	"strconv"
)

// ============================================================
// Large objects
// ============================================================
//
// large_object.go reads one large object's owner, privileges and comment
// from pg_largeobject_metadata, through the database's own pool: what GRANT
// ON LARGE OBJECT changes. A large object has no name, only its OID, and a
// database may hold millions, so there is no listing. Its data
// (pg_largeobject) is not read. The metadata is readable by every role.

// LargeObject is one large object of a database, read with
// Database.LargeObjectByOID.
type LargeObject struct {
	db *Database

	OID OID

	// Owner is the owning role's name (lomowner).
	Owner string

	// Privileges are the object's ACL (SELECT, UPDATE), per grantee, in
	// stored order. One never set reads as the hard-wired default: the
	// owner's alone.
	Privileges []PrivilegeGrant

	// Comment is COMMENT ON LARGE OBJECT's text, empty for none.
	Comment string
}

// Database is the Database the large object was read from.
func (l *LargeObject) Database() *Database { return l.db }

// Securable is the object as ApplyPrivileges grants on it.
func (l *LargeObject) Securable() Securable {
	return Securable{Kind: SecurableLargeObject, Name: strconv.FormatUint(uint64(l.OID), 10)}
}

// largeObjectQuery is the large object $1. A comment's class is
// pg_largeobject, not the metadata's catalog. Checked on pg15 and pg18.
var largeObjectQuery = `SELECT m.oid, pg_catalog.pg_get_userbyid(m.lomowner)::pg_catalog.text,
	` + aclColumns("p") + `,
	COALESCE(ds.description, '')
FROM pg_catalog.pg_largeobject_metadata m
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = m.oid
	AND ds.classoid = 'pg_catalog.pg_largeobject'::pg_catalog.regclass AND ds.objsubid = 0
` + aclLateral("COALESCE(m.lomacl, pg_catalog.acldefault('L', m.lomowner))", "p") + `
WHERE m.oid = $1::pg_catalog.oid`

// scanLargeObject builds a *LargeObject of d from largeObjectQuery's row.
func scanLargeObject(d *Database, scan func(...any) error) (*LargeObject, error) {
	l := &LargeObject{db: d}
	var acl privilegeArrays
	if err := scan(append(append([]any{&l.OID, &l.Owner}, acl.dest()...), &l.Comment)...); err != nil {
		return nil, err
	}
	var err error
	l.Privileges, err = acl.all()
	return l, err
}

// LargeObjectByOID reads the large object oid. One the database does not hold
// is ErrNotFound. It keys on the database's name, so it works on a
// DatabaseRef.
func (d *Database) LargeObjectByOID(ctx context.Context, oid OID) (*LargeObject, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readByName(ctx, q, d, scanLargeObject, largeObjectQuery, []any{oid},
		notFoundf("pgmo: large object %d not found in database %q", oid, d.Name),
		fmt.Sprintf("read large object %d of database %q", oid, d.Name))
}
