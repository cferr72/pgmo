package pgmo

// capabilities.go is what the connected role may do: at the cluster scope,
// its role attributes and the predefined roles whose privileges it holds
// (Capabilities); at the database scope, its CREATE, CONNECT and TEMPORARY
// privilege on each database (DatabasePrivileges).

import (
	"context"
	"fmt"
	"slices"
)

// ProbedPredefinedRoles are the predefined roles Capabilities asks about: the
// ones the application layer gates on, not every role PostgreSQL predefines.
// A role a server does not define (pg_maintain before 17) is left out of
// Capabilities.PredefinedRoles rather than reported as not held.
//
// Every name was checked against the lab servers (15 and 18); a misspelt
// name would read as undefined forever rather than fail.
var ProbedPredefinedRoles = []string{
	"pg_monitor",
	"pg_read_all_settings",
	"pg_read_all_stats",
	"pg_signal_backend",
	"pg_read_server_files",
	"pg_read_all_data", // USAGE on every schema, as pg_write_all_data
	"pg_write_all_data",
	"pg_checkpoint",
	"pg_stat_scan_tables",         // pgstattuple's functions (TupleStats, BTreeIndexStats)
	"pg_maintain",                 // 17
	"pg_signal_autovacuum_worker", // 18
}

// Capabilities is what the connected role may do at the cluster scope: the
// role attributes the server checks and the predefined roles whose
// privileges it holds. It describes current_user — the role privileges are
// checked against, which SET ROLE changes — not session_user.
//
// Obtain one with Server.Capabilities. Every method is nil-safe, so a caller
// that could not probe, or chose not to, can hold a nil *Capabilities and
// still ask questions of it.
//
// A superuser bypasses every privilege check, and the server answers so:
// InRole is true for every role it defines. The attributes are reported as
// stored, so CreateDB may be false for a superuser who may create databases
// all the same — ask IsSuperuser first.
type Capabilities struct {
	// Role is current_user.
	Role string

	// Superuser, CreateRole, CreateDB, Replication and BypassRLS are the
	// role's rolsuper, rolcreaterole, rolcreatedb, rolreplication and
	// rolbypassrls. Since PostgreSQL 16 CREATEROLE manages only the roles
	// the role has ADMIN OPTION on; before, every non-superuser role.
	Superuser, CreateRole, CreateDB, Replication, BypassRLS bool

	// PredefinedRoles maps each name in ProbedPredefinedRoles the server
	// defines to whether the role holds its privileges:
	// pg_has_role(current_user, name, 'USAGE'), membership direct or nested
	// and inherited. A member that does not inherit (NOINHERIT, or a grant
	// WITH INHERIT FALSE) does not hold them until it SETs ROLE, and reads
	// false: that is what the server checks. A name the server does not
	// define has no key. Read it through InRole.
	PredefinedRoles map[string]bool

	// Roles maps every role the server defined at the probe to what the
	// role may do with it. A role created since has no key: read it through
	// HoldsPrivilegesOf and AdminOf, which report it unknown.
	Roles map[string]RoleAccess
}

// RoleAccess is what the connected role may do with one other role.
type RoleAccess struct {
	// Privileges is pg_has_role(current_user, role, 'USAGE'): the role holds
	// that role's privileges, itself included — which is what the server
	// checks for ownership: ALTER, DROP, COMMENT and GRANT on an object
	// need the privileges of its owner. A NOINHERIT member (or a grant WITH
	// INHERIT FALSE) does not hold them until it SETs ROLE, and reads false.
	Privileges bool

	// Admin is pg_has_role(current_user, role, 'MEMBER WITH ADMIN OPTION'):
	// the role may grant that role to others and revoke it. From
	// PostgreSQL 16 it is also half of what ALTER ROLE, COMMENT ON ROLE and
	// ALTER ROLE … SET need on another role, CREATEROLE the other half;
	// before 16 CREATEROLE alone sufficed for every non-superuser role.
	Admin bool

	// Superuser is that role's own rolsuper: a superuser role's sessions
	// are signalled (CancelBackend, TerminateBackend) by a superuser alone,
	// pg_signal_backend and its privileges notwithstanding (an autovacuum
	// worker by pg_signal_autovacuum_worker too, from 18).
	Superuser bool
}

// Probed reports whether these capabilities came from a server that
// answered. A nil or zero Capabilities is "nothing known": InRole and every
// attribute then read false, which a caller must not take for "may not".
// The gate fails open — check Probed before withholding anything.
func (c *Capabilities) Probed() bool { return c != nil && c.PredefinedRoles != nil }

// IsSuperuser reports the rolsuper attribute.
func (c *Capabilities) IsSuperuser() bool { return c != nil && c.Superuser }

// InRole reports whether the role holds the privileges of the named
// predefined role. False for a role never probed, one the server does not
// define, and when nothing was probed (see Probed).
func (c *Capabilities) InRole(name string) bool {
	if c == nil {
		return false
	}
	return c.PredefinedRoles[name]
}

// Defines reports whether the server defines the named predefined role
// (pg_maintain on 17 and later). False for a role never probed.
func (c *Capabilities) Defines(name string) bool {
	if c == nil {
		return false
	}
	_, ok := c.PredefinedRoles[name]
	return ok
}

// HoldsPrivilegesOf reports whether the role holds the privileges of the
// named role (RoleAccess.Privileges). known is false when nothing was
// probed or the role was not defined at the probe (one created since).
func (c *Capabilities) HoldsPrivilegesOf(role string) (held, known bool) {
	if c == nil {
		return false, false
	}
	a, ok := c.Roles[role]
	return a.Privileges, ok
}

// IsSuperuserRole reports whether the named role has the SUPERUSER attribute
// (RoleAccess.Superuser), with known as in HoldsPrivilegesOf.
func (c *Capabilities) IsSuperuserRole(role string) (super, known bool) {
	if c == nil {
		return false, false
	}
	a, ok := c.Roles[role]
	return a.Superuser, ok
}

// AdminOf reports whether the role holds ADMIN OPTION on the named role
// (RoleAccess.Admin), with known as in HoldsPrivilegesOf.
func (c *Capabilities) AdminOf(role string) (admin, known bool) {
	if c == nil {
		return false, false
	}
	a, ok := c.Roles[role]
	return a.Admin, ok
}

// capabilitiesQuery reads current_user's attributes, the probed predefined
// roles the server defines ($1) and those whose privileges current_user
// holds, and every role's name with what current_user may do with it and
// whether it is a superuser — four arrays aggregated in one scan, so their elements line up. One row;
// pg_roles, since pg_authid is readable by superusers only. The name arrays
// are text[] so they scan into []string.
const capabilitiesQuery = `SELECT r.rolname::pg_catalog.text, r.rolsuper, r.rolcreaterole, r.rolcreatedb, r.rolreplication, r.rolbypassrls,
	ARRAY(SELECT p.rolname::pg_catalog.text FROM pg_catalog.pg_roles p
		WHERE p.rolname::pg_catalog.text = ANY ($1::pg_catalog.text[]) ORDER BY 1),
	ARRAY(SELECT p.rolname::pg_catalog.text FROM pg_catalog.pg_roles p
		WHERE p.rolname::pg_catalog.text = ANY ($1::pg_catalog.text[])
		AND pg_catalog.pg_has_role(r.oid, p.oid, 'USAGE') ORDER BY 1),
	a.names, a.usage, a.admin, a.super
FROM pg_catalog.pg_roles r
CROSS JOIN LATERAL (SELECT pg_catalog.array_agg(p.rolname::pg_catalog.text ORDER BY p.oid) AS names,
		pg_catalog.array_agg(pg_catalog.pg_has_role(r.oid, p.oid, 'USAGE') ORDER BY p.oid) AS usage,
		pg_catalog.array_agg(pg_catalog.pg_has_role(r.oid, p.oid, 'MEMBER WITH ADMIN OPTION') ORDER BY p.oid) AS admin,
		pg_catalog.array_agg(p.rolsuper ORDER BY p.oid) AS super
	FROM pg_catalog.pg_roles p) a
WHERE r.rolname = current_user`

// Capabilities reads what the connected role may do at the cluster scope.
// Inside InTransaction it reads the transaction's session, so a SET LOCAL
// ROLE there is honoured.
func (s *Server) Capabilities(ctx context.Context) (*Capabilities, error) {
	var c Capabilities
	var defined, held, names []string
	var usage, admin, super []bool
	err := queryRowScan(ctx, s.on(ctx), capabilitiesQuery, []any{ProbedPredefinedRoles},
		&c.Role, &c.Superuser, &c.CreateRole, &c.CreateDB, &c.Replication, &c.BypassRLS, &defined, &held,
		&names, &usage, &admin, &super)
	if err != nil {
		return nil, fmt.Errorf("pgmo: read capabilities: %w", err)
	}
	if len(usage) != len(names) || len(admin) != len(names) || len(super) != len(names) {
		return nil, fmt.Errorf("pgmo: read capabilities: role arrays of different lengths (%d names, %d usage, %d admin, %d superuser)",
			len(names), len(usage), len(admin), len(super))
	}
	c.PredefinedRoles = make(map[string]bool, len(defined))
	for _, name := range defined {
		c.PredefinedRoles[name] = slices.Contains(held, name)
	}
	c.Roles = make(map[string]RoleAccess, len(names))
	for i, name := range names {
		c.Roles[name] = RoleAccess{Privileges: usage[i], Admin: admin[i], Superuser: super[i]}
	}
	return &c, nil
}

// DatabasePrivileges is what the connected role may do with one database: its
// database privileges, and whether the database takes connections at all.
// Like Capabilities it describes current_user.
//
// A superuser holds every privilege, as the server answers. A database
// refuses connections to every role, superusers included, when
// AllowConnections is false or it is Invalid — ask CanConnect, not Connect,
// before opening one.
type DatabasePrivileges struct {
	// Create, Connect and Temporary are has_database_privilege(oid, 'CREATE'
	// / 'CONNECT' / 'TEMPORARY'): granted to the role, to PUBLIC, or to a
	// role whose privileges it inherits. CREATE is creating schemas (and
	// trusted extensions, publications) in the database; TEMPORARY is
	// creating temporary tables. PUBLIC holds CONNECT and TEMPORARY on a new
	// database by default.
	Create, Connect, Temporary bool

	// AllowConnections is datallowconn: false on template0, and on any
	// database ALTER DATABASE … ALLOW_CONNECTIONS false has closed.
	AllowConnections bool

	// Invalid is a database a DROP DATABASE was interrupted in
	// (datconnlimit = -2): no one can connect to it, and the one thing left
	// to do with it is DROP DATABASE.
	Invalid bool
}

// CanConnect reports whether the role may open a connection to the database
// as far as the catalog can tell: it holds CONNECT and the database takes
// connections. pg_hba.conf and the connection limits are not visible here;
// the server may still refuse.
func (p DatabasePrivileges) CanConnect() bool {
	return p.Connect && p.AllowConnections && !p.Invalid
}

// databasePrivilegesQuery reads every database's privileges for
// current_user. pg_database is a shared catalog, so one read from any
// database answers for all of them.
const databasePrivilegesQuery = `SELECT d.datname::pg_catalog.text,
	pg_catalog.has_database_privilege(d.oid, 'CREATE'),
	pg_catalog.has_database_privilege(d.oid, 'CONNECT'),
	pg_catalog.has_database_privilege(d.oid, 'TEMPORARY'),
	d.datallowconn, d.datconnlimit = -2
FROM pg_catalog.pg_database d`

// DatabasePrivileges reads what the connected role may do with each database
// of the cluster, keyed by name: one read, not one per database, and through
// the Server's own database, whichever database is asked about. Inside
// InTransaction it reads the transaction's session, so a SET LOCAL ROLE
// there is honoured.
func (s *Server) DatabasePrivileges(ctx context.Context) (map[string]DatabasePrivileges, error) {
	type row struct {
		name string
		p    DatabasePrivileges
	}
	rows, err := scanRows(ctx, s.on(ctx), "read database privileges", func(scan func(...any) error) (row, error) {
		var v row
		err := scan(&v.name, &v.p.Create, &v.p.Connect, &v.p.Temporary, &v.p.AllowConnections, &v.p.Invalid)
		return v, err
	}, databasePrivilegesQuery)
	if err != nil {
		return nil, err
	}
	out := make(map[string]DatabasePrivileges, len(rows))
	for _, r := range rows {
		out[r.name] = r.p
	}
	return out, nil
}
