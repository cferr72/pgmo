package pgmo

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripting privileges changed on what initdb or an extension made
// ============================================================
//
// Neither has DDL in a script: a new database has initdb's objects, and
// CREATE EXTENSION makes the members. A GRANT or REVOKE run on one since is
// in neither, so a script writes it, as pg_dump does: the difference between
// the object's ACL and the one it started with, which pg_init_privs keeps
// (the kind's default, acldefault, where it has no row).

// startingACL is one object's ACL beside the one it was created with.
type startingACL struct {
	on     string // "FUNCTION pg_catalog.pg_sleep(double precision)"
	column string // a column's privileges, "" for the object's own
	was    []PrivilegeGrant
	is     []PrivilegeGrant
}

// startingACLsQuery reads, one row per privilege, the ACL ('is') and the
// starting ACL ('was') of every object whose two differ: the members of the
// extension $1, or for 0 what initdb created in pg_catalog (the schema itself
// too) and outside any schema (the languages). information_schema is left out,
// as pg_dump does: initdb records no starting ACL of it, so its own grants
// would read as changes. An ACL never set has not changed. A starting grant to a role
// dropped since is left out: nothing names it.
const startingACLsQuery = `WITH o AS (
	SELECT 'pg_catalog.pg_class'::pg_catalog.regclass::pg_catalog.oid AS cls, c.oid AS obj, 0 AS sub, c.relnamespace AS nsp,
		CASE c.relkind WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END AS keyword, '' AS col,
		c.relacl AS acl, CASE c.relkind WHEN 'S' THEN pg_catalog.acldefault('s', c.relowner)
			ELSE pg_catalog.acldefault('r', c.relowner) END AS def
	FROM pg_catalog.pg_class c WHERE c.relacl IS NOT NULL
	UNION ALL
	SELECT 'pg_catalog.pg_class'::pg_catalog.regclass, c.oid, a.attnum, c.relnamespace, 'TABLE', a.attname::pg_catalog.text,
		a.attacl, pg_catalog.acldefault('c', c.relowner)
	FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid = a.attrelid
	WHERE a.attacl IS NOT NULL AND NOT a.attisdropped
	UNION ALL
	SELECT 'pg_catalog.pg_proc'::pg_catalog.regclass, p.oid, 0, p.pronamespace,
		CASE p.prokind WHEN 'p' THEN 'PROCEDURE' ELSE 'FUNCTION' END, '', p.proacl, pg_catalog.acldefault('f', p.proowner)
	FROM pg_catalog.pg_proc p WHERE p.proacl IS NOT NULL
	UNION ALL
	SELECT 'pg_catalog.pg_type'::pg_catalog.regclass, t.oid, 0, t.typnamespace, 'TYPE', '', t.typacl, pg_catalog.acldefault('T', t.typowner)
	FROM pg_catalog.pg_type t WHERE t.typacl IS NOT NULL
	UNION ALL
	SELECT 'pg_catalog.pg_namespace'::pg_catalog.regclass, n.oid, 0, n.oid, 'SCHEMA', '', n.nspacl, pg_catalog.acldefault('n', n.nspowner)
	FROM pg_catalog.pg_namespace n WHERE n.nspacl IS NOT NULL
	UNION ALL
	SELECT 'pg_catalog.pg_language'::pg_catalog.regclass, l.oid, 0, 0, 'LANGUAGE', '', l.lanacl, pg_catalog.acldefault('l', l.lanowner)
	FROM pg_catalog.pg_language l WHERE l.lanacl IS NOT NULL
	UNION ALL
	SELECT 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass, w.oid, 0, 0, 'FOREIGN DATA WRAPPER', '', w.fdwacl,
		pg_catalog.acldefault('F', w.fdwowner)
	FROM pg_catalog.pg_foreign_data_wrapper w WHERE w.fdwacl IS NOT NULL
	UNION ALL
	SELECT 'pg_catalog.pg_foreign_server'::pg_catalog.regclass, s.oid, 0, 0, 'FOREIGN SERVER', '', s.srvacl,
		pg_catalog.acldefault('S', s.srvowner)
	FROM pg_catalog.pg_foreign_server s WHERE s.srvacl IS NOT NULL
), changed AS (
	SELECT o.cls, o.obj, o.sub, o.keyword, o.col, o.acl, COALESCE(ip.initprivs, o.def) AS initial
	FROM o
	LEFT JOIN pg_catalog.pg_init_privs ip ON ip.classoid = o.cls AND ip.objoid = o.obj AND ip.objsubid = o.sub
	LEFT JOIN pg_catalog.pg_namespace n ON n.oid = o.nsp
	WHERE o.acl IS DISTINCT FROM COALESCE(ip.initprivs, o.def)
		AND CASE WHEN $1::pg_catalog.oid = 0 THEN o.obj < 16384 AND (o.nsp = 0 OR n.nspname = 'pg_catalog')
			ELSE EXISTS (SELECT FROM pg_catalog.pg_depend d WHERE d.classid = o.cls AND d.objid = o.obj AND d.objsubid = 0
				AND d.refclassid = 'pg_catalog.pg_extension'::pg_catalog.regclass AND d.refobjid = $1 AND d.deptype = 'e') END
)
SELECT c.keyword || ' ' || i.identity, c.col, x.initial,
	CASE WHEN a.grantee = 0 THEN '' ELSE r.rolname::pg_catalog.text END, a.privilege, a.grantable
FROM changed c
CROSS JOIN LATERAL pg_catalog.pg_identify_object(c.cls, c.obj, 0) AS i
CROSS JOIN LATERAL (VALUES (true, c.initial), (false, c.acl)) AS x(initial, acl)
CROSS JOIN LATERAL pg_catalog.aclexplode(x.acl) WITH ORDINALITY AS a(grantor, grantee, privilege, grantable, n)
LEFT JOIN pg_catalog.pg_roles r ON r.oid = a.grantee
WHERE a.grantee = 0 OR r.oid IS NOT NULL
ORDER BY c.keyword COLLATE pg_catalog."C", i.identity COLLATE pg_catalog."C", c.sub, x.initial DESC, a.n`

// startingACLs reads the changed ACLs of extension's members, or of initdb's
// objects for 0 (startingACLsQuery).
func (d *Database) startingACLs(ctx context.Context, extension OID) ([]*startingACL, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	type row struct {
		on, column string
		initial    bool
		grant      PrivilegeGrant
	}
	rows, err := scanRows(ctx, q, fmt.Sprintf("read the changed privileges of database %q", d.Name),
		func(scan func(...any) error) (row, error) {
			var r row
			err := scan(&r.on, &r.column, &r.initial, &r.grant.Grantee, &r.grant.Privilege, &r.grant.Grantable)
			return r, err
		}, startingACLsQuery, extension)
	if err != nil {
		return nil, err
	}
	var out []*startingACL
	for _, r := range rows {
		if n := len(out); n == 0 || out[n-1].on != r.on || out[n-1].column != r.column {
			out = append(out, &startingACL{on: r.on, column: r.column})
		}
		acl := out[len(out)-1]
		if r.initial {
			acl.was = append(acl.was, r.grant)
		} else {
			acl.is = append(acl.is, r.grant)
		}
	}
	return out, nil
}

// statements turn the starting ACL into the present one: for each grantee,
// a REVOKE of what it no longer holds and of the grant options it lost, then a
// GRANT of what it holds since.
func (a *startingACL) statements() []string {
	was, is := aclByGrantee(a.was), aclByGrantee(a.is)
	find := func(held []*aclHeld, grantee string) *aclHeld {
		if i := slices.IndexFunc(held, func(h *aclHeld) bool { return h.grantee == grantee }); i >= 0 {
			return held[i]
		}
		return &aclHeld{grantee: grantee}
	}
	var stmts []string
	add := func(verb string, privs []Privilege, link, grantee, tail string) {
		if len(privs) == 0 {
			return
		}
		list := make([]string, len(privs))
		for i, p := range privs {
			list[i] = string(p)
			if a.column != "" {
				list[i] += " (" + pgsql.QuoteIdent(a.column) + ")"
			}
		}
		stmts = append(stmts, verb+strings.Join(list, ", ")+" ON "+a.on+link+roleSpec(grantee)+tail)
	}
	for _, w := range was {
		h := find(is, w.grantee)
		var gone, option []Privilege
		for _, p := range w.privs {
			switch {
			case !h.holds(p):
				gone = append(gone, p)
			case w.grant[p] && !h.grant[p]:
				option = append(option, p)
			}
		}
		add("REVOKE ", gone, " FROM ", w.grantee, "")
		add("REVOKE GRANT OPTION FOR ", option, " FROM ", w.grantee, "")
	}
	for _, h := range is {
		w := find(was, h.grantee)
		var plain, grantable []Privilege
		for _, p := range h.privs {
			switch {
			case h.grant[p] && !w.grant[p]:
				grantable = append(grantable, p)
			case !w.holds(p):
				plain = append(plain, p)
			}
		}
		add("GRANT ", plain, " TO ", h.grantee, "")
		add("GRANT ", grantable, " TO ", h.grantee, " WITH GRANT OPTION")
	}
	return stmts
}

// changedPrivileges are the statements restating what was granted and revoked
// on extension's members since CREATE EXTENSION, or for 0 on initdb's objects;
// none when o leaves privileges out.
func (sc *Scripter) changedPrivileges(ctx context.Context, extension OID) ([]string, error) {
	if !sc.opts.IncludePrivileges {
		return nil, nil
	}
	acls, err := sc.db.startingACLs(ctx, extension)
	if err != nil {
		return nil, err
	}
	var stmts []string
	for _, a := range acls {
		stmts = append(stmts, a.statements()...)
	}
	return stmts, nil
}
