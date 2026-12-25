package pgmo

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Operator classes and families
// ============================================================
//
// operator_class.go reads a database's operator classes and families from
// pg_opclass and pg_opfamily, with their operators (pg_amop) and support
// functions (pg_amproc), through the database's own pool. Both are a schema's
// objects named per access method, so every statement names one schema.name
// USING method. Neither has an ACL, and every role reads both.
//
// pg_amop and pg_amproc rows belong to a family. Which of them are a class's
// is in pg_depend alone: a row the class cannot do without has an edge to the
// class, and is dropped with it; every other one — a cross-type operator, a
// GiST or GIN class's operators, whatever ALTER OPERATOR FAMILY … ADD added —
// has one to the family (the access method's amadjustmembers decides). initdb's
// rows have no edges, the objects being pinned; for those a class has the ones
// on its input type both sides, which is what CREATE OPERATOR CLASS makes.

// OperatorFamily is one operator family of a database. Read it with
// Database.OperatorFamilies or Database.OperatorFamilyByName;
// Database.OperatorFamilyRef is a handle holding the names alone.
type OperatorFamily struct {
	db *Database

	// Origin: IsSystem for a family in a system schema (pg_catalog's);
	// Extension for one an extension owns.
	Origin

	OID    OID
	Schema string
	Name   string

	// Method is the index access method's name (opfmethod): "btree".
	Method string

	// Owner is the owning role's name (opfowner).
	Owner string

	// Classes are the family's operator classes, by schema and name. DROP
	// OPERATOR FAMILY drops them with it.
	Classes []ObjectName

	// Operators and Functions are the family's loose members, those no class
	// owns: what ALTER OPERATOR FAMILY … ADD restates.
	Operators []FamilyOperator
	Functions []FamilyFunction

	// Comment is COMMENT ON OPERATOR FAMILY's text, empty for none.
	Comment string
}

// OperatorClass is one operator class of a database. Read it with
// Database.OperatorClasses or Database.OperatorClassByName;
// Database.OperatorClassRef is a handle holding the names alone.
type OperatorClass struct {
	db *Database

	// Origin: IsSystem for a class in a system schema (pg_catalog's);
	// Extension for one an extension owns.
	Origin

	OID    OID
	Schema string
	Name   string

	// Method is the index access method's name (opcmethod): "btree".
	Method string

	// Owner is the owning role's name (opcowner).
	Owner string

	// Family is the operator family it is in, one of the same method.
	Family ObjectName

	// InputType is the OID of the type it indexes (FOR TYPE) and Input its
	// name as DDL writes it. Default reports the type's default class for
	// the method.
	InputType OID
	Input     string
	Default   bool

	// StorageType is the OID of the type an index stores (STORAGE) and
	// Storage its name, 0 and empty where it is the input type.
	StorageType OID
	Storage     string

	// Operators and Functions are the members the class owns. Its family's
	// loose ones (OperatorFamily.Operators) serve it too: a GiST or GIN
	// class's operators are all there.
	Operators []FamilyOperator
	Functions []FamilyFunction

	// Comment is COMMENT ON OPERATOR CLASS's text, empty for none.
	Comment string
}

// FamilyOperator is one operator of an operator class or family (pg_amop).
type FamilyOperator struct {
	OID OID

	// Strategy is the strategy number the access method gives it.
	Strategy int

	// Operator is the operator, LeftType and RightType its operand types'
	// OIDs, Left and Right their names as DDL writes them.
	Operator            ObjectName
	LeftType, RightType OID
	Left, Right         string

	// OrderBy is the btree family an ordering operator sorts by (FOR ORDER
	// BY), zero for a search operator.
	OrderBy ObjectName
}

// Signature is the operator as CREATE OPERATOR CLASS names it:
// "pg_catalog.< (integer, integer)".
func (o FamilyOperator) Signature() string {
	return pgsql.QuoteIdent(o.Operator.Schema) + "." + o.Operator.Name + " (" + o.Left + ", " + o.Right + ")"
}

// FamilyFunction is one support function of an operator class or family
// (pg_amproc).
type FamilyFunction struct {
	OID OID

	// Support is the support number the access method gives it.
	Support int

	// LeftType and RightType are the OIDs of the operand types it supports,
	// Left and Right their names as DDL writes them: not always its
	// arguments' types.
	LeftType, RightType OID
	Left, Right         string

	// Function is the function and FunctionArguments its argument types as
	// DDL writes them.
	Function          ObjectName
	FunctionArguments []string
}

// FunctionSignature is the function as CREATE OPERATOR CLASS names it:
// "pg_catalog.btint4cmp(integer, integer)".
func (f FamilyFunction) FunctionSignature() string {
	return f.Function.QualifiedName() + "(" + strings.Join(f.FunctionArguments, ", ") + ")"
}

// Database is the Database the family was read from.
func (f *OperatorFamily) Database() *Database { return f.db }

// QualifiedName is the family's schema-qualified name, quoted as DDL writes
// it. It is unique per access method only: see Signature.
func (f *OperatorFamily) QualifiedName() string { return pgsql.QualifiedName(f.Schema, f.Name) }

// Signature is the family's identity as DROP, ALTER and COMMENT ON OPERATOR
// FAMILY take it: "app.f USING btree".
func (f *OperatorFamily) Signature() string {
	return f.QualifiedName() + " USING " + pgsql.QuoteIdent(f.Method)
}

// Database is the Database the class was read from.
func (c *OperatorClass) Database() *Database { return c.db }

// QualifiedName is the class's schema-qualified name, quoted as DDL writes
// it. It is unique per access method only: see Signature.
func (c *OperatorClass) QualifiedName() string { return pgsql.QualifiedName(c.Schema, c.Name) }

// Signature is the class's identity as DROP, ALTER and COMMENT ON OPERATOR
// CLASS take it: "app.c USING btree".
func (c *OperatorClass) Signature() string {
	return c.QualifiedName() + " USING " + pgsql.QuoteIdent(c.Method)
}

// ------------------------------------------------------------
// Members
// ------------------------------------------------------------

// memberOwner is whose a pg_amop or pg_amproc row is.
type memberOwner struct {
	family OID
	// class is the class pg_depend ties it to, 0 for none.
	class OID
	// builtin reports a row of initdb's that a class of initdb's on both its
	// types owns.
	builtin bool
	// userMade reports that its operator or function is neither initdb's nor
	// an extension's member.
	userMade bool
}

// ownedBy reports a row the class c owns.
func (m memberOwner) ownedBy(c *OperatorClass, family, left, right OID) bool {
	if m.family != family {
		return false
	}
	return m.class == c.OID || m.builtin && c.OID < FirstNormalObjectID && left == c.InputType && right == c.InputType
}

// loose reports a row no class owns.
func (m memberOwner) loose() bool { return m.class == 0 && !m.builtin }

type ownedOperator struct {
	memberOwner
	FamilyOperator
}

type ownedFunction struct {
	memberOwner
	FamilyFunction
}

// memberOwnerColumns read a memberOwner, in its dest's order, for the row m of
// pg_amop or pg_amproc, whose columns start with prefix; impl is its operator's
// or function's OID.
func memberOwnerColumns(prefix, impl string) string {
	return `m.` + prefix + `family, COALESCE(dc.refobjid, 0), bc.family IS NOT NULL, ` + impl + ` >= 16384 AND de.objid IS NULL`
}

// dest is memberOwnerColumns' destinations.
func (m *memberOwner) dest() []any {
	return []any{&m.family, &m.class, &m.builtin, &m.userMade}
}

// memberOwnerJoins join what memberOwnerColumns reads for the row m of catalog;
// impl is in implCatalog.
func memberOwnerJoins(catalog, prefix string, implCatalog catalogTable, impl string) string {
	return `LEFT JOIN pg_catalog.pg_depend dc ON dc.classid = '` + catalog + `'::pg_catalog.regclass AND dc.objid = m.oid
	AND dc.refclassid = 'pg_catalog.pg_opclass'::pg_catalog.regclass
LEFT JOIN (SELECT DISTINCT b.opcfamily, b.opcintype FROM pg_catalog.pg_opclass b WHERE b.oid < 16384) AS bc(family, type)
	ON m.oid < 16384 AND bc.family = m.` + prefix + `family AND bc.type = m.` + prefix + `lefttype AND bc.type = m.` + prefix + `righttype
LEFT JOIN pg_catalog.pg_depend de ON de.classid = '` + string(implCatalog) + `'::pg_catalog.regclass AND de.objid = ` + impl + `
	AND de.objsubid = 0 AND de.refclassid = 'pg_catalog.pg_extension'::pg_catalog.regclass AND de.deptype = 'e'`
}

// familyOperatorsQuery reads pg_amop rows m, up to its WHERE.
var familyOperatorsQuery = `SELECT ` + memberOwnerColumns("amop", "m.amopopr") + `,
	m.oid, m.amopstrategy::integer, ` + operatorName("oo") + `,
	m.amoplefttype, ` + typeName("lt") + `, m.amoprighttype, ` + typeName("rt") + `,
	` + objectNameColumns("opf", "sf") + `
FROM pg_catalog.pg_amop m
JOIN pg_catalog.pg_operator oo ON oo.oid = m.amopopr
JOIN pg_catalog.pg_namespace oon ON oon.oid = oo.oprnamespace
` + typeJoins("JOIN", "m.amoplefttype", "lt") + `
` + typeJoins("JOIN", "m.amoprighttype", "rt") + `
` + objectNameJoin("pg_catalog.pg_opfamily", "opf", "m.amopsortfamily", "sf") + `
` + memberOwnerJoins("pg_catalog.pg_amop", "amop", catalogOperator, "m.amopopr")

// familyFunctionsQuery reads pg_amproc rows m, up to its WHERE. The argument
// types are one grouped read, as a cast's function's are.
var familyFunctionsQuery = `SELECT ` + memberOwnerColumns("amproc", "m.amproc::pg_catalog.oid") + `,
	m.oid, m.amprocnum::integer, ` + procedureName("fp") + `, fa.types,
	m.amproclefttype, ` + typeName("lt") + `, m.amprocrighttype, ` + typeName("rt") + `
FROM pg_catalog.pg_amproc m
` + procedureJoin("m.amproc", "fp") + `
LEFT JOIN (SELECT x.proc, pg_catalog.array_agg(` + typeName("xt") + ` ORDER BY x.n)
	FROM (SELECT q.oid, u.oid, u.n
		FROM pg_catalog.pg_proc q,
		pg_catalog.unnest(q.proargtypes::pg_catalog.oid[]) WITH ORDINALITY AS u(oid, n)
		WHERE q.oid IN (SELECT p.amproc::pg_catalog.oid FROM pg_catalog.pg_amproc p)) AS x(proc, type, n)
	` + typeJoins("JOIN", "x.type", "xt") + `
	GROUP BY x.proc) AS fa(proc, types) ON fa.proc = m.amproc::pg_catalog.oid
` + typeJoins("JOIN", "m.amproclefttype", "lt") + `
` + typeJoins("JOIN", "m.amprocrighttype", "rt") + `
` + memberOwnerJoins("pg_catalog.pg_amproc", "amproc", catalogProc, "m.amproc::pg_catalog.oid")

// familyMembers reads the operators and functions of the families, sorted by
// number, then operand type names: an order a replay keeps, as the OIDs' is
// not.
func (d *Database) familyMembers(ctx context.Context, families []OID) ([]ownedOperator, []ownedFunction, error) {
	if len(families) == 0 {
		return nil, nil, nil
	}
	return d.readFamilyMembers(ctx, `
WHERE m.amopfamily = ANY ($1::pg_catalog.oid[])`, `
WHERE m.amprocfamily = ANY ($1::pg_catalog.oid[])`, families)
}

// addedFamilyMembers reads the loose operators and functions given after
// initdb to a family of initdb's or an extension's, but by an extension's
// script. Nothing in the catalog names whose such a member is; one the
// transaction that made an extension's members wrote is taken for that
// extension's, unless its operator or function is the user's. The xmin outlives
// freezing and VACUUM FULL.
func (d *Database) addedFamilyMembers(ctx context.Context) ([]ownedOperator, []ownedFunction, error) {
	where := func(prefix, impl string) string {
		family := "m." + prefix + "family"
		return `
WHERE m.oid >= 16384 AND dc.refobjid IS NULL AND (` + family + ` < 16384 OR ` + isExtensionMember(catalogOpFamily, family) + `)
	AND (` + impl + ` >= 16384 AND de.objid IS NULL OR m.xmin::pg_catalog.text NOT IN (SELECT e.xmin::pg_catalog.text FROM pg_catalog.pg_depend e
		WHERE e.refclassid = 'pg_catalog.pg_extension'::pg_catalog.regclass AND e.deptype = 'e'))`
	}
	return d.readFamilyMembers(ctx, where("amop", "m.amopopr"), where("amproc", "m.amproc::pg_catalog.oid"))
}

func (d *Database) readFamilyMembers(ctx context.Context, whereOperator, whereFunction string, args ...any) ([]ownedOperator, []ownedFunction, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, nil, err
	}
	ops, err := scanRows(ctx, q, fmt.Sprintf("read the operators of operator families of database %q", d.Name),
		func(scan func(...any) error) (ownedOperator, error) {
			var m ownedOperator
			var name []string
			err := scan(append(m.dest(), &m.OID, &m.Strategy, &name,
				&m.LeftType, &m.Left, &m.RightType, &m.Right, &m.OrderBy.Schema, &m.OrderBy.Name)...)
			m.Operator = objectNameOf(name)
			return m, err
		}, familyOperatorsQuery+whereOperator, args...)
	if err != nil {
		return nil, nil, err
	}
	fns, err := scanRows(ctx, q, fmt.Sprintf("read the functions of operator families of database %q", d.Name),
		func(scan func(...any) error) (ownedFunction, error) {
			var m ownedFunction
			var name []string
			err := scan(append(m.dest(), &m.OID, &m.Support, &name, &m.FunctionArguments,
				&m.LeftType, &m.Left, &m.RightType, &m.Right)...)
			m.Function = objectNameOf(name)
			return m, err
		}, familyFunctionsQuery+whereFunction, args...)
	if err != nil {
		return nil, nil, err
	}
	slices.SortFunc(ops, func(a, b ownedOperator) int {
		return cmp.Or(cmp.Compare(a.Strategy, b.Strategy), cmp.Compare(a.Left, b.Left), cmp.Compare(a.Right, b.Right), cmp.Compare(a.family, b.family))
	})
	slices.SortFunc(fns, func(a, b ownedFunction) int {
		return cmp.Or(cmp.Compare(a.Support, b.Support), cmp.Compare(a.Left, b.Left), cmp.Compare(a.Right, b.Right), cmp.Compare(a.family, b.family))
	})
	return ops, fns, nil
}

// ------------------------------------------------------------
// Families
// ------------------------------------------------------------

// operatorFamilySelect is the pg_opfamily read an *OperatorFamily is built
// from but its members, ending in WHERE true without an ORDER BY;
// scanOperatorFamily reads its row.
var operatorFamilySelect = `SELECT o.oid, n.nspname::pg_catalog.text, o.opfname::pg_catalog.text, am.amname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(o.opfowner)::pg_catalog.text,
	` + originJoinColumns("n.nspname") + `,
	fc.schemas, fc.names, COALESCE(ds.description, '')
FROM pg_catalog.pg_opfamily o
JOIN pg_catalog.pg_namespace n ON n.oid = o.opfnamespace
JOIN pg_catalog.pg_am am ON am.oid = o.opfmethod
LEFT JOIN (SELECT c.opcfamily, pg_catalog.array_agg(cn.nspname::pg_catalog.text ORDER BY cn.nspname, c.opcname),
		pg_catalog.array_agg(c.opcname::pg_catalog.text ORDER BY cn.nspname, c.opcname)
	FROM pg_catalog.pg_opclass c
	JOIN pg_catalog.pg_namespace cn ON cn.oid = c.opcnamespace
	GROUP BY c.opcfamily) AS fc(family, schemas, names) ON fc.family = o.oid
` + originJoin(catalogOpFamily, "o.oid") + `
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = o.oid
	AND ds.classoid = 'pg_catalog.pg_opfamily'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true`

// scanOperatorFamily builds an *OperatorFamily of d, without its members, from
// one operatorFamilySelect row.
func scanOperatorFamily(d *Database, scan func(...any) error) (*OperatorFamily, error) {
	f := &OperatorFamily{db: d}
	var schemas, names []string
	dest := []any{&f.OID, &f.Schema, &f.Name, &f.Method, &f.Owner}
	dest = append(dest, scanOrigin(&f.Origin)...)
	dest = append(dest, &schemas, &names, &f.Comment)
	if err := scan(dest...); err != nil {
		return nil, err
	}
	if len(schemas) != len(names) {
		return nil, fmt.Errorf("operator class arrays of different lengths: %d schemas, %d names", len(schemas), len(names))
	}
	for i := range names {
		f.Classes = append(f.Classes, ObjectName{Schema: schemas[i], Name: names[i]})
	}
	return f, nil
}

// fillFamilies reads the loose members of the families.
func (d *Database) fillFamilies(ctx context.Context, families ...*OperatorFamily) error {
	byOID := map[OID]*OperatorFamily{}
	oids := make([]OID, len(families))
	for i, f := range families {
		byOID[f.OID], oids[i] = f, f.OID
	}
	ops, fns, err := d.familyMembers(ctx, oids)
	if err != nil {
		return err
	}
	for _, m := range ops {
		if f := byOID[m.family]; f != nil && m.loose() {
			f.Operators = append(f.Operators, m.FamilyOperator)
		}
	}
	for _, m := range fns {
		if f := byOID[m.family]; f != nil && m.loose() {
			f.Functions = append(f.Functions, m.FamilyFunction)
		}
	}
	return nil
}

// operatorFamilyFilterColumns are an operator family listing's ObjectFilter
// columns.
var operatorFamilyFilterColumns = filterColumns{
	name:      "o.opfname",
	schema:    "n.nspname",
	system:    systemSchema("n.nspname"),
	extension: isExtensionMember(catalogOpFamily, "o.oid"),
}

// OperatorFamilies lists the database's operator families by schema, name,
// then access method, with their loose members, narrowed by f: Name on the
// family's name, Schema on its schema's, System for those in a system schema,
// ExtensionMember for those an extension owns. They are read through the
// database's own pool.
func (d *Database) OperatorFamilies(ctx context.Context, f ObjectFilter) ([]*OperatorFamily, error) {
	where, args, err := f.clause(operatorFamilyFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	out, err := scanRows(ctx, q, fmt.Sprintf("list operator families of database %q", d.Name), func(scan func(...any) error) (*OperatorFamily, error) {
		return scanOperatorFamily(d, scan)
	}, operatorFamilySelect+where+`
ORDER BY n.nspname, o.opfname, am.amname`, args...)
	if err != nil {
		return nil, err
	}
	if err := d.fillFamilies(ctx, out...); err != nil {
		return nil, err
	}
	return out, nil
}

// OperatorFamilyByName reads the operator family schema.name of the access
// method method — the catalog's unique key — with its loose members. schema is
// required (ErrSchemaRequired); none is ErrNotFound. Use OperatorFamilyRef
// instead when only a handle is needed.
func (d *Database) OperatorFamilyByName(ctx context.Context, schema, name, method string) (*OperatorFamily, error) {
	what := pgsql.QualifiedName(schema, name) + " USING " + pgsql.QuoteIdent(method)
	if schema == "" {
		return nil, fmt.Errorf("pgmo: read operator family %q: %w", name, ErrSchemaRequired)
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	f, err := readByName(ctx, q, d, scanOperatorFamily, operatorFamilySelect+`
	AND n.nspname = $1::pg_catalog.text AND o.opfname = $2::pg_catalog.text AND am.amname = $3::pg_catalog.text`,
		[]any{schema, name, method},
		notFoundf("pgmo: operator family %s not found in database %q", what, d.Name),
		fmt.Sprintf("read operator family %s of database %q", what, d.Name))
	if err != nil {
		return nil, err
	}
	if err := d.fillFamilies(ctx, f); err != nil {
		return nil, err
	}
	return f, nil
}

// OperatorFamilyRef returns a handle for the operator family schema.name of
// the access method method without reading the catalog: Schema, Name and Method
// are set and every other field is zero, the OID included. It is not
// interchangeable with OperatorFamilyByName.
func (d *Database) OperatorFamilyRef(schema, name, method string) *OperatorFamily {
	return &OperatorFamily{db: d, Schema: schema, Name: name, Method: method}
}

// ------------------------------------------------------------
// Classes
// ------------------------------------------------------------

// operatorClassSelect is the pg_opclass read an *OperatorClass is built from
// but its members, ending in WHERE true without an ORDER BY;
// scanOperatorClass reads its row.
var operatorClassSelect = `SELECT o.oid, n.nspname::pg_catalog.text, o.opcname::pg_catalog.text, am.amname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(o.opcowner)::pg_catalog.text,
	` + originJoinColumns("n.nspname") + `,
	o.opcfamily, ` + objectNameColumns("opf", "f") + `,
	o.opcintype, ` + typeName("it") + `, o.opcdefault,
	o.opckeytype, COALESCE(` + typeName("kt") + `, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_opclass o
JOIN pg_catalog.pg_namespace n ON n.oid = o.opcnamespace
JOIN pg_catalog.pg_am am ON am.oid = o.opcmethod
` + objectNameJoin("pg_catalog.pg_opfamily", "opf", "o.opcfamily", "f") + `
` + typeJoins("JOIN", "o.opcintype", "it") + `
` + typeJoins("LEFT JOIN", "o.opckeytype", "kt") + `
` + originJoin(catalogOpClass, "o.oid") + `
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = o.oid
	AND ds.classoid = 'pg_catalog.pg_opclass'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true`

// operatorClassRow is a class without its members, and its family's OID.
type operatorClassRow struct {
	class  *OperatorClass
	family OID
}

// scanOperatorClass builds an operatorClassRow of d from one
// operatorClassSelect row.
func scanOperatorClass(d *Database, scan func(...any) error) (operatorClassRow, error) {
	c := &OperatorClass{db: d}
	r := operatorClassRow{class: c}
	dest := []any{&c.OID, &c.Schema, &c.Name, &c.Method, &c.Owner}
	dest = append(dest, scanOrigin(&c.Origin)...)
	dest = append(dest, &r.family, &c.Family.Schema, &c.Family.Name, &c.InputType, &c.Input, &c.Default,
		&c.StorageType, &c.Storage, &c.Comment)
	err := scan(dest...)
	return r, err
}

// fillClasses reads the members the classes own.
func (d *Database) fillClasses(ctx context.Context, rows ...operatorClassRow) error {
	byFamily := map[OID][]operatorClassRow{}
	var families []OID
	for _, r := range rows {
		if byFamily[r.family] == nil {
			families = append(families, r.family)
		}
		byFamily[r.family] = append(byFamily[r.family], r)
	}
	ops, fns, err := d.familyMembers(ctx, families)
	if err != nil {
		return err
	}
	for _, m := range ops {
		for _, r := range byFamily[m.family] {
			if m.ownedBy(r.class, r.family, m.LeftType, m.RightType) {
				r.class.Operators = append(r.class.Operators, m.FamilyOperator)
			}
		}
	}
	for _, m := range fns {
		for _, r := range byFamily[m.family] {
			if m.ownedBy(r.class, r.family, m.LeftType, m.RightType) {
				r.class.Functions = append(r.class.Functions, m.FamilyFunction)
			}
		}
	}
	return nil
}

// operatorClassFilterColumns are an operator class listing's ObjectFilter
// columns.
var operatorClassFilterColumns = filterColumns{
	name:      "o.opcname",
	schema:    "n.nspname",
	system:    systemSchema("n.nspname"),
	extension: isExtensionMember(catalogOpClass, "o.oid"),
}

// OperatorClasses lists the database's operator classes by schema, name, then
// access method, with the members each owns, narrowed by f as
// OperatorFamilies. They are read through the database's own pool.
func (d *Database) OperatorClasses(ctx context.Context, f ObjectFilter) ([]*OperatorClass, error) {
	where, args, err := f.clause(operatorClassFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	rows, err := scanRows(ctx, q, fmt.Sprintf("list operator classes of database %q", d.Name), func(scan func(...any) error) (operatorClassRow, error) {
		return scanOperatorClass(d, scan)
	}, operatorClassSelect+where+`
ORDER BY n.nspname, o.opcname, am.amname`, args...)
	if err != nil {
		return nil, err
	}
	if err := d.fillClasses(ctx, rows...); err != nil {
		return nil, err
	}
	var out []*OperatorClass
	for _, r := range rows {
		out = append(out, r.class)
	}
	return out, nil
}

// OperatorClassByName reads the operator class schema.name of the access
// method method — the catalog's unique key — with the members it owns. schema
// is required (ErrSchemaRequired); none is ErrNotFound. Use OperatorClassRef
// instead when only a handle is needed.
func (d *Database) OperatorClassByName(ctx context.Context, schema, name, method string) (*OperatorClass, error) {
	what := pgsql.QualifiedName(schema, name) + " USING " + pgsql.QuoteIdent(method)
	if schema == "" {
		return nil, fmt.Errorf("pgmo: read operator class %q: %w", name, ErrSchemaRequired)
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	r, err := readByName(ctx, q, d, scanOperatorClass, operatorClassSelect+`
	AND n.nspname = $1::pg_catalog.text AND o.opcname = $2::pg_catalog.text AND am.amname = $3::pg_catalog.text`,
		[]any{schema, name, method},
		notFoundf("pgmo: operator class %s not found in database %q", what, d.Name),
		fmt.Sprintf("read operator class %s of database %q", what, d.Name))
	if err != nil {
		return nil, err
	}
	if err := d.fillClasses(ctx, r); err != nil {
		return nil, err
	}
	return r.class, nil
}

// OperatorClassRef returns a handle for the operator class schema.name of the
// access method method without reading the catalog: Schema, Name and Method are
// set and every other field is zero, the OID included. It is not
// interchangeable with OperatorClassByName.
func (d *Database) OperatorClassRef(schema, name, method string) *OperatorClass {
	return &OperatorClass{db: d, Schema: schema, Name: name, Method: method}
}
