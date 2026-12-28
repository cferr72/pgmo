package pgmo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripter — every object of a database, in dependency order
// (mirrors gosmo's ScriptDatabaseObjects; P5.3)
// ============================================================

// ScriptedKind names the kind of one ScriptedObject.
type ScriptedKind string

const (
	ScriptedSchema                  ScriptedKind = "schema"
	ScriptedExtension               ScriptedKind = "extension"
	ScriptedLanguage                ScriptedKind = "language"
	ScriptedCollation               ScriptedKind = "collation"
	ScriptedShellType               ScriptedKind = "shell type" // CREATE TYPE name, before a base type's I/O functions or a range's CANONICAL
	ScriptedType                    ScriptedKind = "type"
	ScriptedDomain                  ScriptedKind = "domain"
	ScriptedFunction                ScriptedKind = "function"
	ScriptedProcedure               ScriptedKind = "procedure"
	ScriptedAggregate               ScriptedKind = "aggregate"
	ScriptedOperator                ScriptedKind = "operator"
	ScriptedAccessMethod            ScriptedKind = "access method"
	ScriptedOperatorFamily          ScriptedKind = "operator family"
	ScriptedOperatorFamilyMembers   ScriptedKind = "operator family members" // ALTER OPERATOR FAMILY … ADD, on a family of initdb's or an extension's or to break a loop
	ScriptedOperatorClass           ScriptedKind = "operator class"
	ScriptedCast                    ScriptedKind = "cast"
	ScriptedConversion              ScriptedKind = "conversion"
	ScriptedTransform               ScriptedKind = "transform"
	ScriptedTextSearchParser        ScriptedKind = "text search parser"
	ScriptedTextSearchTemplate      ScriptedKind = "text search template"
	ScriptedTextSearchDictionary    ScriptedKind = "text search dictionary"
	ScriptedTextSearchConfiguration ScriptedKind = "text search configuration"
	ScriptedForeignDataWrapper      ScriptedKind = "foreign data wrapper"
	ScriptedForeignServer           ScriptedKind = "foreign server"
	ScriptedUserMapping             ScriptedKind = "user mapping"
	ScriptedSequence                ScriptedKind = "sequence"
	ScriptedTable                   ScriptedKind = "table"
	ScriptedForeignTable            ScriptedKind = "foreign table"
	ScriptedDummyView               ScriptedKind = "dummy view" // a view's columns alone, before a function its query calls and which reads it
	ScriptedView                    ScriptedKind = "view"
	ScriptedMaterializedView        ScriptedKind = "materialized view"
	ScriptedSequenceOwnedBy         ScriptedKind = "sequence owned by" // ALTER SEQUENCE … OWNED BY, once its table exists
	ScriptedDefault                 ScriptedKind = "default"           // a column default detached from its CREATE TABLE to break a loop
	ScriptedConstraint              ScriptedKind = "constraint"        // NOT VALID, or a CHECK detached to break a loop
	ScriptedIndex                   ScriptedKind = "index"
	ScriptedStatisticsObject        ScriptedKind = "statistics object"
	ScriptedRule                    ScriptedKind = "rule"
	ScriptedTrigger                 ScriptedKind = "trigger"
	ScriptedForeignKey              ScriptedKind = "foreign key"
	ScriptedPolicy                  ScriptedKind = "policy"
	ScriptedPublication             ScriptedKind = "publication"
	ScriptedDefaultPrivileges       ScriptedKind = "default privileges" // ALTER DEFAULT PRIVILEGES, the database's and the schemas'
	ScriptedSystemPrivileges        ScriptedKind = "system privileges"  // GRANT and REVOKE run on what initdb created
	ScriptedEventTrigger            ScriptedKind = "event trigger"
	ScriptedUnsupported             ScriptedKind = "unsupported object" // a Note alone: an object of a kind pgmo does not script
)

// The ranks break ties between items ready together, in pg_dump's order of
// object types: what may be needed early first, a table's parts after every
// relation, event triggers last so they never fire on the script's own DDL.
const (
	rankSchema = 10 * iota
	rankExtension
	rankLanguage
	rankCollation
	rankShellType
	rankType
	rankFunction
	rankOperator
	rankAccessMethod
	rankOperatorFamily
	rankOperatorClass
	rankCast
	rankConversion
	rankTransform
	rankTextSearch
	rankForeignData
	rankSequence
	rankTable
	rankDetached
	rankView
	rankMaterializedView
	rankOwnedBy
	rankConstraint
	rankIndex
	rankStatistics
	rankRule
	rankTrigger
	rankForeignKey
	rankPolicy
	rankPublication
	rankDefaultPrivileges
	rankSystemPrivileges
	rankEventTrigger
	rankUnsupported
)

// ScriptedObject is one object's script within a database script.
type ScriptedObject struct {
	Kind ScriptedKind
	// Schema and Name name the object: Name is the routine's signature's
	// name alone, the user's for a user mapping ("" for PUBLIC), "" for a
	// cast or a transform; Schema is "" for an object that has none.
	Schema string
	Name   string
	// Table is the relation a constraint, default, index, statistics
	// object, rule, trigger or policy is on, and a user mapping's server.
	Table string
	// Label is the object as notes and warnings name it: its kind and its
	// qualified name, signature or identity ("function app.f(integer)").
	Label string
	// SQL is the object's script, or — when it cannot be scripted — one
	// comment saying so; Note then carries the reason.
	SQL  string
	Note string
}

// ObjectScriptOptions selects what ScriptDatabaseObjects scripts.
type ObjectScriptOptions struct {
	// Kinds restricts the output to these kinds; nil is every kind. An
	// excluded kind still takes part in the ordering of the others.
	Kinds []ScriptedKind
	// Select, when set, picks the objects among those Kinds lets through. It
	// is asked once for each object that is not part of another, with SQL and
	// Note empty, and false leaves the object out. What is part of an object
	// follows it: a relation's constraints, indexes, statistics objects,
	// rules, triggers, foreign keys and policies, a type's shell, a view's
	// dummy, a sequence's OWNED BY and a detached default or constraint. The
	// default and system privileges are IncludePrivileges' and are not asked
	// about. An object left out still takes part in the ordering of the
	// others, and each selected object that needs it by pg_depend gets a
	// Warning; it is not added, and does not take its dependents with it, as
	// the target may already hold it.
	Select func(ScriptedObject) bool
	// Progress, when set, is called once every object has been read and
	// ordered, with done 0 and the number of ScriptedObjects the script will
	// hold, then after each one is scripted, ending at done == total. It is
	// called on the caller's goroutine.
	Progress func(done, total int)
}

// DatabaseObjectScript is the result of ScriptDatabaseObjectList: the
// session settings the script assumes, the objects in creation order and
// what the ordering had to decide.
type DatabaseObjectScript struct {
	// Preamble sets what the objects' SQL is written for, as pg_dump's
	// header does: check_function_bodies off (a SQL function's body may name
	// a table created after it — pg_depend records no edge for a string
	// body), the literal, date and interval styles the server rendered in,
	// and the search_path the names were qualified for. Run it first in
	// the session running the objects.
	Preamble string
	Objects  []ScriptedObject
	// Warnings lists each dependency loop the order had to break, where the
	// replay may fail, and, with ObjectScriptOptions.Select, each need of a
	// selected object for one that was not. A loop repaired (a shell type, a detached
	// default or CHECK constraint, a dummy view) is not one. Each is comment-safe.
	Warnings []string
}

// String joins the preamble, the warnings as comments and every object's
// script into one script.
func (r *DatabaseObjectScript) String() string {
	var sb strings.Builder
	sb.WriteString(r.Preamble)
	for _, w := range r.Warnings {
		// Warnings are made comment-safe, but the field is exported and a
		// caller may build one; a bare CR ends a -- comment as LF does.
		fmt.Fprintf(&sb, "\n-- %s\n", pgsql.CommentSafe(w))
	}
	for _, o := range r.Objects {
		sb.WriteString("\n")
		sb.WriteString(o.SQL)
		if !strings.HasSuffix(o.SQL, "\n") {
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

// scriptPreamble is DatabaseObjectScript.Preamble for options o.
func scriptPreamble(o ScriptOptions) string {
	return "SET check_function_bodies = false;\n" +
		"SET standard_conforming_strings = on;\n" +
		"SET DateStyle = ISO;\n" +
		"SET IntervalStyle = postgres;\n" +
		"SET xmloption = content;\n" +
		"SELECT pg_catalog.set_config('search_path', " + pgsql.QuoteLiteral(o.renderPath("")) + ", false);\n"
}

// ScriptDatabaseObjects scripts every user object of the database as one
// string, in an order a replay into an empty database accepts. See
// ScriptDatabaseObjectList for the order and what is left out.
func (sc *Scripter) ScriptDatabaseObjects(ctx context.Context, o ObjectScriptOptions) (string, error) {
	r, err := sc.ScriptDatabaseObjectList(ctx, o)
	if err != nil {
		return "", err
	}
	return r.String(), nil
}

// ScriptDatabaseObjectList scripts every user object of the database — what
// pg_dump --schema-only writes of it — one ScriptedObject each, in an order
// a replay into a new, empty database accepts, after the Preamble:
//
//  1. schemas, extensions, languages, collations, types (a base type's
//     shell first), domains, functions, procedures, aggregates, operators,
//     access methods, operator families and classes, casts, text search objects, foreign data wrappers, servers and user
//     mappings, sequences, tables (each with its columns, defaults and
//     validated constraints but foreign keys, its row-level security
//     switches, owner, comments and privileges), foreign tables, views and
//     materialized views — sorted by pg_depend, ties by kind, schema and
//     name (scripter_database_order.go);
//  2. each sequence's OWNED BY, then a table's NOT VALID constraints,
//     indexes, statistics objects, rules, triggers (a view's and a foreign
//     table's too), foreign keys and policies, each its own object, so a
//     loop through them (two tables' keys naming each other, a trigger's
//     function reading another table) needs no repair;
//  3. with IncludePrivileges, the default privileges and what was granted
//     and revoked on initdb's objects (an extension's members' is with its
//     CREATE EXTENSION); last,
//     event triggers, which would otherwise fire on the script's own DDL.
//
// A loop pg_depend records is repaired as pg_dump repairs it (base types
// through shells, a table's default or a table's or domain's CHECK
// constraint detached to an ALTER after what it calls, a view created as a
// dummy and replaced after the function reading it) or broken with a
// Warning. Every object
// is read in one REPEATABLE READ, READ ONLY transaction (inside the
// caller's InTransaction, a savepoint of it), so the script is of one
// moment. With SchemaQualify off each object's SQL starts by setting the
// search_path it was rendered under, its schema's first.
//
// An object that cannot be scripted (ErrUnsupported) is a comment with its
// Note set, and so is everything needing it, transitively, as is an object
// needing one pgmo does not script, and each subscription itself
// (ScriptedUnsupported). Not scripted: the database itself (ScriptDatabase), roles
// and tablespaces (ServerScripter: the script names them as owners and
// grantees), system objects and extension members (CREATE EXTENSION makes
// them), data, a sequence's current value, a dropped public schema. The
// public schema is scripted (IF NOT EXISTS) only when its owner, comment or
// privileges differ from what CREATE DATABASE gives it. The Scripter's
// verb must be ScriptCreate.
func (sc *Scripter) ScriptDatabaseObjectList(ctx context.Context, o ObjectScriptOptions) (*DatabaseObjectScript, error) {
	op := fmt.Sprintf("script the objects of database %q", sc.db.Name)
	if sc.opts.Verb != ScriptCreate {
		return nil, invalidf("pgmo: %s: only the CREATE verb is supported", op)
	}
	var res *DatabaseObjectScript
	err := sc.db.server.renderSnapshot(ctx, sc.db.Name, sc.opts.renderPath(""), func(ctx context.Context) error {
		b := sc.newDBScript(ctx, o)
		edges, parts, err := sc.db.readOrderGraph(ctx)
		if err != nil {
			return err
		}
		b.fold(edges, parts)
		if err := b.collect(); err != nil {
			return err
		}
		onExtensions, err := sc.db.extensionDependencies(ctx)
		if err != nil {
			return err
		}
		b.dependOnExtensions(onExtensions)
		if err := b.link(edges); err != nil {
			return err
		}
		order, warnings := b.g.sort(b.detach)
		res = &DatabaseObjectScript{Preamble: scriptPreamble(sc.opts), Warnings: warnings}
		res.Objects, err = b.script(order)
		res.Warnings = append(res.Warnings, b.unselected...)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// ListDatabaseObjects lists the objects ObjectScriptOptions.Select is asked
// about, less those it and Kinds leave out: one ScriptedObject each, SQL and
// Note empty, ordered by kind, then schema and name. It reads the catalog as
// ScriptDatabaseObjectList does but writes no script, and does not call
// o.Progress. The default and system privileges, and the objects pgmo does
// not script, are not listed.
func (sc *Scripter) ListDatabaseObjects(ctx context.Context, o ObjectScriptOptions) ([]ScriptedObject, error) {
	op := fmt.Sprintf("list the objects of database %q", sc.db.Name)
	if sc.opts.Verb != ScriptCreate {
		return nil, invalidf("pgmo: %s: only the CREATE verb is supported", op)
	}
	var out []ScriptedObject
	err := sc.db.server.renderSnapshot(ctx, sc.db.Name, sc.opts.renderPath(""), func(ctx context.Context) error {
		b := sc.newDBScript(ctx, o)
		edges, parts, err := sc.db.readOrderGraph(ctx)
		if err != nil {
			return err
		}
		b.fold(edges, parts)
		if err := b.collect(); err != nil {
			return err
		}
		items := slices.Clone(b.g.items)
		slices.SortStableFunc(items, func(x, y *dbItem) int {
			switch {
			case x.less(y):
				return -1
			case y.less(x):
				return 1
			}
			return 0
		})
		for _, it := range items {
			switch it.obj.Kind {
			case ScriptedDefaultPrivileges, ScriptedSystemPrivileges, ScriptedUnsupported:
				continue
			}
			if it.of == nil && b.want(it.obj.Kind) && b.selected(it) {
				out = append(out, it.obj)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// newDBScript is a build with nothing read yet.
func (sc *Scripter) newDBScript(ctx context.Context, o ObjectScriptOptions) *dbScript {
	return &dbScript{sc: sc, ctx: ctx, o: o, g: &orderGraph{}, byAddr: map[ObjectAddress]int{},
		owner: map[ObjectAddress]ObjectAddress{}, parts: map[ObjectAddress]orderPartRow{},
		ownedBy: map[int]int{}, shells: map[int]int{}, picks: map[*dbItem]bool{}}
}

// main is the object a is part of, a itself when it is part of none.
func (a *dbItem) main() *dbItem {
	for a.of != nil {
		a = a.of
	}
	return a
}

// selected reports whether Select keeps the item, asking once per object.
func (b *dbScript) selected(it *dbItem) bool {
	it = it.main()
	if b.o.Select == nil || it.obj.Kind == ScriptedDefaultPrivileges || it.obj.Kind == ScriptedSystemPrivileges {
		return true
	}
	v, asked := b.picks[it]
	if !asked {
		v = b.o.Select(it.obj)
		b.picks[it] = v
	}
	return v
}

// dbItem is one object of a database script.
type dbItem struct {
	obj ScriptedObject
	// of is the item this one is part of, or restates, and follows into or
	// out of a selection (ObjectScriptOptions.Select).
	of           *dbItem
	rank         int
	schema, sort string // sort keys after rank; sort is the name, with a routine's arguments
	// path is the schema whose search_path (renderPath) the item's text is
	// rendered under: its own, but a statistics object's is its table's.
	path string
	gen  func() (string, error)
	// after is written after gen's SQL: DEPENDS ON EXTENSION, which only a
	// whole-database script restates.
	after []string
	// table, domain, view and family are a table's, a domain's, a view's and
	// an operator family's own item's: what a loop can detach from it, and
	// has. An item with none of them has no detachable part.
	table  *tableItem
	domain *domainItem
	view   *viewItem
	family *familyItem
	// awaited reports that what needs this item is to follow its detached
	// parts too, wherever it can. A domain's: ALTER DOMAIN … ADD CONSTRAINT
	// is refused once a table has a column of its array. A view's: a
	// materialized view would be filled from the dummy. An operator family's:
	// an exclusion constraint needs its operator to be in the family.
	awaited bool
	// awaits reports that this item is to follow the detached parts of each
	// item it needs, awaited or not. Nothing may need it.
	awaits bool
	// unscripted are objects after initdb the item needs which no item
	// creates (a subscription): it is a note.
	unscripted []ObjectAddress
}

func (a *dbItem) less(b *dbItem) bool {
	if a.rank != b.rank {
		return a.rank < b.rank
	}
	if a.schema != b.schema {
		return a.schema < b.schema
	}
	if a.sort != b.sort {
		return a.sort < b.sort
	}
	return a.obj.Label < b.obj.Label
}

// tableItem is what a table's item writes: its parts as read, its name as
// the script writes it, and the parts a loop detached from its CREATE.
type tableItem struct {
	parts    *tableParts
	rel      string
	detached []orderPart
}

// domainItem is what a domain's item writes: the domain, and the CHECK
// constraints a loop detached from its CREATE.
type domainItem struct {
	schema, name string
	detached     []string
}

// viewItem is what a view's item writes: the view with its columns, without
// its triggers and rules; or, detached, a dummy of it, which the detached
// item replaces with the view.
type viewItem struct {
	parts    *viewParts
	detached bool
}

// dbScript is one ScriptDatabaseObjectList call's state.
type dbScript struct {
	sc  *Scripter
	ctx context.Context
	o   ObjectScriptOptions
	g   *orderGraph
	// byAddr is the item creating each object; owner the object each folded
	// one is part of (an 'i', 'P' or 'e' edge); parts the relation or domain
	// each part belongs to.
	byAddr map[ObjectAddress]int
	owner  map[ObjectAddress]ObjectAddress
	parts  map[ObjectAddress]orderPartRow
	// triggerStates are the items setting the state and the comment of a
	// partition's copy of a trigger, by the copy.
	triggerStates map[ObjectAddress]int
	// indexStates are the items restating what a partition's index, made with
	// its parent's, has of its own, by that index.
	indexStates map[ObjectAddress]int
	// remakes are the items making a partition's indexes anew (remakeAttached),
	// by its table, and partitionOf is each partition's parent; both by
	// qualified name.
	remakes     map[string]indexRemake
	partitionOf map[string]string
	// lineages are the tables and foreign tables, by qualified name, and
	// inherited the items commenting on a constraint one takes from a parent.
	lineages  map[string]*lineage
	inherited []inheritedItem
	// ownedBy is a sequence's OWNED BY item, shells a base type's shell
	// item, by item.
	ownedBy, shells map[int]int
	// picks is Select's answer by object, and unselected the warnings of what
	// selected objects need that it left out.
	picks      map[*dbItem]bool
	unselected []string
	// foreignKeys are the items adding each table's foreign keys, by the table's
	// qualified name, and keyCopies those adding a partition's copy of one, by
	// the copy.
	foreignKeys map[string][]foreignKeyItem
	keyCopies   map[ObjectAddress]int
	// ownIndexes are partitions' own indexes like one made with their parent's,
	// attachedKeys those that are keys made with the table and attached to another
	// index, and earlyTables the partitions an index above has to follow.
	ownIndexes, attachedKeys []ownIndex
	earlyTables              []earlyTable
	// copyNames are the partitions' indexes an item renames, renames those
	// items by the partition's schema and name, and named the relations made
	// as part of a table (linkCopyNames). defaultNames are the partitions'
	// indexes without an item (addDefaultNames).
	copyNames    []copyName
	renames      map[[2]string][]int
	named        []namedRelation
	defaultNames []defaultName
}

func (b *dbScript) want(k ScriptedKind) bool {
	return b.o.Kinds == nil || slices.Contains(b.o.Kinds, k)
}

// fold records which objects are parts of others.
func (b *dbScript) fold(edges []orderEdgeRow, parts []orderPartRow) {
	for _, e := range edges {
		switch e.deptype {
		case "i", "P", "e":
			if _, ok := b.owner[e.obj]; !ok && e.obj != e.ref {
				b.owner[e.obj] = e.ref
			}
		}
	}
	for _, p := range parts {
		b.parts[p.part] = p
	}
}

// root is the object a is ultimately part of (a itself when none).
func (b *dbScript) root(a ObjectAddress) ObjectAddress {
	for range 32 { // folding never nests this deep; a guard against a loop
		o, ok := b.owner[a]
		if !ok {
			break
		}
		a = o
	}
	return a
}

// skip reports an object no item creates: one from initdb, a system
// object, an extension's member, or a part of another object.
func (b *dbScript) skip(a ObjectAddress, origin Origin) bool {
	_, folded := b.owner[a]
	return a.OID < FirstNormalObjectID || origin.IsSystem || origin.IsExtensionMember() || folded
}

// put adds an item creating the object at addr (none for a zero address).
func (b *dbScript) put(addr ObjectAddress, it *dbItem) int {
	i := b.g.addItem(it)
	if addr.Catalog != "" {
		b.byAddr[addr] = i
	}
	return i
}

// item builds an item; gen writes its SQL.
func item(kind ScriptedKind, rank int, schema, name, sortName, label string, gen func() (string, error)) *dbItem {
	return &dbItem{obj: ScriptedObject{Kind: kind, Schema: schema, Name: name, Label: label},
		rank: rank, schema: schema, sort: sortName, path: schema, gen: gen}
}

// statements renders stmts as one item's script.
func statements(stmts ...string) func() (string, error) {
	return func() (string, error) {
		var s scriptText
		s.add(stmts...)
		return s.String(), nil
	}
}

// userObjects is the filter of every listing: no system object, no
// extension member.
func userObjects() ObjectFilter {
	no := false
	return ObjectFilter{System: &no, ExtensionMember: &no}
}

// ------------------------------------------------------------
// Collecting the objects
// ------------------------------------------------------------

func (b *dbScript) collect() error {
	for _, f := range []func() error{b.collectSchemas, b.collectCatalogObjects, b.collectTypes, b.collectRoutines,
		b.collectOperatorClasses, b.collectRelations, b.collectForeignData, b.collectLate} {
		if err := f(); err != nil {
			return err
		}
	}
	return nil
}

func (b *dbScript) collectSchemas() error {
	ctx, d, sc := b.ctx, b.sc.db, b.sc
	schemas, err := d.Schemas(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, s := range schemas {
		scr := sc
		switch {
		case s.Name == "public" && s.OID < FirstNormalObjectID:
			if publicUnchanged(s) {
				continue
			}
			fallthrough
		case s.Name == "public":
			// Every new database has one: restated over it.
			opts := sc.opts
			opts.IfNotExists = true
			scr = NewScripter(d, opts)
		case b.skip(s.Address(), s.Origin):
			continue
		}
		b.put(s.Address(), item(ScriptedSchema, rankSchema, "", s.Name, s.Name, "schema "+pgsql.QuoteIdent(s.Name),
			func() (string, error) { return scr.scriptSchema(ctx, s.Name, false) }))
	}
	return nil
}

// publicUnchanged reports a public schema as CREATE DATABASE makes it from
// template1 since PostgreSQL 15: owned by pg_database_owner, which alone
// has CREATE, USAGE for PUBLIC, the standard comment.
func publicUnchanged(s *Schema) bool {
	if s.Owner != "pg_database_owner" || s.Comment != "standard public schema" {
		return false
	}
	want := []PrivilegeGrant{
		{Grantee: "", Grantor: "pg_database_owner", Privilege: PrivilegeUsage},
		{Grantee: "pg_database_owner", Grantor: "pg_database_owner", Privilege: PrivilegeCreate},
		{Grantee: "pg_database_owner", Grantor: "pg_database_owner", Privilege: PrivilegeUsage},
	}
	got := slices.Clone(s.Privileges)
	slices.SortFunc(got, func(a, b PrivilegeGrant) int {
		return strings.Compare(a.Grantee+"\x00"+string(a.Privilege), b.Grantee+"\x00"+string(b.Privilege))
	})
	return slices.Equal(got, want)
}

// collectCatalogObjects: extensions, languages, collations, operators,
// casts, text search objects.
func (b *dbScript) collectCatalogObjects() error {
	ctx, d, sc := b.ctx, b.sc.db, b.sc
	exts, err := d.Extensions(ctx, ObjectFilter{})
	if err != nil {
		return err
	}
	for _, e := range exts {
		if b.skip(e.Address(), Origin{}) {
			continue
		}
		b.put(e.Address(), item(ScriptedExtension, rankExtension, "", e.Name, e.Name, "extension "+pgsql.QuoteIdent(e.Name),
			func() (string, error) { return sc.ScriptExtension(ctx, e.Name) }))
	}
	langs, err := d.Languages(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, l := range langs {
		if b.skip(l.Address(), l.Origin) {
			continue
		}
		b.put(l.Address(), item(ScriptedLanguage, rankLanguage, "", l.Name, l.Name, "language "+pgsql.QuoteIdent(l.Name),
			func() (string, error) { return sc.ScriptLanguage(ctx, l.Name) }))
	}
	colls, err := d.Collations(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, c := range colls {
		if b.skip(c.Address(), c.Origin) {
			continue
		}
		b.put(c.Address(), item(ScriptedCollation, rankCollation, c.Schema, c.Name, c.Name, "collation "+pgsql.QualifiedName(c.Schema, c.Name),
			func() (string, error) { return sc.ScriptCollation(ctx, c.Schema, c.Name) }))
	}
	ops, err := d.Operators(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, op := range ops {
		if b.skip(op.Address(), op.Origin) || op.Function.Name == "" {
			continue // a shell is made by the operator naming it
		}
		b.put(op.Address(), item(ScriptedOperator, rankOperator, op.Schema, op.Name, op.Signature(), "operator "+op.Signature(),
			func() (string, error) { return sc.ScriptOperator(ctx, op.Schema, op.Name, op.LeftType, op.RightType) }))
	}
	methods, err := d.AccessMethods(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, a := range methods {
		if b.skip(a.Address(), a.Origin) {
			continue
		}
		b.put(a.Address(), item(ScriptedAccessMethod, rankAccessMethod, "", a.Name, a.Name, "access method "+a.QualifiedName(),
			func() (string, error) { return sc.ScriptAccessMethod(ctx, a.Name) }))
	}
	casts, err := d.Casts(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, c := range casts {
		if b.skip(c.Address(), c.Origin) {
			continue
		}
		b.put(c.Address(), item(ScriptedCast, rankCast, "", "", c.Signature(), "cast "+c.Signature(),
			func() (string, error) { return sc.ScriptCast(ctx, c.SourceType, c.TargetType) }))
	}
	convs, err := d.Conversions(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, c := range convs {
		if b.skip(c.Address(), c.Origin) {
			continue
		}
		b.put(c.Address(), item(ScriptedConversion, rankConversion, c.Schema, c.Name, c.Name, "conversion "+c.QualifiedName(),
			func() (string, error) { return sc.ScriptConversion(ctx, c.Schema, c.Name) }))
	}
	transforms, err := d.Transforms(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, t := range transforms {
		if b.skip(t.Address(), t.Origin) {
			continue
		}
		b.put(t.Address(), item(ScriptedTransform, rankTransform, "", "", t.Signature(), "transform "+t.Signature(),
			func() (string, error) { return sc.ScriptTransform(ctx, t.TypeOID, t.Language) }))
	}
	return b.collectTextSearch()
}

func (b *dbScript) collectTextSearch() error {
	ctx, d, sc := b.ctx, b.sc.db, b.sc
	add := func(kind ScriptedKind, rank int, addr ObjectAddress, origin Origin, schema, name string,
		script func(context.Context, string, string) (string, error)) {
		if b.skip(addr, origin) {
			return
		}
		b.put(addr, item(kind, rank, schema, name, name, string(kind)+" "+pgsql.QualifiedName(schema, name),
			func() (string, error) { return script(ctx, schema, name) }))
	}
	parsers, err := d.TextSearchParsers(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, p := range parsers {
		add(ScriptedTextSearchParser, rankTextSearch, p.Address(), p.Origin, p.Schema, p.Name, sc.ScriptTextSearchParser)
	}
	templates, err := d.TextSearchTemplates(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, t := range templates {
		add(ScriptedTextSearchTemplate, rankTextSearch+1, t.Address(), t.Origin, t.Schema, t.Name, sc.ScriptTextSearchTemplate)
	}
	dicts, err := d.TextSearchDictionaries(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, t := range dicts {
		add(ScriptedTextSearchDictionary, rankTextSearch+2, t.Address(), t.Origin, t.Schema, t.Name, sc.ScriptTextSearchDictionary)
	}
	configs, err := d.TextSearchConfigurations(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, t := range configs {
		add(ScriptedTextSearchConfiguration, rankTextSearch+3, t.Address(), t.Origin, t.Schema, t.Name, sc.ScriptTextSearchConfiguration)
	}
	return nil
}

// collectTypes: types (a base type with a shell item before it) and
// domains.
func (b *dbScript) collectTypes() error {
	ctx, d, sc := b.ctx, b.sc.db, b.sc
	types, err := d.Types(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, t := range types {
		if b.skip(t.Address(), t.Origin) || t.Kind == TypeMultirange || (t.Kind == TypePseudo && !t.Shell) {
			continue
		}
		label := "type " + pgsql.QualifiedName(t.Schema, t.Name)
		i := b.put(t.Address(), item(ScriptedType, rankType, t.Schema, t.Name, t.Name, label,
			func() (string, error) { return sc.ScriptType(ctx, t.Schema, t.Name) }))
		if (t.Kind == TypeBase || t.Kind == TypeRange && t.Canonical.Name != "") && !t.Shell {
			// Its I/O functions, or a range's CANONICAL, take or return it:
			// they are created on a shell, which CREATE TYPE then fills in.
			shell := b.put(ObjectAddress{}, item(ScriptedShellType, rankShellType, t.Schema, t.Name, t.Name, "shell "+label,
				statements("CREATE TYPE "+sc.opts.name(t.Schema, t.Name))))
			b.shells[i] = shell
			b.g.items[shell].of = b.g.items[i]
			b.g.add(i, shell, nil)
		}
	}
	domains, err := d.Domains(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, m := range domains {
		if b.skip(m.Address(), m.Origin) {
			continue
		}
		di := &domainItem{schema: m.Schema, name: m.Name}
		it := item(ScriptedDomain, rankType+1, m.Schema, m.Name, m.Name, "domain "+pgsql.QualifiedName(m.Schema, m.Name),
			func() (string, error) { return sc.scriptDomain(ctx, di.schema, di.name, di.detached) })
		it.domain, it.awaited = di, true
		b.put(m.Address(), it)
	}
	return nil
}

func (b *dbScript) collectRoutines() error {
	ctx, d, sc := b.ctx, b.sc.db, b.sc
	add := func(kind ScriptedKind, rank int, addr ObjectAddress, origin Origin, r *RoutineIdentity,
		script func(context.Context, string, string, []OID) (string, error)) {
		if b.skip(addr, origin) {
			return
		}
		args := r.ArgumentTypes
		b.put(addr, item(kind, rank, r.Schema, r.Name, r.Name+"("+strings.Join(r.ArgumentTypeNames, ", ")+")",
			string(kind)+" "+r.Signature(), func() (string, error) { return script(ctx, r.Schema, r.Name, args) }))
	}
	fns, err := d.Functions(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, f := range fns {
		add(ScriptedFunction, rankFunction, f.Address(), f.Origin, &f.RoutineIdentity, sc.ScriptFunction)
	}
	procs, err := d.Procedures(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, p := range procs {
		add(ScriptedProcedure, rankFunction+1, p.Address(), p.Origin, &p.RoutineIdentity, sc.ScriptProcedure)
	}
	aggs, err := d.Aggregates(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, a := range aggs {
		add(ScriptedAggregate, rankFunction+2, a.Address(), a.Origin, &a.RoutineIdentity, sc.ScriptAggregate)
	}
	return nil
}

// collectRelations: sequences, tables, views, materialized views, and
// their parts as items of their own.
func (b *dbScript) collectRelations() error {
	ctx, d, sc := b.ctx, b.sc.db, b.sc
	seqs, err := d.Sequences(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, q := range seqs {
		if b.skip(q.Address(), q.Origin) { // an identity sequence is its table's ('i')
			continue
		}
		label := "sequence " + pgsql.QualifiedName(q.Schema, q.Name)
		i := b.put(q.Address(), item(ScriptedSequence, rankSequence, q.Schema, q.Name, q.Name, label, func() (string, error) {
			return scriptOf(ctx, sc.in(q.Schema), func(ctx context.Context) (*Sequence, error) {
				return d.SequenceByName(ctx, q.Schema, q.Name)
			}, func(q *Sequence) (string, error) { return sc.sequenceScript(q, false) })
		}))
		if q.OwnedBy.Name != "" {
			ob := b.put(ObjectAddress{}, item(ScriptedSequenceOwnedBy, rankOwnedBy, q.Schema, q.Name, q.Name, label+" owned by",
				statements(sequenceOwnedBy(sc.opts.name(q.Schema, q.Name), q))))
			b.ownedBy[i] = ob
			b.g.items[ob].of = b.g.items[i]
			b.g.add(ob, i, nil)
		}
	}
	tables, err := d.Tables(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, t := range tables {
		if b.skip(t.Address(), t.Origin) {
			continue
		}
		var p *tableParts
		if err := sc.render(ctx, t.Schema, func(ctx context.Context) error {
			p, err = sc.readTable(ctx, t.Schema, t.Name)
			return err
		}); err != nil {
			return err
		}
		b.addTable(p)
	}
	b.addDefaultNames()
	views, err := d.Views(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, v := range views {
		if b.skip(v.Address(), v.Origin) {
			continue
		}
		var p *viewParts
		if err := sc.render(ctx, v.Schema, func(ctx context.Context) error {
			p, err = sc.readView(ctx, v.Schema, v.Name)
			return err
		}); err != nil {
			return err
		}
		b.addView(p)
	}
	mvs, err := d.MaterializedViews(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, m := range mvs {
		if b.skip(m.Address(), m.Origin) {
			continue
		}
		b.put(m.Address(), item(ScriptedMaterializedView, rankMaterializedView, m.Schema, m.Name, m.Name,
			"materialized view "+pgsql.QualifiedName(m.Schema, m.Name),
			func() (string, error) { return sc.ScriptMaterializedView(ctx, m.Schema, m.Name) }))
	}
	return nil
}

// part adds an item for a part of the relation item rel, on table.
func (b *dbScript) part(rel int, addr ObjectAddress, kind ScriptedKind, rank int, schema, table, name, label string,
	gen func() (string, error)) {
	it := item(kind, rank, schema, name, table+"\x00"+name, label, gen)
	it.obj.Table, it.of = table, b.g.items[rel]
	b.g.add(b.put(addr, it), rel, nil)
}

// addTable adds a table's item and its parts' (see
// ScriptDatabaseObjectList).
func (b *dbScript) addTable(p *tableParts) {
	p.setKeysApart()
	sc, o, t := b.sc, b.sc.opts, p.table
	rel := o.name(t.Schema, t.Name)
	qrel := pgsql.QualifiedName(t.Schema, t.Name)
	ti := &tableItem{parts: p, rel: rel}
	made, _ := ti.own().made()
	keyCopy := func(c *Constraint) bool { return slices.Contains(p.keyCopies, c) }
	comments := slices.DeleteFunc(inheritedComments(made.columns, made.constraints), keyCopy)
	bare := *p
	elsewhere := slices.Concat(comments, p.keyCopies)
	for _, x := range p.indexes {
		if c := p.remadeKey(x); c != nil {
			elsewhere = append(elsewhere, c) // its item's to write
		}
	}
	bare.constraints = withoutComments(p.constraints, elsewhere)
	ti.parts = &bare
	it := item(ScriptedTable, rankTable, t.Schema, t.Name, t.Name, "table "+qrel, func() (string, error) {
		return sc.tableScript(ti.own())
	})
	it.table = ti
	i := b.put(t.Address(), it)
	line := b.addLineage(i, t.Schema, t.Name, t.Parents)
	for _, c := range p.constraints {
		copied := keyCopy(c)
		if !separateConstraint(c) && !copied {
			continue
		}
		addr, kind, rank := c.Address(), ScriptedConstraint, rankConstraint
		if c.Kind == ConstraintForeignKey {
			kind, rank = ScriptedForeignKey, rankForeignKey
			if b.foreignKeys == nil {
				b.foreignKeys = map[string][]foreignKeyItem{}
			}
			b.foreignKeys[qrel] = append(b.foreignKeys[qrel], foreignKeyItem{len(b.g.items), c, copied}) // the part added next
		}
		if copied { // what needs the key needs the topmost one
			if b.keyCopies == nil {
				b.keyCopies = map[ObjectAddress]int{}
			}
			b.keyCopies[addr] = len(b.g.items)
			addr = ObjectAddress{}
		}
		cname := pgsql.QuoteIdent(c.Name)
		b.part(i, addr, kind, rank, t.Schema, t.Name, c.Name, string(kind)+" "+cname+" on "+qrel,
			statements(append(sc.addSeparate(p, rel, c), o.comment("CONSTRAINT "+cname+" ON "+rel, c.Comment))...))
		line.added = append(line.added, addedConstraint{c, len(b.g.items) - 1})
	}
	b.addInheritedComments(i, t.Schema, t.Name, rel, comments)
	if t.IsPartition && len(t.Parents) == 1 {
		if b.partitionOf == nil {
			b.partitionOf = map[string]string{}
		}
		b.partitionOf[qrel] = t.Parents[0].QualifiedName()
	}
	if s := sc.remakeAttached(p, rel); s != "" {
		b.part(i, ObjectAddress{}, ScriptedIndex, rankIndex, t.Schema, t.Name, "", "indexes of "+qrel, statements(s))
		r := indexRemake{item: len(b.g.items) - 1}
		for _, x := range p.indexes {
			if p.madeWithParent(x) {
				r.indexes = append(r.indexes, x.Address())
			}
		}
		if b.remakes == nil {
			b.remakes = map[string]indexRemake{}
		}
		b.remakes[qrel] = r
	}
	makers, states := map[OID]int{}, map[OID]int{}
	for _, x := range p.indexes {
		if p.madeWithParent(x) {
			if stmts := sc.attachedIndexStatements(p, x, rel); len(stmts) > 0 {
				b.part(i, ObjectAddress{}, ScriptedIndex, rankIndex, t.Schema, t.Name, x.Name,
					"index "+pgsql.QualifiedName(t.Schema, x.Name), statements(stmts...))
				states[x.OID] = len(b.g.items) - 1
				b.setIndexState(x.Address(), states[x.OID])
			}
			continue
		}
		if failedIndex(x, t.Kind == RelationPartitionedTable) {
			b.part(i, x.Address(), ScriptedIndex, rankIndex, t.Schema, t.Name, x.Name, "index "+pgsql.QualifiedName(t.Schema, x.Name),
				func() (string, error) {
					return "", unsupportedf("pgmo: script index %s: it is invalid, left by a CREATE INDEX CONCURRENTLY that failed", pgsql.QualifiedName(t.Schema, x.Name))
				})
			continue
		}
		at := x.Address()
		var stmts []string
		if c := p.remadeKey(x); c != nil {
			at = c.Address()
			stmts = append(stmts, addConstraint(t, rel, c), o.comment("CONSTRAINT "+pgsql.QuoteIdent(c.Name)+" ON "+rel, c.Comment))
		}
		stmts = append(stmts, sc.indexStatements([]*Index{x}, rel, t.Kind == RelationPartitionedTable)...)
		stmts = append(stmts, indexStatistics(x, o.name(t.Schema, x.Name))...)
		if c := o.comment("INDEX "+o.name(t.Schema, x.Name), x.Comment); c != "" {
			stmts = append(stmts, c)
		}
		if len(stmts) == 0 { // a constraint's, with nothing to add to it
			continue
		}
		b.part(i, at, ScriptedIndex, rankIndex, t.Schema, t.Name, x.Name,
			"index "+pgsql.QualifiedName(t.Schema, x.Name), statements(stmts...))
		makers[x.OID] = len(b.g.items) - 1
	}
	b.addPartitionIndexes(i, p, makers, states)
	b.addNames(i, p, makers, states)
	b.addStatistics(i, t.Schema, t.Name, p.statistics)
	for _, r := range p.rules {
		rname := pgsql.QuoteIdent(r.Name)
		b.part(i, ObjectAddress{Catalog: "pg_rewrite", OID: r.OID}, ScriptedRule, rankRule, t.Schema, t.Name, r.Name,
			"rule "+rname+" on "+qrel,
			statements(append(ruleStatements(r, rel, false), o.comment("RULE "+rname+" ON "+rel, r.Comment))...))
	}
	b.addTriggers(i, t.Schema, t.Name, rel, p.triggers)
	for _, pol := range p.policies {
		pname := pgsql.QuoteIdent(pol.Name)
		b.part(i, pol.Address(), ScriptedPolicy, rankPolicy, t.Schema, t.Name, pol.Name, "policy "+pname+" on "+qrel,
			statements(policyCreate(pol, rel), o.comment("POLICY "+pname+" ON "+rel, pol.Comment)))
	}
}

// indexRemake is an item making indexes anew, and those.
type indexRemake struct {
	item    int
	indexes []ObjectAddress
}

// setIndexState records i as the item restating what the index at a has of its
// own.
func (b *dbScript) setIndexState(a ObjectAddress, i int) {
	if b.indexStates == nil {
		b.indexStates = map[ObjectAddress]int{}
	}
	b.indexStates[a] = i
}

// linkAttached orders the items over partitions' indexes: each after what makes
// the topmost index, and after those making anew the indexes of its table and
// of the tables above, which take the partitions' along. A partition's own
// indexes follow those over its others: until they have run, one made with its
// parent's may have the name of its own.
func (b *dbScript) linkAttached() {
	after := func(i int, table string) {
		for ; table != ""; table = b.partitionOf[table] {
			if r, ok := b.remakes[table]; ok {
				b.g.add(i, r.item, nil)
			}
		}
	}
	states := map[string][]int{} // by the table's qualified name
	for a, i := range b.indexStates {
		if maker, _, ok := b.node(a); ok && maker != i {
			b.g.add(i, maker, nil)
		}
		o := b.g.items[i].obj
		table := pgsql.QualifiedName(o.Schema, o.Table)
		after(i, table)
		states[table] = append(states[table], i)
	}
	for a, i := range b.byAddr {
		o := b.g.items[i].obj
		if o.Kind != ScriptedIndex || b.root(a) != a { // a key's is made with the table
			continue
		}
		for _, state := range states[pgsql.QualifiedName(o.Schema, o.Table)] {
			b.g.add(i, state, nil)
		}
	}
	for table, r := range b.remakes {
		for _, a := range r.indexes {
			if maker, _, ok := b.node(a); ok {
				b.g.add(r.item, maker, nil)
			}
		}
		after(r.item, b.partitionOf[table])
	}
}

// addStatistics adds an item for each statistics object on the relation item
// rel but an extension's members.
func (b *dbScript) addStatistics(rel int, schema, table string, stats []*StatisticsObject) {
	o := b.sc.opts
	for _, s := range stats {
		if s.IsExtensionMember() {
			continue
		}
		one := []*StatisticsObject{s}
		it := item(ScriptedStatisticsObject, rankStatistics, s.Schema, s.Name, s.Name,
			"statistics object "+pgsql.QualifiedName(s.Schema, s.Name),
			statements(append(o.relationStatistics(one, schema), o.relationStatisticsTail(one, schema)...)...))
		it.obj.Table, it.path, it.of = table, schema, b.g.items[rel]
		b.g.add(b.put(ObjectAddress{Catalog: "pg_statistic_ext", OID: s.OID}, it), rel, nil)
	}
}

// addTriggers adds an item for each trigger on the relation item rel; for a
// partition's copy of its parent's, only one setting a state of its own or a
// comment.
func (b *dbScript) addTriggers(rel int, schema, table, relName string, triggers []*Trigger) {
	o := b.sc.opts
	for _, tr := range triggers {
		tname := pgsql.QuoteIdent(tr.Name)
		comment := o.comment("TRIGGER "+tname+" ON "+relName, tr.Comment)
		if tr.Inherited {
			if state := inheritedTriggerState(tr, relName); state != "" || comment != "" {
				b.part(rel, ObjectAddress{}, ScriptedTrigger, rankTrigger, schema, table, tr.Name,
					"trigger "+tname+" on "+pgsql.QualifiedName(schema, table), statements(state, comment))
				if b.triggerStates == nil {
					b.triggerStates = map[ObjectAddress]int{}
				}
				b.triggerStates[tr.Address()] = len(b.g.items) - 1
			}
			continue
		}
		b.part(rel, tr.Address(), ScriptedTrigger, rankTrigger, schema, table, tr.Name,
			"trigger "+tname+" on "+pgsql.QualifiedName(schema, table),
			statements(append(b.sc.triggerStatements(tr, relName, false), comment)...))
	}
}

// own is the table's parts its own item writes: no foreign key or NOT
// VALID constraint, index, statistics object, rule, trigger or policy —
// each an item of its own — and none of the detached defaults and CHECK
// constraints.
func (ti *tableItem) own() *tableParts {
	p := *ti.parts
	p.indexes, p.statistics, p.rules, p.triggers, p.policies = nil, nil, nil, nil, nil
	p.constraints, p.keyCopies = nil, nil
	nullable := map[string]bool{} // the columns whose NOT NULL is an item of its own
	for _, c := range ti.parts.constraints {
		if separateConstraint(c) {
			if c.Kind == ConstraintNotNull {
				for _, col := range c.Columns {
					nullable[col] = true
				}
			}
			continue
		}
		if slices.Contains(ti.detached, orderPart{name: c.Name, constraint: true, detachable: true}) {
			continue
		}
		p.constraints = append(p.constraints, c)
	}
	p.columns = make([]*Column, len(ti.parts.columns))
	for k, c := range ti.parts.columns {
		if c.Default != "" && slices.Contains(ti.detached, orderPart{name: c.Name, detachable: true}) {
			cc := *c
			cc.Default = ""
			c = &cc
		}
		if nullable[c.Name] {
			cc := *c
			cc.NotNull = false
			c = &cc
		}
		p.columns[k] = c
	}
	return &p
}

// detach makes the item writing parts of the item t after it; nil when t is
// not a table's, a domain's, a view's or an operator family's.
func (b *dbScript) detach(t *dbItem, parts []orderPart) *dbItem {
	var it *dbItem
	switch {
	case t.table != nil:
		it = b.detachTable(t.table, parts)
	case t.domain != nil:
		it = b.detachDomain(t.domain, parts)
	case t.view != nil:
		return b.detachView(t) // the dummy follows the view, not the other way
	case t.family != nil:
		it = b.detachFamily(t.family)
	default:
		return nil
	}
	it.of = t
	return it
}

// detachDomain detaches CHECK constraints of the domain di: each as ALTER
// DOMAIN … ADD CONSTRAINT with its comment.
func (b *dbScript) detachDomain(di *domainItem, parts []orderPart) *dbItem {
	qname := pgsql.QualifiedName(di.schema, di.name)
	var names, labels []string
	for _, part := range parts {
		names = append(names, part.name)
		labels = append(labels, "constraint "+pgsql.QuoteIdent(part.name)+" on domain "+qname)
	}
	di.detached = append(di.detached, names...)
	return item(ScriptedConstraint, rankDetached, di.schema, names[0], di.name+"\x00"+names[0], strings.Join(labels, ", "),
		func() (string, error) { return b.sc.scriptDomainConstraints(b.ctx, di.schema, di.name, names) })
}

// detachView makes t, a view's item, write a dummy of the view, and returns
// the item replacing it with the view.
func (b *dbScript) detachView(t *dbItem) *dbItem {
	vi := t.view
	real := *vi.parts
	real.replace = true
	it := item(ScriptedView, rankView, t.schema, t.obj.Name, t.sort, t.obj.Label,
		func() (string, error) { return b.sc.viewScript(&real) })
	vi.detached = true
	t.obj.Kind, t.obj.Label = ScriptedDummyView, "dummy "+t.obj.Label
	t.of = it
	return it
}

// detachTable detaches parts of the table ti: each default as ALTER TABLE …
// ALTER COLUMN … SET DEFAULT, each CHECK constraint as ALTER TABLE … ADD
// CONSTRAINT with its comment.
func (b *dbScript) detachTable(ti *tableItem, parts []orderPart) *dbItem {
	o, tbl := b.sc.opts, ti.parts.table
	alter := alterTable(tbl, ti.rel)
	qrel := pgsql.QualifiedName(tbl.Schema, tbl.Name)
	var stmts, labels []string
	kind := ScriptedDefault
	for _, part := range parts {
		ti.detached = append(ti.detached, part)
		if part.constraint {
			kind = ScriptedConstraint
			for _, c := range ti.parts.constraints {
				if c.Name == part.name {
					cname := pgsql.QuoteIdent(c.Name)
					stmts = append(stmts, addConstraint(tbl, ti.rel, c), o.comment("CONSTRAINT "+cname+" ON "+ti.rel, c.Comment))
				}
			}
			labels = append(labels, "constraint "+pgsql.QuoteIdent(part.name)+" on "+qrel)
			continue
		}
		for _, c := range ti.parts.columns {
			if c.Name == part.name && c.Default != "" {
				stmts = append(stmts, alter+" ALTER COLUMN "+pgsql.QuoteIdent(c.Name)+" SET DEFAULT "+c.Default)
			}
		}
		labels = append(labels, "default of "+qrel+"."+pgsql.QuoteIdent(part.name))
	}
	it := item(kind, rankDetached, tbl.Schema, parts[0].name, tbl.Name+"\x00"+parts[0].name, strings.Join(labels, ", "), statements(stmts...))
	it.obj.Table = tbl.Name
	return it
}

// addView adds a view's item, without its triggers and rules, and theirs.
func (b *dbScript) addView(p *viewParts) {
	sc, o, v := b.sc, b.sc.opts, p.view
	rel := o.name(v.Schema, v.Name)
	qrel := pgsql.QualifiedName(v.Schema, v.Name)
	own := *p
	own.triggers, own.rules = nil, nil
	vi := &viewItem{parts: &own}
	it := item(ScriptedView, rankView, v.Schema, v.Name, v.Name, "view "+qrel, func() (string, error) {
		if vi.detached {
			return statements(dummyView(rel, own.columns))()
		}
		return sc.viewScript(&own)
	})
	it.view, it.awaited = vi, true
	i := b.put(v.Address(), it)
	for _, r := range p.rules {
		rname := pgsql.QuoteIdent(r.Name)
		b.part(i, ObjectAddress{Catalog: "pg_rewrite", OID: r.OID}, ScriptedRule, rankRule, v.Schema, v.Name, r.Name,
			"rule "+rname+" on "+qrel,
			statements(append(ruleStatements(r, rel, false), o.comment("RULE "+rname+" ON "+rel, r.Comment))...))
	}
	b.addTriggers(i, v.Schema, v.Name, rel, p.triggers)
}

// collectForeignData: foreign data wrappers, servers, user mappings and
// foreign tables (a foreign table's triggers and statistics objects items of
// their own).
func (b *dbScript) collectForeignData() error {
	ctx, d, sc := b.ctx, b.sc.db, b.sc
	fdws, err := d.ForeignDataWrappers(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, w := range fdws {
		if b.skip(w.Address(), w.Origin) {
			continue
		}
		b.put(w.Address(), item(ScriptedForeignDataWrapper, rankForeignData, "", w.Name, w.Name, "foreign data wrapper "+pgsql.QuoteIdent(w.Name),
			func() (string, error) { return sc.ScriptForeignDataWrapper(ctx, w.Name) }))
	}
	servers, err := d.ForeignServers(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, s := range servers {
		if b.skip(s.Address(), s.Origin) {
			continue
		}
		b.put(s.Address(), item(ScriptedForeignServer, rankForeignData+1, "", s.Name, s.Name, "foreign server "+pgsql.QuoteIdent(s.Name),
			func() (string, error) { return sc.ScriptForeignServer(ctx, s.Name) }))
	}
	maps, err := d.UserMappings(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, u := range maps {
		if b.skip(u.Address(), Origin{}) {
			continue
		}
		user := "PUBLIC"
		if u.User != "" {
			user = pgsql.QuoteIdent(u.User)
		}
		it := item(ScriptedUserMapping, rankForeignData+2, "", u.User, u.Server+"\x00"+u.User,
			"user mapping for "+user+" server "+pgsql.QuoteIdent(u.Server),
			func() (string, error) { return sc.ScriptUserMapping(ctx, u.Server, u.User) })
		it.obj.Table = u.Server
		b.put(u.Address(), it)
	}
	fts, err := d.ForeignTables(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, f := range fts {
		if b.skip(f.Address(), f.Origin) {
			continue
		}
		var p *foreignTableParts
		if err := sc.render(ctx, f.Schema, func(ctx context.Context) error {
			p, err = sc.readForeignTable(ctx, f.Schema, f.Name)
			return err
		}); err != nil {
			return err
		}
		own := *p
		own.triggers, own.statistics = nil, nil
		columns, constraints := p.columns, p.constraints
		if f.IsPartition && len(f.Parents) == 1 && foreignMadeApart(columns, constraints) { // as foreignTableScript's
			columns, constraints = standaloneParts(columns, constraints)
		}
		comments := inheritedComments(columns, constraints)
		own.constraints = withoutComments(p.constraints, comments)
		i := b.put(f.Address(), item(ScriptedForeignTable, rankTable+1, f.Schema, f.Name, f.Name,
			"foreign table "+pgsql.QualifiedName(f.Schema, f.Name),
			func() (string, error) { return sc.foreignTableScript(&own) }))
		b.addLineage(i, f.Schema, f.Name, f.Parents)
		b.addInheritedComments(i, f.Schema, f.Name, sc.opts.name(f.Schema, f.Name), comments)
		b.addStatistics(i, f.Schema, f.Name, p.statistics)
		b.addTriggers(i, f.Schema, f.Name, sc.opts.name(f.Schema, f.Name), p.triggers)
	}
	return nil
}

// collectLate: the publications, the default privileges, the privileges changed on initdb's
// objects, event triggers, and a note for each object of a kind pgmo does not
// script.
func (b *dbScript) collectLate() error {
	ctx, d, sc := b.ctx, b.sc.db, b.sc
	pubs, err := d.Publications(ctx, ObjectFilter{})
	if err != nil {
		return err
	}
	for _, p := range pubs {
		b.put(p.Address(), item(ScriptedPublication, rankPublication, "", p.Name, p.Name, "publication "+p.QualifiedName(),
			func() (string, error) { return sc.ScriptPublication(ctx, p.Name) }))
	}
	if sc.opts.IncludePrivileges {
		all, err := d.DefaultPrivileges(ctx)
		if err != nil {
			return err
		}
		all = slices.DeleteFunc(all, func(e DefaultPrivileges) bool { return IsSystemSchema(e.Schema) })
		if len(all) > 0 {
			stmts, err := defaultPrivilegeStatements(all, d.server.version)
			if err != nil {
				return fmt.Errorf("pgmo: script the default privileges of database %q: %w", d.Name, err)
			}
			b.put(ObjectAddress{}, item(ScriptedDefaultPrivileges, rankDefaultPrivileges, "", "", "",
				"default privileges", statements(stmts...)))
		}
	}
	changed, err := sc.changedPrivileges(ctx, 0)
	if err != nil {
		return err
	}
	if len(changed) > 0 {
		b.put(ObjectAddress{}, item(ScriptedSystemPrivileges, rankSystemPrivileges, "", "", "",
			"system privileges", statements(changed...)))
	}
	evts, err := d.EventTriggers(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, e := range evts {
		if b.skip(e.Address(), e.Origin) {
			continue
		}
		b.put(e.Address(), item(ScriptedEventTrigger, rankEventTrigger, "", e.Name, e.Name, "event trigger "+pgsql.QuoteIdent(e.Name),
			func() (string, error) { return sc.ScriptEventTrigger(ctx, e.Name) }))
	}
	others, err := d.unscriptedObjects(ctx)
	if err != nil {
		return err
	}
	for _, what := range others {
		b.put(ObjectAddress{}, item(ScriptedUnsupported, rankUnsupported, "", what, what, what, func() (string, error) {
			return "", unsupportedf("pgmo: script %s: pgmo does not script its kind", what)
		}))
	}
	return nil
}

// dependOnExtensions restates each ALTER … DEPENDS ON EXTENSION with the item
// creating its object. An index or trigger no item of its own creates (a
// constraint's index, a partition's copy) gets one, after what makes it.
func (b *dbScript) dependOnExtensions(deps []extensionDependency) {
	for _, x := range deps {
		if i, ok := b.byAddr[x.obj]; ok {
			b.g.items[i].after = append(b.g.items[i].after, x.statement)
			continue
		}
		part, ok := b.parts[x.obj]
		if !ok {
			continue
		}
		rel, ok := b.byAddr[part.owner]
		if !ok {
			continue
		}
		if i, ok := b.indexStates[x.obj]; ok { // which gives it its name
			b.g.items[i].after = append(b.g.items[i].after, x.statement)
			if ext, ok := b.byAddr[x.extension]; ok {
				b.g.add(i, ext, nil)
			}
			continue
		}
		kind, rank := ScriptedIndex, rankIndex
		if x.obj.Catalog == "pg_trigger" {
			kind, rank = ScriptedTrigger, rankTrigger
		}
		table := b.g.items[rel].obj
		it := item(kind, rank, table.Schema, x.name, table.Name+"\x00"+x.name,
			string(kind)+" "+pgsql.QuoteIdent(x.name)+" on "+pgsql.QualifiedName(table.Schema, table.Name), statements(x.statement))
		it.obj.Table, it.of = table.Name, b.g.items[rel]
		maker, _, made := b.node(x.obj)
		i := b.put(ObjectAddress{}, it)
		if kind == ScriptedIndex {
			b.setIndexState(x.obj, i)
		}
		b.g.add(i, rel, nil)
		if made && maker != rel {
			b.g.add(i, maker, nil)
		}
		if ext, ok := b.byAddr[x.extension]; ok {
			b.g.add(i, ext, nil)
		}
	}
}

// ------------------------------------------------------------
// Linking the items
// ------------------------------------------------------------

// node is the item creating the object at a, and the part of it a is when
// its item writes it inside its own statement (a table's default or
// constraint, a domain's constraint, a view's query or default, an operator
// family's loose member); ok false when no item creates it.
func (b *dbScript) node(a ObjectAddress) (int, *orderPart, bool) {
	rewrite := a.Catalog == "pg_rewrite"
	a = b.root(a)
	if i, ok := b.byAddr[a]; ok {
		if rewrite && b.g.items[i].view != nil { // its _RETURN rule, which is its query
			return i, &viewQueryPart, true
		}
		return i, nil, true
	}
	pr, ok := b.parts[a]
	if !ok {
		return -1, nil, false
	}
	i, ok := b.byAddr[b.root(pr.owner)]
	if !ok {
		return -1, nil, false
	}
	it := b.g.items[i]
	switch pr.part.Catalog {
	case "pg_amop", "pg_amproc":
		if it.family != nil {
			return i, &familyMembersPart, true
		}
	case "pg_attrdef":
		if it.view != nil {
			return i, &viewQueryPart, true
		}
		return i, &orderPart{name: pr.name, detachable: pr.kind == "d" && it.table != nil}, true
	case "pg_constraint":
		return i, &orderPart{name: pr.name, constraint: true, detachable: pr.kind == "c" && (it.table != nil || it.domain != nil)}, true
	}
	return i, nil, true
}

// link adds every edge between items to the graph (see the file comment of
// scripter_database_order.go) and records what each item needs that no
// item creates.
func (b *dbScript) link(edges []orderEdgeRow) error {
	type edge struct {
		from, to int
		part     *orderPart
	}
	var out []edge
	has := map[[2]int]bool{}
	for _, e := range edges {
		from, part, ok := b.node(e.obj)
		if !ok {
			continue
		}
		if ob, owned := b.ownedBy[from]; owned && e.deptype == "a" && b.root(e.obj) == e.obj {
			from = ob // the sequence's OWNED BY needs the table, not its CREATE
		}
		to, _, ok := b.node(e.ref)
		if !ok && e.ref.OID < FirstNormalObjectID {
			continue // in every database
		}
		if !ok {
			if it := b.g.items[from]; !slices.Contains(it.unscripted, b.root(e.ref)) {
				it.unscripted = append(it.unscripted, b.root(e.ref))
			}
			continue
		}
		// A partition's copy of a key or an index is made with the partition
		// where that comes later, so neither the partitioned table whose CREATE
		// writes the key nor the index needs a partition (but for those of
		// linkPartitionIndexes).
		if p, ok := b.parts[e.obj]; ok && (b.g.items[from].table != nil ||
			b.g.items[from].obj.Kind == ScriptedIndex && b.root(e.obj) != e.obj) {
			if own, ok := b.byAddr[p.owner]; ok && own == to {
				continue
			}
		}
		out = append(out, edge{from, to, part})
		has[[2]int{from, to}] = true
		// What a key needs its copy, added before it, needs too.
		if i, ok := b.keyCopies[e.obj]; ok && to != from {
			out = append(out, edge{i, to, nil})
			has[[2]int{i, to}] = true
		}
	}
	for _, e := range out {
		// A base type's I/O function, or a range's CANONICAL, needs only its shell.
		if shell, ok := b.shells[e.to]; ok && has[[2]int{e.to, e.from}] {
			e.to = shell
		}
		b.g.add(e.from, e.to, e.part)
	}
	b.linkAttached()
	b.linkInheritedComments()
	// Setting a trigger's state sets it on every partition's copy too, so a
	// copy's own state follows each of its parents'.
	for copied, i := range b.triggerStates {
		for a, ok := b.owner[copied]; ok; a, ok = b.owner[a] {
			if p, ok := b.triggerStates[a]; ok {
				b.g.add(i, p, nil)
			} else if p, ok := b.byAddr[a]; ok {
				b.g.add(i, p, nil)
			}
		}
	}
	b.linkPartitionKeys()
	b.linkPartitionIndexes()
	b.linkCopyNames()
	b.linkAttachedKeys()
	return nil
}

// ------------------------------------------------------------
// Writing the script
// ------------------------------------------------------------

// script writes each wanted item in order, reporting progress. An item
// that cannot be scripted (ErrUnsupported), or needs one that is not
// scripted, becomes a comment with its Note set; any other error, and a
// done ctx, ends the script.
func (b *dbScript) script(order []int) ([]ScriptedObject, error) {
	g := b.g
	// needs, before sort consumed them: what each item needs, by item.
	needs := make([][]int, len(g.items))
	for i := range g.items {
		for _, d := range g.dependents[i] {
			if g.follows[[2]int{d, i}] {
				continue
			}
			needs[d] = append(needs[d], i)
		}
	}
	var unscripted []ObjectAddress
	for _, it := range g.items {
		for _, a := range it.unscripted {
			if !slices.Contains(unscripted, a) {
				unscripted = append(unscripted, a)
			}
		}
	}
	descs, err := b.sc.db.describeObjects(b.ctx, unscripted)
	if err != nil {
		return nil, err
	}
	describe := func(a ObjectAddress) string {
		if k := slices.Index(unscripted, a); k >= 0 && k < len(descs) && descs[k] != "" {
			return descs[k]
		}
		return fmt.Sprintf("%s %d", a.Catalog, a.OID)
	}

	progress := b.o.Progress
	if progress == nil {
		progress = func(int, int) {}
	}
	total := 0
	for _, i := range order {
		if b.want(g.items[i].obj.Kind) && b.selected(g.items[i]) {
			total++
		}
	}
	missing := make([]bool, len(g.items))
	out := make([]ScriptedObject, 0, total)
	progress(0, total)
	for _, i := range order {
		it := g.items[i]
		var err error
		switch {
		case len(it.unscripted) > 0:
			err = unsupportedf("pgmo: script %s: needs %s, which pgmo does not script", it.obj.Label, describe(it.unscripted[0]))
		case slices.ContainsFunc(needs[i], func(j int) bool { return missing[j] }):
			j := needs[i][slices.IndexFunc(needs[i], func(j int) bool { return missing[j] })]
			err = unsupportedf("pgmo: script %s: needs %s, which is not scripted", it.obj.Label, g.items[j].obj.Label)
		}
		if !b.want(it.obj.Kind) {
			missing[i] = err != nil
			continue
		}
		if !b.selected(it) {
			continue // left out by choice: the target may hold it
		}
		b.warnUnselected(it, needs[i])
		if cerr := b.ctx.Err(); cerr != nil {
			return nil, fmt.Errorf("pgmo: script the objects of database %q: %w", b.sc.db.Name, cerr)
		}
		obj := it.obj
		var sql string
		if err == nil {
			sql, err = it.gen()
		}
		if err == nil && len(it.after) > 0 {
			more, _ := statements(it.after...)()
			sql = strings.TrimSuffix(sql, "\n") + "\n\n" + more
		}
		if err != nil {
			if !errors.Is(err, ErrUnsupported) {
				return nil, err
			}
			missing[i] = true
			obj.Note = err.Error()
			sql = "-- not scripted: " + pgsql.CommentSafe(err.Error()) + "\n"
		} else if !b.sc.opts.SchemaQualify {
			sql = "SELECT pg_catalog.set_config('search_path', " + pgsql.QuoteLiteral(b.sc.opts.renderPath(it.path)) + ", false);\n\n" + sql
		}
		obj.SQL = sql
		out = append(out, obj)
		progress(len(out), total)
	}
	return out, nil
}

// warnUnselected records each of needs, the items it needs, that Select left
// out.
func (b *dbScript) warnUnselected(it *dbItem, needs []int) {
	slices.Sort(needs)
	for _, j := range needs {
		dep := b.g.items[j]
		if b.selected(dep) {
			continue
		}
		w := warningf("%s needs %s, which is not selected", it.obj.Label, dep.main().obj.Label)
		if !slices.Contains(b.unselected, w) {
			b.unselected = append(b.unselected, w)
		}
	}
}
