package pgmo

import (
	"context"
	"fmt"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Rules
// ============================================================
//
// rule.go reads the rewrite rules on tables and views (P5.2) from
// pg_rewrite. A view's own query is its _RETURN rule: that one is the view's
// definition (View.Definition), never listed here. SQL Server has no
// counterpart — its legacy CREATE RULE is a column check — so pgMS shows
// them read-only on their relation.

// RuleEvent is pg_rewrite.ev_type: the statement a rule rewrites.
type RuleEvent string

const (
	RuleSelect RuleEvent = "1"
	RuleUpdate RuleEvent = "2"
	RuleInsert RuleEvent = "3"
	RuleDelete RuleEvent = "4"
)

// String names the event as CREATE RULE's ON clause spells it: SELECT,
// UPDATE, INSERT, DELETE; an unknown code reads RuleEvent("x").
func (e RuleEvent) String() string {
	switch e {
	case RuleSelect:
		return "SELECT"
	case RuleUpdate:
		return "UPDATE"
	case RuleInsert:
		return "INSERT"
	case RuleDelete:
		return "DELETE"
	}
	return fmt.Sprintf("RuleEvent(%q)", string(e))
}

// Rule is one rewrite rule on a table or view, as Table.Rules, View.Rules
// or Database.RuleByName read it; Database.RuleRef is a handle holding the
// names alone. A rule is named by its name ON its relation, and lives in
// its relation's schema.
type Rule struct {
	db *Database

	// Origin is the relation's: IsSystem for one in a system schema,
	// Extension for one an extension owns.
	Origin

	OID OID

	// Schema and Table name the relation the rule is on, and TableKind
	// says what it is: a table, a partitioned table or a view.
	Schema    string
	Table     string
	TableKind RelationKind

	Name string

	Event RuleEvent

	// Instead is DO INSTEAD; false for DO ALSO.
	Instead bool

	// Enabled is pg_rewrite.ev_enabled, in a trigger's codes: when the rule
	// fires (ALTER TABLE … ENABLE/DISABLE RULE; a view's is always
	// TriggerEnabledOrigin).
	Enabled TriggerEnabled

	// Definition is the CREATE RULE statement as pg_get_ruledef renders it,
	// ending in a semicolon: the relation always schema-qualified, other
	// names as the session's search_path sees them.
	Definition string

	// Comment is COMMENT ON RULE's text, empty for none.
	Comment string
}

// Database is the database holding the rule's relation.
func (r *Rule) Database() *Database { return r.db }

// QualifiedTable is the rule's relation quoted for a statement:
// schema.table, as DROP RULE name ON … takes it.
func (r *Rule) QualifiedTable() string { return pgsql.QualifiedName(r.Schema, r.Table) }

// Address is the rule's address: pg_rewrite, its OID.
func (r *Rule) Address() ObjectAddress { return ObjectAddress{Catalog: "pg_rewrite", OID: r.OID} }

// ruleSelect reads rules with their relation's names, ending in the WHERE
// leaving out a view's _RETURN rule (an ON SELECT rule can have no other
// name); a caller adds to the WHERE and the order.
var ruleSelect = `SELECT r.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, c.relkind::pg_catalog.text,
	` + originJoinColumns("n.nspname") + `,
	r.rulename::pg_catalog.text, r.ev_type::pg_catalog.text, r.is_instead, r.ev_enabled::pg_catalog.text,
	pg_catalog.pg_get_ruledef(r.oid),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_rewrite r
JOIN pg_catalog.pg_class c ON c.oid = r.ev_class
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
` + originJoin(catalogClass, "c.oid") + `
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = r.oid
	AND ds.classoid = 'pg_catalog.pg_rewrite'::pg_catalog.regclass AND ds.objsubid = 0
WHERE r.ev_type <> '1'`

// relationRulesQuery reads the rules of the relation $1, by name.
var relationRulesQuery = ruleSelect + `
	AND r.ev_class = $1
ORDER BY r.rulename`

// scanRule builds a *Rule of d from one ruleSelect row.
func scanRule(d *Database, scan func(...any) error) (*Rule, error) {
	r := &Rule{db: d}
	var kind, event, enabled string
	dest := []any{&r.OID, &r.Schema, &r.Table, &kind}
	dest = append(dest, scanOrigin(&r.Origin)...)
	dest = append(dest, &r.Name, &event, &r.Instead, &enabled, &r.Definition, &r.Comment)
	if err := scan(dest...); err != nil {
		return nil, err
	}
	r.TableKind = RelationKind(kind)
	r.Event = RuleEvent(event)
	r.Enabled = TriggerEnabled(enabled)
	return r, nil
}

// relationRules reads the rules of the relation oid in d, by name; what
// names the read.
func relationRules(ctx context.Context, d *Database, oid OID, what string) ([]*Rule, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, what, func(scan func(...any) error) (*Rule, error) {
		return scanRule(d, scan)
	}, relationRulesQuery, oid)
}

// Rules reads the table's rewrite rules by name. A TableRef is refused
// (ErrHandleNotLoaded).
func (t *Table) Rules(ctx context.Context) ([]*Rule, error) {
	if err := t.requireLoaded("list rules of table"); err != nil {
		return nil, err
	}
	return relationRules(ctx, t.db, t.OID, "list rules of table "+t.QualifiedName())
}

// Rules reads the view's rewrite rules by name — its INSERT, UPDATE and
// DELETE rules; its query, the _RETURN rule, is View.Definition. A ViewRef
// is refused (ErrHandleNotLoaded).
func (v *View) Rules(ctx context.Context) ([]*Rule, error) {
	if err := v.requireLoaded("list rules of view"); err != nil {
		return nil, err
	}
	return relationRules(ctx, v.db, v.OID, "list rules of view "+v.QualifiedName())
}

// RuleByName reads the rule name on the table or view schema.table —
// stored names, matched exactly (fold typed input with pgsql.FoldIdent
// first). schema is required (ErrSchemaRequired). A rule the relation does
// not have, a view's _RETURN rule, or a relation the database does not
// hold, is ErrNotFound. Use RuleRef instead when only a handle is needed.
func (d *Database) RuleByName(ctx context.Context, schema, table, name string) (*Rule, error) {
	desc := fmt.Sprintf("%s on %s", pgsql.QuoteIdent(name), pgsql.QualifiedName(schema, table))
	if schema == "" {
		return nil, fmt.Errorf("pgmo: read rule %s: %w", desc, ErrSchemaRequired)
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readByName(ctx, q, d, scanRule, ruleSelect+`
	AND n.nspname = $1::pg_catalog.text AND c.relname = $2::pg_catalog.text AND r.rulename = $3::pg_catalog.text`,
		[]any{schema, table, name},
		notFoundf("pgmo: rule %s not found in database %q", desc, d.Name),
		fmt.Sprintf("read rule %s of database %q", desc, d.Name))
}

// RuleRef returns a handle for the rule name on the relation schema.table
// without reading the catalog: Schema, Table and Name are set and every
// other field is zero, OID included. It is not interchangeable with
// RuleByName.
func (d *Database) RuleRef(schema, table, name string) *Rule {
	return &Rule{db: d, Schema: schema, Table: table, Name: name}
}
