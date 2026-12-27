package pgmo

import (
	"context"
	"slices"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripting an ACL: GRANT and REVOKE from the kind's default
// ============================================================
//
// An object starts with its kind's hard-wired ACL (acldefault): the owner
// holds every privilege of the kind, and PUBLIC holds EXECUTE on a routine,
// USAGE on a type, a domain or a language, CONNECT and TEMPORARY on a
// database. A script restates an object's ACL as pg_dump does, as the
// statements turning that default into it: REVOKE ALL from a grantee whose
// default privileges are not all still held, then a GRANT for each grantee
// of what it holds beyond what it was left — WITH GRANT OPTION for the
// grantable ones. An ACL never set (PrivilegesDefault) is the default, and
// writes nothing.
//
// The grantor is not restated: a GRANT records the role running it (the
// owner, when a superuser runs the script), so a privilege granted on by a
// holder of the grant option comes back as granted by the owner
// (OPEN-THREADS.md § Scripter fidelity).

// aclDefault is a kind's hard-wired ACL: what the owner holds and what
// PUBLIC holds, before any GRANT or REVOKE.
type aclDefault struct {
	owner, public []Privilege
}

// aclDefaultOf is kind's default ACL on a server at v: every privilege of
// the kind the release has for the owner, and PUBLIC's.
func aclDefaultOf(kind SecurableKind, v ServerVersion) aclDefault {
	var owner []Privilege
	for _, p := range securableKinds[kind].privileges {
		if p == PrivilegeMaintain && before(int(v), PostgreSQL17) {
			continue
		}
		owner = append(owner, p)
	}
	return aclDefault{owner: owner, public: kind.PublicDefaults()}
}

// aclHeld is one grantee's privileges, each with its grant option.
type aclHeld struct {
	grantee string
	privs   []Privilege
	grant   map[Privilege]bool
}

func (h *aclHeld) holds(p Privilege) bool { return slices.Contains(h.privs, p) }

// aclByGrantee groups grants by grantee, in order of first appearance. A
// privilege granted by several grantors is held once, grantable if any
// grant of it is.
func aclByGrantee(grants []PrivilegeGrant) []*aclHeld {
	var out []*aclHeld
	for _, g := range grants {
		i := slices.IndexFunc(out, func(h *aclHeld) bool { return h.grantee == g.Grantee })
		if i < 0 {
			out = append(out, &aclHeld{grantee: g.Grantee, grant: map[Privilege]bool{}})
			i = len(out) - 1
		}
		h := out[i]
		if !h.holds(g.Privilege) {
			h.privs = append(h.privs, g.Privilege)
		}
		h.grant[g.Privilege] = h.grant[g.Privilege] || g.Grantable
	}
	return out
}

// aclStatements are the REVOKE and GRANT statements turning kind's
// default ACL, for owner, into grants, on the object on ("TABLE app.t",
// "FUNCTION app.f(integer)"). isDefault is an ACL never set: nothing.
func aclStatements(on string, kind SecurableKind, owner string, grants []PrivilegeGrant, isDefault bool, v ServerVersion) []string {
	if isDefault {
		return nil
	}
	var stmts []string
	for _, c := range aclChanges(aclDefaultOf(kind, v), owner, grants) {
		to := roleSpec(c.Grantees[0])
		if c.Action == ActionRevoke {
			stmts = append(stmts, "REVOKE ALL ON "+on+" FROM "+to)
			continue
		}
		privs := make([]string, len(c.Privileges))
		for i, p := range c.Privileges {
			privs[i] = string(p)
		}
		stmt := "GRANT " + strings.Join(privs, ", ") + " ON " + on + " TO " + to
		if c.GrantOption {
			stmt += " WITH GRANT OPTION"
		}
		stmts = append(stmts, stmt)
	}
	return stmts
}

// aclChanges are the changes, each for one grantee, turning the ACL def of an
// object of owner into grants: REVOKE ALL from PUBLIC and the owner where
// they lack some of their default, then the GRANTs of what each grantee
// holds beyond what it was left.
func aclChanges(def aclDefault, owner string, grants []PrivilegeGrant) []PrivilegeChange {
	held := aclByGrantee(grants)
	find := func(grantee string) *aclHeld {
		if i := slices.IndexFunc(held, func(h *aclHeld) bool { return h.grantee == grantee }); i >= 0 {
			return held[i]
		}
		return &aclHeld{grantee: grantee}
	}
	// left is what a grantee still holds of its default after the REVOKEs.
	left := map[string][]Privilege{}
	var changes []PrivilegeChange
	type defaultEntry struct {
		grantee string
		privs   []Privilege
	}
	defaults := []defaultEntry{{"", def.public}}
	if owner != "" { // unknown owner: no default of its to restate
		defaults = append(defaults, defaultEntry{owner, def.owner})
	}
	for _, d := range defaults {
		if len(d.privs) == 0 {
			continue
		}
		h := find(d.grantee)
		if slices.ContainsFunc(d.privs, func(p Privilege) bool { return !h.holds(p) }) {
			changes = append(changes, PrivilegeChange{Action: ActionRevoke, All: true, Grantees: []string{d.grantee}})
			continue
		}
		left[d.grantee] = d.privs
	}
	for _, h := range held {
		var plain, grantable []Privilege
		for _, p := range h.privs {
			switch {
			case h.grant[p]:
				grantable = append(grantable, p)
			case !slices.Contains(left[h.grantee], p):
				plain = append(plain, p)
			}
		}
		if len(plain) > 0 {
			changes = append(changes, PrivilegeChange{Action: ActionGrant, Privileges: plain, Grantees: []string{h.grantee}})
		}
		if len(grantable) > 0 {
			changes = append(changes, PrivilegeChange{Action: ActionGrant, Privileges: grantable, Grantees: []string{h.grantee}, GrantOption: true})
		}
	}
	return changes
}

// columnACLStatements are the GRANTs of columns' privileges on the table
// table ("app.t"): a column starts with none, so each is a GRANT.
func columnACLStatements(table string, columns []*Column) []string {
	var stmts []string
	for _, c := range columns {
		col := " (" + pgsql.QuoteIdent(c.Name) + ")"
		for _, h := range aclByGrantee(c.Privileges) {
			var plain, grantable []string
			for _, p := range h.privs {
				if h.grant[p] {
					grantable = append(grantable, string(p)+col)
				} else {
					plain = append(plain, string(p)+col)
				}
			}
			if len(plain) > 0 {
				stmts = append(stmts, "GRANT "+strings.Join(plain, ", ")+" ON TABLE "+table+" TO "+roleSpec(h.grantee))
			}
			if len(grantable) > 0 {
				stmts = append(stmts, "GRANT "+strings.Join(grantable, ", ")+" ON TABLE "+table+" TO "+roleSpec(h.grantee)+" WITH GRANT OPTION")
			}
		}
	}
	return stmts
}

// privileges is aclStatements when o includes privileges.
func (o ScriptOptions) privileges(on string, kind SecurableKind, owner string, grants []PrivilegeGrant, isDefault bool, v ServerVersion) []string {
	if !o.IncludePrivileges {
		return nil
	}
	return aclStatements(on, kind, owner, grants, isDefault, v)
}

// defaultPrivilegeSecurables are the kinds whose hard-wired default ACL a
// default-privilege object type's is.
var defaultPrivilegeSecurables = map[DefaultPrivilegeObjectType]SecurableKind{
	DefaultPrivilegeTables:       SecurableTable,
	DefaultPrivilegeSequences:    SecurableSequence,
	DefaultPrivilegeFunctions:    SecurableFunction,
	DefaultPrivilegeTypes:        SecurableType,
	DefaultPrivilegeSchemas:      SecurableSchema,
	DefaultPrivilegeLargeObjects: SecurableLargeObject,
}

// privileges is ScriptOptions.privileges, but where default privileges apply
// to the object made again (remaking): the statements turning what it starts
// with into grants.
func (sc *Scripter) privileges(on string, kind SecurableKind, owner string, grants []PrivilegeGrant, isDefault bool) []string {
	v := sc.db.server.version
	if sc.opts.IncludePrivileges {
		if was, ok := sc.startingGrants(kind, owner, v); ok {
			return (&startingACL{on: on, was: was, is: grants}).statements()
		}
	}
	return sc.opts.privileges(on, kind, owner, grants, isDefault, v)
}

// remaking is sc for a script of an object in schema: under DROP AND CREATE
// with privileges, it knows the default privileges the server gives what the
// connected role creates there. The object had its ACL whatever they are, or
// from before they were set, so without them the script would grant again what
// was revoked from a role, or leave out what they no longer grant PUBLIC. The
// script is taken to run as the role that made it.
func (sc *Scripter) remaking(ctx context.Context, schema string) (*Scripter, error) {
	if sc.opts.Verb != ScriptDropAndCreate || !sc.opts.IncludePrivileges {
		return sc, nil
	}
	defaults, err := sc.db.ownDefaultPrivileges(ctx, schema)
	if err != nil || len(defaults) == 0 {
		return sc, err
	}
	return &Scripter{db: sc.db, opts: sc.opts, defaults: defaults}, nil
}

// startingGrants are the privileges on a new object of kind, given to owner
// once made, under sc.defaults; false when none are for the kind. A
// database-wide entry replaces the hard-wired default, a schema's adds to it.
func (sc *Scripter) startingGrants(kind SecurableKind, owner string, v ServerVersion) ([]PrivilegeGrant, bool) {
	objType, ok := securableDefaults[kind]
	if !ok || owner == "" {
		return nil, false
	}
	var grants []PrivilegeGrant
	found, replaced := false, false
	for _, e := range sc.defaults {
		if e.ObjectType != objType {
			continue
		}
		found = true
		replaced = replaced || e.Schema == ""
		for _, g := range e.Grants {
			if g.Grantee == e.Role { // ALTER … OWNER TO hands its creator's privileges on
				g.Grantee = owner
			}
			grants = append(grants, g)
		}
	}
	if found && !replaced {
		def := aclDefaultOf(kind, v)
		for _, p := range def.owner {
			grants = append(grants, PrivilegeGrant{Grantee: owner, Privilege: p})
		}
		for _, p := range def.public {
			grants = append(grants, PrivilegeGrant{Privilege: p})
		}
	}
	return grants, found
}

// securableDefaults are the default-privilege object types the kinds' new
// objects take theirs from; the other kinds have none.
var securableDefaults = map[SecurableKind]DefaultPrivilegeObjectType{
	SecurableTable:     DefaultPrivilegeTables,
	SecurableSequence:  DefaultPrivilegeSequences,
	SecurableFunction:  DefaultPrivilegeFunctions,
	SecurableProcedure: DefaultPrivilegeFunctions,
	SecurableType:      DefaultPrivilegeTypes,
	SecurableDomain:    DefaultPrivilegeTypes,
	SecurableSchema:    DefaultPrivilegeSchemas,
}

// defaultPrivilegeStatements restate entries as ALTER DEFAULT PRIVILEGES
// FOR ROLE …. In a schema an entry only adds to the database-wide default, so
// each is a GRANT; a database-wide one replaces the type's hard-wired
// default, so it is written as the statements turning that into it, a REVOKE
// where it holds less (aclChanges).
func defaultPrivilegeStatements(entries []DefaultPrivileges, v ServerVersion) ([]string, error) {
	var stmts []string
	for _, e := range entries {
		scope := DefaultPrivilegeScope{Roles: []string{e.Role}, ObjectType: e.ObjectType}
		var def aclDefault
		if e.Schema != "" {
			scope.Schemas = []string{e.Schema}
		} else if kind, ok := defaultPrivilegeSecurables[e.ObjectType]; ok {
			def = aclDefaultOf(kind, v)
		}
		for _, c := range aclChanges(def, e.Role, e.Grants) {
			stmt, err := defaultPrivilegeStatement(scope, c, v)
			if err != nil {
				return nil, err
			}
			stmts = append(stmts, stmt)
		}
	}
	return stmts, nil
}
