package pgmo

import (
	"context"
	"fmt"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// What DROP and CREATE has to put back
// ============================================================
//
// The server drops some of what names an object along with it, and refuses
// nothing: the loose place an operator or a function has in an operator family,
// and ALTER … DEPENDS ON EXTENSION on it, an index or a trigger of its. A script
// that makes the object again ends by restating them. CREATE OR REPLACE of a
// function, procedure or trigger loses the second too. (A table's publications
// are ScriptTable's.)

// scriptRestoring is scriptOf for an object of schema at addr, the zero address
// for one whose script is a note: what the script's DROP takes along is written
// after it. replaces says that the kind's ScriptAlter replaces the object or
// its triggers.
func scriptRestoring[T any](ctx context.Context, sc *Scripter, schema string, replaces bool,
	read func(ctx context.Context) (T, error), addr func(T) ObjectAddress, write func(T) (string, error)) (string, error) {
	var restore []string
	script, err := scriptOf(ctx, sc.in(schema), func(ctx context.Context) (T, error) {
		v, err := read(ctx)
		if err == nil {
			restore, err = sc.restoring(ctx, addr(v), replaces)
		}
		return v, err
	}, write)
	if err != nil || len(restore) == 0 {
		return script, err
	}
	var s scriptText
	s.add(restore...)
	return script + "\n" + s.String(), nil
}

// restoring reads the statements that put back what the script of the object at
// addr loses.
func (sc *Scripter) restoring(ctx context.Context, addr ObjectAddress, replaces bool) ([]string, error) {
	dropped := sc.opts.Verb == ScriptDropAndCreate
	if addr.OID == 0 || !dropped && !(replaces && sc.opts.Verb == ScriptAlter) {
		return nil, nil
	}
	var out []string
	if dropped && (addr.Catalog == "pg_proc" || addr.Catalog == "pg_operator") {
		var err error
		if out, err = sc.db.looseMembershipsOf(ctx, addr); err != nil {
			return nil, err
		}
	}
	deps, err := sc.db.extensionDependenciesOf(ctx, addr)
	if err != nil {
		return nil, err
	}
	for _, x := range deps {
		out = append(out, x.statement)
	}
	return out, nil
}

// restoreAddress is scriptRestoring's address of the object oid of catalog, the
// zero address for an extension's member.
func restoreAddress(catalog string, oid OID, origin Origin) ObjectAddress {
	if origin.IsExtensionMember() {
		return ObjectAddress{}
	}
	return ObjectAddress{Catalog: catalog, OID: oid}
}

// looseMembershipsOf is the ALTER OPERATOR FAMILY … ADD of each loose member
// that is the operator or function at addr. One a class owns has none: the
// server refuses the DROP.
func (d *Database) looseMembershipsOf(ctx context.Context, addr ObjectAddress) ([]string, error) {
	where := func(catalog, impl string) string {
		return `
WHERE $1::pg_catalog.text = '` + catalog + `' AND ` + impl + ` = $2::pg_catalog.oid AND dc.refobjid IS NULL`
	}
	ops, fns, err := d.readFamilyMembers(ctx, where("pg_operator", "m.amopopr"), where("pg_proc", "m.amproc::pg_catalog.oid"), addr.Catalog, addr.OID)
	if err != nil || len(ops)+len(fns) == 0 {
		return nil, err
	}
	families, err := d.OperatorFamilies(ctx, ObjectFilter{})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range families {
		var o []FamilyOperator
		for _, m := range ops {
			if m.family == f.OID {
				o = append(o, m.FamilyOperator)
			}
		}
		var p []FamilyFunction
		for _, m := range fns {
			if m.family == f.OID {
				p = append(p, m.FamilyFunction)
			}
		}
		if s := addFamilyMembers(f.Signature(), o, p); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

// tableSubscriptionsQuery names the subscriptions of this database that
// replicate into the table $1.
const tableSubscriptionsQuery = `SELECT ss.subname::pg_catalog.text
FROM pg_catalog.pg_subscription_rel sr
JOIN pg_catalog.pg_subscription ss ON ss.oid = sr.srsubid
WHERE sr.srrelid = $1
ORDER BY ss.subname`

// subscriptions names the subscriptions that replicate into the table.
func (t *Table) subscriptions(ctx context.Context) ([]string, error) {
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, "list subscriptions of table "+t.QualifiedName(), func(scan func(...any) error) (string, error) {
		var name string
		err := scan(&name)
		return name, err
	}, tableSubscriptionsQuery, t.OID)
}

// withSubscriptionsNote puts before a script that drops a table and makes it
// again a note naming the subscriptions its DROP takes it out of. No statement
// here puts it back: REFRESH PUBLICATION asks the publisher, cannot run in a
// transaction, and copies the table's rows again.
func withSubscriptionsNote(script, name string, subscriptions []string) string {
	if len(subscriptions) == 0 {
		return script
	}
	refresh := make([]string, len(subscriptions))
	for i, sub := range subscriptions {
		refresh[i] = fmt.Sprintf("ALTER SUBSCRIPTION %s REFRESH PUBLICATION", pgsql.QuoteIdent(sub))
	}
	var s scriptText
	s.notef("WARNING: DROP TABLE %s ends its replication, and this script does not start it again; this does, and copies its rows anew: %s",
		name, strings.Join(refresh, "; "))
	return s.String() + "\n" + script
}
