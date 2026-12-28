package pgmo

import (
	"context"
	"fmt"
	"strings"
)

// ============================================================
// Privileges and default privileges
// ============================================================
//
// privileges.go reads PostgreSQL's access control lists (P4.3, for
// every family after it). Where SQL Server keeps one row per permission in
// sys.database_permissions, PostgreSQL keeps an aclitem[] on the object's own
// catalog row (nspacl, relacl, proacl…): one item per (grantee, grantor), each
// a set of privilege bits with a grant-option bit apiece. pgmo never parses
// the aclitem text — role names in it are quoted by rules of its own — but
// has the server explode it (aclexplode: one row per privilege, the grantee
// and grantor as OIDs, 0 for PUBLIC), so the result is the same on every
// release and names come from the catalog.
//
// A NULL ACL is not "no privileges": it is the object kind's hard-wired
// default (acldefault) — the owner holds everything, and PUBLIC holds
// EXECUTE on a function, USAGE on a type or language, CONNECT and TEMPORARY
// on a database. A family reads COALESCE(acl, acldefault(kind, owner)), so
// its Privileges are what the server checks, and says apart whether the
// ACL was ever set.
//
// Default privileges (pg_default_acl, ALTER DEFAULT PRIVILEGES) are the
// ACLs objects a role creates later will start with. A row names the role
// (FOR ROLE), a schema or none (IN SCHEMA), and an object type; its ACL has
// a different meaning by scope, which DefaultPrivileges documents.

// Privilege is one privilege as aclexplode names it: SELECT, INSERT, USAGE,
// CREATE… It is the server's text, so a privilege a later release adds is
// still read.
type Privilege string

// The privileges PostgreSQL 15–18 know. Which an object kind accepts is the
// kind's: a schema takes USAGE and CREATE, a table SELECT through MAINTAIN.
const (
	PrivilegeSelect      Privilege = "SELECT"
	PrivilegeInsert      Privilege = "INSERT"
	PrivilegeUpdate      Privilege = "UPDATE"
	PrivilegeDelete      Privilege = "DELETE"
	PrivilegeTruncate    Privilege = "TRUNCATE"
	PrivilegeReferences  Privilege = "REFERENCES"
	PrivilegeTrigger     Privilege = "TRIGGER"
	PrivilegeMaintain    Privilege = "MAINTAIN" // tables and materialized views, 17+
	PrivilegeExecute     Privilege = "EXECUTE"
	PrivilegeUsage       Privilege = "USAGE"
	PrivilegeCreate      Privilege = "CREATE"
	PrivilegeConnect     Privilege = "CONNECT"
	PrivilegeTemporary   Privilege = "TEMPORARY"
	PrivilegeSet         Privilege = "SET"          // parameters, 15+
	PrivilegeAlterSystem Privilege = "ALTER SYSTEM" // parameters, 15+
)

// PrivilegeGrant is one privilege an ACL grants: Grantee holds Privilege on
// the object, as granted by Grantor.
type PrivilegeGrant struct {
	// Grantee is the role holding the privilege, empty for PUBLIC (every
	// role). No role can be named PUBLIC's way: the server reserves
	// "public" as a role name.
	Grantee string

	// Grantor is the role the grant is recorded as made by: the object's
	// owner, or a role holding the privilege WITH GRANT OPTION. A grant by a
	// superuser is recorded as the owner's.
	Grantor string

	Privilege Privilege

	// Grantable is WITH GRANT OPTION: Grantee may grant Privilege to others.
	Grantable bool
}

// IsPublic reports a grant to PUBLIC.
func (g PrivilegeGrant) IsPublic() bool { return g.Grantee == "" }

// aclExploded is the FROM item exploding the aclitem[] expression acl into
// one row per privilege, aliased a(grantor, grantee, privilege, grantable,
// n): n is the row's place in the ACL — items in stored order, each item's
// privileges in the server's bit order — so aggregates ordered by it keep
// the catalog's order.
func aclExploded(acl string) string {
	return `pg_catalog.aclexplode(` + acl + `) WITH ORDINALITY AS a(grantor, grantee, privilege, grantable, n)`
}

// aclGranteeName is the grantee's name of an aclExploded row, the empty
// string for PUBLIC (grantee 0).
const aclGranteeName = `CASE WHEN a.grantee = 0 THEN '' ELSE pg_catalog.pg_get_userbyid(a.grantee)::pg_catalog.text END`

// aclAggregates is the SELECT list aggregating aclExploded rows into four
// parallel arrays — grantees, grantors, privileges, grantable flags — all
// ordered by order (a list of expressions ending in a.n), so they line up.
// privilegeArrays scans them.
func aclAggregates(order string) string {
	by := " ORDER BY " + order + ")"
	return `pg_catalog.array_agg(` + aclGranteeName + by + `,
		pg_catalog.array_agg(pg_catalog.pg_get_userbyid(a.grantor)::pg_catalog.text` + by + `,
		pg_catalog.array_agg(a.privilege` + by + `,
		pg_catalog.array_agg(a.grantable` + by
}

// aclLateral is a LEFT JOIN LATERAL reading the ACL expression acl as
// privilegeArrays, under alias: alias.grantees, .grantors, .privileges,
// .grantables. An empty ACL reads as four NULLs.
func aclLateral(acl, alias string) string {
	return `LEFT JOIN LATERAL (SELECT ` + aclAggregates("a.n") + `
	FROM ` + aclExploded(acl) + `) AS ` + alias + `(grantees, grantors, privileges, grantables) ON true`
}

// aclColumns are aclLateral's columns under alias, in scan order.
func aclColumns(alias string) string {
	return alias + ".grantees, " + alias + ".grantors, " + alias + ".privileges, " + alias + ".grantables"
}

// privilegeArrays are one ACL's four parallel arrays as scanned.
type privilegeArrays struct {
	grantees, grantors, privileges []string
	grantables                     []bool
}

// dest is the arrays' scan destinations, in aclColumns order.
func (a *privilegeArrays) dest() []any {
	return []any{&a.grantees, &a.grantors, &a.privileges, &a.grantables}
}

// grants zips the arrays from index lo up to hi into PrivilegeGrants.
func (a privilegeArrays) grants(lo, hi int) []PrivilegeGrant {
	if lo == hi {
		return nil
	}
	out := make([]PrivilegeGrant, 0, hi-lo)
	for i := lo; i < hi; i++ {
		out = append(out, PrivilegeGrant{Grantee: a.grantees[i], Grantor: a.grantors[i],
			Privilege: Privilege(a.privileges[i]), Grantable: a.grantables[i]})
	}
	return out
}

// check refuses arrays of different lengths, and n other arrays (parallel
// to them, as a default-privilege read's roles and object types) of a
// length of their own; it returns the common length.
func (a privilegeArrays) check(others ...int) (int, error) {
	n := len(a.grantees)
	ok := len(a.grantors) == n && len(a.privileges) == n && len(a.grantables) == n
	for _, o := range others {
		ok = ok && o == n
	}
	if !ok {
		return 0, fmt.Errorf("privilege arrays of different lengths: %d grantees, %d grantors, %d privileges, %d grant options, %v others",
			n, len(a.grantors), len(a.privileges), len(a.grantables), others)
	}
	return n, nil
}

// all is every grant the arrays hold, nil for none.
func (a privilegeArrays) all() ([]PrivilegeGrant, error) {
	n, err := a.check()
	if err != nil {
		return nil, err
	}
	return a.grants(0, n), nil
}

// DefaultPrivilegeObjectType is pg_default_acl.defaclobjtype: the kind of
// object a default-privilege entry applies to. It is the catalog's one-letter
// code, so a kind a later release adds is still read — String names the
// ones pgmo knows.
type DefaultPrivilegeObjectType string

const (
	DefaultPrivilegeTables       DefaultPrivilegeObjectType = "r" // tables, views, materialized views, foreign tables
	DefaultPrivilegeSequences    DefaultPrivilegeObjectType = "S"
	DefaultPrivilegeFunctions    DefaultPrivilegeObjectType = "f" // functions, procedures, aggregates
	DefaultPrivilegeTypes        DefaultPrivilegeObjectType = "T" // types and domains
	DefaultPrivilegeSchemas      DefaultPrivilegeObjectType = "n" // never IN SCHEMA
	DefaultPrivilegeLargeObjects DefaultPrivilegeObjectType = "L" // 18+, never IN SCHEMA
)

// String names the type as ALTER DEFAULT PRIVILEGES' ON clause spells it:
// TABLES, SEQUENCES, FUNCTIONS, TYPES, SCHEMAS, LARGE OBJECTS; an unknown
// code reads DefaultPrivilegeObjectType("x").
func (t DefaultPrivilegeObjectType) String() string {
	switch t {
	case DefaultPrivilegeTables:
		return "TABLES"
	case DefaultPrivilegeSequences:
		return "SEQUENCES"
	case DefaultPrivilegeFunctions:
		return "FUNCTIONS"
	case DefaultPrivilegeTypes:
		return "TYPES"
	case DefaultPrivilegeSchemas:
		return "SCHEMAS"
	case DefaultPrivilegeLargeObjects:
		return "LARGE OBJECTS"
	}
	return fmt.Sprintf("DefaultPrivilegeObjectType(%q)", string(t))
}

// DefaultPrivileges is one pg_default_acl entry: the privileges objects of
// ObjectType that Role creates — in Schema, or anywhere — are given when
// they are created.
//
// What Grants means depends on Schema:
//
//   - Database-wide (Schema empty, ALTER DEFAULT PRIVILEGES without IN
//     SCHEMA), Grants replaces the type's hard-wired default: it is the
//     whole ACL a new object starts with, the owner's own privileges
//     included. A REVOKE … FROM PUBLIC ON FUNCTIONS shows as an entry
//     without PUBLIC; an entry with no Grants gives new objects none.
//   - In a schema, Grants is added to the database-wide ACL (or the
//     hard-wired default); it can grant, never take away.
type DefaultPrivileges struct {
	// Role is the role whose new objects the entry applies to (FOR ROLE).
	Role string

	// Schema is the schema the entry is limited to (IN SCHEMA), empty for
	// every schema.
	Schema string

	ObjectType DefaultPrivilegeObjectType

	// Grants are the entry's ACL, in stored order. Grantor is Role
	// throughout.
	Grants []PrivilegeGrant
}

// defaultPrivilegeArrays are a set of pg_default_acl entries flattened to
// one row per privilege, in parallel arrays ordered by role name, object
// type code (byte order: S, T, r…), then ACL order: the entries' roles and object types, and their
// privileges.
type defaultPrivilegeArrays struct {
	roles, types []string
	acl          privilegeArrays
}

// dest is the arrays' scan destinations, in defaultPrivilegeColumns order.
func (a *defaultPrivilegeArrays) dest() []any {
	return append([]any{&a.roles, &a.types}, a.acl.dest()...)
}

// entries groups the arrays into one DefaultPrivileges per (role, object
// type), each in schema; nil for none.
func (a defaultPrivilegeArrays) entries(schema string) ([]DefaultPrivileges, error) {
	n, err := a.acl.check(len(a.roles), len(a.types))
	if err != nil {
		return nil, err
	}
	var out []DefaultPrivileges
	lo := 0
	for i := 1; i <= n; i++ {
		if i < n && a.roles[i] == a.roles[lo] && a.types[i] == a.types[lo] {
			continue
		}
		out = append(out, DefaultPrivileges{Role: a.roles[lo], Schema: schema,
			ObjectType: DefaultPrivilegeObjectType(a.types[lo]), Grants: a.acl.grants(lo, i)})
		lo = i
	}
	return out, nil
}

// defaultPrivilegeLateral is a LEFT JOIN LATERAL reading the
// pg_default_acl entries in the schema whose OID is the expression nspoid
// as defaultPrivilegeArrays, under alias: alias.roles, .types, then
// aclColumns(alias).
func defaultPrivilegeLateral(nspoid, alias string) string {
	order := "pg_catalog.pg_get_userbyid(d.defaclrole), d.defaclobjtype, a.n"
	by := " ORDER BY " + order + ")"
	return `LEFT JOIN LATERAL (SELECT pg_catalog.array_agg(pg_catalog.pg_get_userbyid(d.defaclrole)::pg_catalog.text` + by + `,
		pg_catalog.array_agg(d.defaclobjtype::pg_catalog.text` + by + `,
		` + aclAggregates(order) + `
	FROM pg_catalog.pg_default_acl d
	CROSS JOIN LATERAL ` + aclExploded("d.defaclacl") + `
	WHERE d.defaclnamespace = ` + nspoid + `) AS ` + alias + `(roles, types, grantees, grantors, privileges, grantables) ON true`
}

// defaultPrivilegeColumns are defaultPrivilegeLateral's columns under alias,
// in scan order.
func defaultPrivilegeColumns(alias string) string {
	return alias + ".roles, " + alias + ".types, " + aclColumns(alias)
}

// defaultPrivilegesSelect is the pg_default_acl entries where holds, one row
// each: role, schema (empty for none), object type, and its ACL. Ordered by
// role name, the database-wide entry first, then schema name and type — each
// the catalog's own column (name, "char"), so the order is byte order
// whatever the database's collation, as defaultPrivilegeLateral's.
func defaultPrivilegesSelect(where string) string {
	return `SELECT pg_catalog.pg_get_userbyid(d.defaclrole)::pg_catalog.text,
	COALESCE(n.nspname::pg_catalog.text, ''), d.defaclobjtype::pg_catalog.text,
	` + aclColumns("p") + `
FROM pg_catalog.pg_default_acl d
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = d.defaclnamespace
` + aclLateral("d.defaclacl", "p") + where + `
ORDER BY pg_catalog.pg_get_userbyid(d.defaclrole), n.nspname NULLS FIRST, d.defaclobjtype`
}

// defaultPrivilegesQuery is every entry of the database.
var defaultPrivilegesQuery = defaultPrivilegesSelect("")

// ownDefaultPrivilegesQuery is the entries that apply to what the connected
// role creates in the schema $1: the database-wide ones and the schema's.
var ownDefaultPrivilegesQuery = defaultPrivilegesSelect(`
WHERE d.defaclrole = (SELECT r.oid FROM pg_catalog.pg_roles r WHERE r.rolname = CURRENT_USER)
	AND (d.defaclnamespace = 0 OR n.nspname = $1::pg_catalog.text)`)

// DefaultPrivileges reads every ALTER DEFAULT PRIVILEGES entry of the
// database: the database-wide ones (Schema empty) and those IN SCHEMA, by
// role, then schema — the database-wide first — then object type code; nil for
// none. A schema's own are also on Schema.DefaultPrivileges.
//
// pg_default_acl is per database, so it is read through the database's own
// pool; any role may read it. It keys on the name, so it works on a
// DatabaseRef.
func (d *Database) DefaultPrivileges(ctx context.Context) ([]DefaultPrivileges, error) {
	return d.readDefaultPrivileges(ctx, defaultPrivilegesQuery)
}

// ownDefaultPrivileges reads the default privileges an object the connected
// role creates in schema starts with (ownDefaultPrivilegesQuery).
func (d *Database) ownDefaultPrivileges(ctx context.Context, schema string) ([]DefaultPrivileges, error) {
	return d.readDefaultPrivileges(ctx, ownDefaultPrivilegesQuery, schema)
}

func (d *Database) readDefaultPrivileges(ctx context.Context, sql string, args ...any) ([]DefaultPrivileges, error) {
	what := fmt.Sprintf("read default privileges of database %q", d.Name)
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, what, func(scan func(...any) error) (DefaultPrivileges, error) {
		var e DefaultPrivileges
		var objType string
		var acl privilegeArrays
		if err := scan(append([]any{&e.Role, &e.Schema, &objType}, acl.dest()...)...); err != nil {
			return e, err
		}
		e.ObjectType = DefaultPrivilegeObjectType(objType)
		var err error
		e.Grants, err = acl.all()
		return e, err
	}, sql, args...)
}

// RolePrivilege is one privilege an ACL records with a role at one end:
// granted to it, or granted by it to another role (or PUBLIC). The object
// is named as pg_identify_object names it; a column privilege is its
// table's, with Column set.
type RolePrivilege struct {
	// Catalog and OID are the object's (Address()): pg_class for a table,
	// view, sequence… or a column's table, pg_namespace, pg_proc,
	// pg_database…
	Catalog string
	OID     OID

	// Type and Identity are pg_identify_object's: "table", "public.t";
	// "parameter ACL", "work_mem".
	Type, Identity string

	// Column is the column a column privilege (GRANT … (col) ON …) is on,
	// empty for one on the whole object.
	Column string

	PrivilegeGrant
}

// Address is the object's address.
func (p RolePrivilege) Address() ObjectAddress { return ObjectAddress{Catalog: p.Catalog, OID: p.OID} }

// rolePrivilegesSelect explodes the ACLs acls yields — (cls, obj, sub,
// acl) rows, sub a column's number or 0 — into the RolePrivilege rows
// naming the role $1 as grantee or grantor. An owner's entry for itself
// (grantor and grantee the same role) is ownership, not a grant, and left
// out. column is the expression naming a column privilege's column,
// columnJoin what it reads. One literal with markers, so the CTEs are
// declared in the literal that reads them (as dependencyFolded).
func rolePrivilegesSelect(acls, column, columnJoin string) string {
	return strings.NewReplacer(
		"/*acls*/", acls,
		"/*column*/", column,
		"/*columnjoin*/", columnJoin,
		"/*grantee*/", aclGranteeName,
		"/*exploded*/", aclExploded("x.acl"),
	).Replace(`WITH r AS (SELECT r.oid FROM pg_catalog.pg_roles r WHERE r.rolname = $1::pg_catalog.text),
acls(cls, obj, sub, acl) AS (/*acls*/)
SELECT rc.relname::pg_catalog.text, x.obj, o.type, o.identity, /*column*/,
	/*grantee*/, pg_catalog.pg_get_userbyid(a.grantor)::pg_catalog.text, a.privilege, a.grantable
FROM acls x
CROSS JOIN r
CROSS JOIN LATERAL /*exploded*/
JOIN pg_catalog.pg_class rc ON rc.oid = x.cls
CROSS JOIN LATERAL pg_catalog.pg_identify_object(x.cls, x.obj, 0) AS o
/*columnjoin*/
WHERE (a.grantee = r.oid OR a.grantor = r.oid) AND a.grantee <> a.grantor
ORDER BY o.type COLLATE pg_catalog."C", o.identity COLLATE pg_catalog."C", /*column*/ COLLATE pg_catalog."C", x.obj, a.n`)
}

// aclSource is one catalog's ACL rows for rolePrivilegesSelect's acls.
func aclSource(catalog, alias, acl string) string {
	return `SELECT 'pg_catalog.` + catalog + `'::pg_catalog.regclass, ` + alias + `.oid, 0, ` + alias + `.` + acl +
		` FROM pg_catalog.` + catalog + ` ` + alias + ` WHERE ` + alias + `.` + acl + ` IS NOT NULL`
}

// databaseRolePrivilegesQuery reads a database's own ACLs: relations and
// their columns, schemas, routines, types, languages, large objects,
// foreign-data wrappers and foreign servers. Checked on pg15 and pg18
// (cost ~540 on a fresh database: no JIT).
var databaseRolePrivilegesQuery = rolePrivilegesSelect(strings.Join([]string{
	aclSource("pg_class", "c", "relacl"),
	`SELECT 'pg_catalog.pg_class'::pg_catalog.regclass, a.attrelid, a.attnum::pg_catalog.int4, a.attacl
	FROM pg_catalog.pg_attribute a WHERE a.attacl IS NOT NULL`,
	aclSource("pg_namespace", "n", "nspacl"),
	aclSource("pg_proc", "p", "proacl"),
	aclSource("pg_type", "t", "typacl"),
	aclSource("pg_language", "l", "lanacl"),
	// A large object's class is pg_largeobject, not the catalog holding its
	// ACL, which pg_identify_object refuses.
	`SELECT 'pg_catalog.pg_largeobject'::pg_catalog.regclass, m.oid, 0, m.lomacl
	FROM pg_catalog.pg_largeobject_metadata m WHERE m.lomacl IS NOT NULL`,
	aclSource("pg_foreign_data_wrapper", "w", "fdwacl"),
	aclSource("pg_foreign_server", "s", "srvacl"),
}, "\n\tUNION ALL\n\t"),
	`COALESCE(att.attname::pg_catalog.text, '')`,
	`LEFT JOIN pg_catalog.pg_attribute att ON x.sub > 0 AND att.attrelid = x.obj AND att.attnum = x.sub`)

// sharedRolePrivilegesQuery reads the shared catalogs' ACLs: databases,
// tablespaces and parameters (pg_parameter_acl, 15).
var sharedRolePrivilegesQuery = rolePrivilegesSelect(strings.Join([]string{
	aclSource("pg_database", "d", "datacl"),
	aclSource("pg_tablespace", "t", "spcacl"),
	aclSource("pg_parameter_acl", "p", "paracl"),
}, "\n\tUNION ALL\n\t"), `''::pg_catalog.text`, "")

// readRolePrivileges runs one of the role privilege queries on q.
func readRolePrivileges(ctx context.Context, q Querier, what, sql, role string) ([]RolePrivilege, error) {
	return scanRows(ctx, q, what, func(scan func(...any) error) (RolePrivilege, error) {
		var p RolePrivilege
		var privilege string
		err := scan(&p.Catalog, &p.OID, &p.Type, &p.Identity, &p.Column,
			&p.Grantee, &p.Grantor, &privilege, &p.Grantable)
		p.Privilege = Privilege(privilege)
		return p, err
	}, sql, role)
}

// RolePrivileges lists the privileges the database's ACLs record with the
// role at one end — granted to it, or granted by it — by object type,
// identity, column, then the ACL's own order; nil for none, and for a role
// that does not exist. The privileges an owner holds by owning an object
// are not grants, and are not listed. The shared objects' (databases,
// tablespaces, parameters) are Server.RolePrivileges; Server.
// DependentDatabases names the databases holding more (an ACL naming a role
// is a pg_shdepend edge).
//
// The ACLs are read through the database's own pool; every catalog read is
// readable by any role. It keys on the name, so it works on a DatabaseRef.
func (d *Database) RolePrivileges(ctx context.Context, role string) ([]RolePrivilege, error) {
	what := fmt.Sprintf("read privileges of role %q in database %q", role, d.Name)
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readRolePrivileges(ctx, q, what, databaseRolePrivilegesQuery, role)
}

// RolePrivileges lists the privileges the shared objects' ACLs —
// databases', tablespaces', parameters' — record with the role at one end,
// as Database.RolePrivileges does a database's.
func (s *Server) RolePrivileges(ctx context.Context, role string) ([]RolePrivilege, error) {
	what := fmt.Sprintf("read privileges of role %q on shared objects", role)
	return readRolePrivileges(ctx, s.on(ctx), what, sharedRolePrivilegesQuery, role)
}

// EffectivePrivilege is one privilege a role holds on an object once its
// memberships are resolved, as the server's has_*_privilege functions
// answer it: granted to the role itself, to PUBLIC, or to a role whose
// privileges it inherits; held by owning the object; or held by being a
// superuser, which answers true for everything.
type EffectivePrivilege struct {
	// Type is the object's kind: "database", "schema", "tablespace",
	// "parameter", or "role" for a role whose privileges the role holds
	// (USAGE: without SET ROLE) or may take on (MEMBER: pg_has_role's).
	Type string

	// Name is the object's name; a parameter's as pg_parameter_acl stores
	// it.
	Name string

	Privilege Privilege
}

// effectivePrivilegesSelect is the effective-privilege read over the
// (type, name, privilege) rows sources yields for the role $1, each source a
// SELECT k, type, name, privilege, n: k orders the sources, n the
// privileges within one object.
func effectivePrivilegesSelect(sources ...string) string {
	return `SELECT e.type, e.name, e.privilege FROM (
	` + strings.Join(sources, "\n\tUNION ALL\n\t") + `
) AS e(k, type, name, privilege, n)
ORDER BY e.k, e.name COLLATE pg_catalog."C", e.n`
}

// effectiveSource is one effectivePrivilegesSelect source: the objects of
// catalog alias, named by name, filtered by where, crossed with privileges
// and kept where check(r.oid, arg, privilege) answers true — r the role $1,
// arg the object as check takes it (its OID, or a parameter's name). Each
// source looks the role up itself, so the read declares no CTE.
func effectiveSource(k int, typ, catalog, alias, name, arg, where, check string, privileges ...string) string {
	return fmt.Sprintf(`SELECT %d, '%s', %s::pg_catalog.text, p.privilege, p.n
	FROM pg_catalog.%s %s
	CROSS JOIN (SELECT r.oid FROM pg_catalog.pg_roles r WHERE r.rolname = $1::pg_catalog.text) AS r
	CROSS JOIN pg_catalog.unnest(ARRAY['%s']::pg_catalog.text[]) WITH ORDINALITY AS p(privilege, n)
	WHERE %s AND pg_catalog.%s(r.oid, %s, p.privilege)`,
		k, typ, name, catalog, alias, strings.Join(privileges, "', '"), where, check, arg)
}

// databaseEffectivePrivilegesQuery reads what a role may do in the
// connection's database: on the database itself, and on each schema but the
// system ones (pg_*, information_schema). Checked on pg15 and pg18.
var databaseEffectivePrivilegesQuery = effectivePrivilegesSelect(
	effectiveSource(1, "database", "pg_database", "d", "d.datname", "d.oid", "d.datname = pg_catalog.current_database()",
		"has_database_privilege", "CONNECT", "CREATE", "TEMPORARY"),
	effectiveSource(2, "schema", "pg_namespace", "n", "n.nspname", "n.oid", "NOT "+systemSchema("n.nspname"),
		"has_schema_privilege", "USAGE", "CREATE"),
)

// sharedEffectivePrivilegesQuery reads what a role may do cluster-wide: on
// every database, every tablespace, the parameters pg_parameter_acl
// records (15+; any other parameter is SET by whoever its context allows),
// and the other roles it holds or may take on. Checked on pg15 and pg18.
var sharedEffectivePrivilegesQuery = effectivePrivilegesSelect(
	effectiveSource(1, "database", "pg_database", "d", "d.datname", "d.oid", "true",
		"has_database_privilege", "CONNECT", "CREATE", "TEMPORARY"),
	effectiveSource(2, "tablespace", "pg_tablespace", "t", "t.spcname", "t.oid", "true",
		"has_tablespace_privilege", "CREATE"),
	// has_parameter_privilege takes the parameter's name, not its OID.
	effectiveSource(3, "parameter", "pg_parameter_acl", "a", "a.parname", "a.parname", "true",
		"has_parameter_privilege", "SET", "ALTER SYSTEM"),
	effectiveSource(4, "role", "pg_roles", "g", "g.rolname", "g.oid", "g.oid <> r.oid",
		"pg_has_role", "USAGE", "MEMBER"),
)

// readEffectivePrivileges runs one of the effective-privilege queries on q.
func readEffectivePrivileges(ctx context.Context, q Querier, what, sql, role string) ([]EffectivePrivilege, error) {
	return scanRows(ctx, q, what, func(scan func(...any) error) (EffectivePrivilege, error) {
		var p EffectivePrivilege
		var privilege string
		err := scan(&p.Type, &p.Name, &privilege)
		p.Privilege = Privilege(privilege)
		return p, err
	}, sql, role)
}

// EffectivePrivileges lists what the role may do in the database once its
// memberships are resolved, as the server's has_database_privilege and
// has_schema_privilege answer: CONNECT, CREATE and TEMPORARY on the
// database, then USAGE and CREATE on each schema but the system ones, by
// name; only what the role holds is listed. Grants on tables, routines and
// the other objects inside a schema are not asked. nil for a role that does
// not exist. Any role may ask about any other: the functions need no
// privilege, and nothing is impersonated.
//
// It is read through the database's own pool, and keys on the name, so it
// works on a DatabaseRef.
func (d *Database) EffectivePrivileges(ctx context.Context, role string) ([]EffectivePrivilege, error) {
	what := fmt.Sprintf("read effective privileges of role %q in database %q", role, d.Name)
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readEffectivePrivileges(ctx, q, what, databaseEffectivePrivilegesQuery, role)
}

// EffectivePrivileges lists what the role may do cluster-wide once its
// memberships are resolved, as Database.EffectivePrivileges does in one
// database: CONNECT, CREATE and TEMPORARY on each database (whether the
// database allows connections at all is datallowconn, not a privilege),
// CREATE on each tablespace, SET and ALTER SYSTEM on each parameter
// pg_parameter_acl records, then USAGE and MEMBER (pg_has_role's) on each
// other role — a superuser holds every role. By type, then name.
func (s *Server) EffectivePrivileges(ctx context.Context, role string) ([]EffectivePrivilege, error) {
	what := fmt.Sprintf("read effective privileges of role %q on shared objects", role)
	return readEffectivePrivileges(ctx, s.on(ctx), what, sharedEffectivePrivilegesQuery, role)
}
