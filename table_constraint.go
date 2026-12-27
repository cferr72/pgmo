package pgmo

import (
	"context"
	"fmt"
	"slices"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Constraints
// ============================================================
//
// table_constraint.go reads a table's constraints (P4.4) from
// pg_constraint: primary keys, unique, foreign key, check and exclusion
// constraints and, from 18, NOT NULL ones — 18 records each NOT NULL column
// as a named constraint of its own (contype 'n'); before 18 it is
// Column.NotNull alone. A constraint trigger (contype 't') is a trigger, and
// is read with Table.Triggers.

// ConstraintKind is pg_constraint.contype.
type ConstraintKind string

const (
	ConstraintPrimaryKey ConstraintKind = "p"
	ConstraintUnique     ConstraintKind = "u"
	ConstraintForeignKey ConstraintKind = "f"
	ConstraintCheck      ConstraintKind = "c"
	ConstraintExclusion  ConstraintKind = "x"
	ConstraintNotNull    ConstraintKind = "n" // a table's from 18, a domain's from 17
)

// String names the kind as a constraint definition spells it: PRIMARY KEY,
// UNIQUE, FOREIGN KEY, CHECK, EXCLUDE, NOT NULL; an unknown code reads
// ConstraintKind("x").
func (k ConstraintKind) String() string {
	switch k {
	case ConstraintPrimaryKey:
		return "PRIMARY KEY"
	case ConstraintUnique:
		return "UNIQUE"
	case ConstraintForeignKey:
		return "FOREIGN KEY"
	case ConstraintCheck:
		return "CHECK"
	case ConstraintExclusion:
		return "EXCLUDE"
	case ConstraintNotNull:
		return "NOT NULL"
	}
	return fmt.Sprintf("ConstraintKind(%q)", string(k))
}

// ForeignKeyAction is pg_constraint.confupdtype/confdeltype: what a foreign
// key does when the referenced row is updated or deleted.
type ForeignKeyAction string

const (
	ForeignKeyNoAction   ForeignKeyAction = "a"
	ForeignKeyRestrict   ForeignKeyAction = "r"
	ForeignKeyCascade    ForeignKeyAction = "c"
	ForeignKeySetNull    ForeignKeyAction = "n"
	ForeignKeySetDefault ForeignKeyAction = "d"
)

// String names the action as ON UPDATE/ON DELETE spells it: NO ACTION,
// RESTRICT, CASCADE, SET NULL, SET DEFAULT; an unknown code reads
// ForeignKeyAction("x").
func (a ForeignKeyAction) String() string {
	switch a {
	case ForeignKeyNoAction:
		return "NO ACTION"
	case ForeignKeyRestrict:
		return "RESTRICT"
	case ForeignKeyCascade:
		return "CASCADE"
	case ForeignKeySetNull:
		return "SET NULL"
	case ForeignKeySetDefault:
		return "SET DEFAULT"
	}
	return fmt.Sprintf("ForeignKeyAction(%q)", string(a))
}

// ForeignKeyMatch is pg_constraint.confmatchtype: how a multi-column
// foreign key treats a NULL in some of its columns.
type ForeignKeyMatch string

const (
	ForeignKeyMatchSimple  ForeignKeyMatch = "s"
	ForeignKeyMatchFull    ForeignKeyMatch = "f"
	ForeignKeyMatchPartial ForeignKeyMatch = "p" // accepted by the catalog, not implemented by the server
)

// String names the match type as MATCH spells it: SIMPLE, FULL, PARTIAL; an
// unknown code reads ForeignKeyMatch("x").
func (m ForeignKeyMatch) String() string {
	switch m {
	case ForeignKeyMatchSimple:
		return "SIMPLE"
	case ForeignKeyMatchFull:
		return "FULL"
	case ForeignKeyMatchPartial:
		return "PARTIAL"
	}
	return fmt.Sprintf("ForeignKeyMatch(%q)", string(m))
}

// Constraint is one constraint of a table.
type Constraint struct {
	OID  OID
	Name string
	Kind ConstraintKind

	// Table is the table the constraint is on: the one read, or the
	// referencing table on Table.ReferencingForeignKeys.
	Table ObjectName

	// Definition is the constraint as pg_get_constraintdef renders it, what
	// follows ADD CONSTRAINT name: "PRIMARY KEY (id)", "FOREIGN KEY (pid)
	// REFERENCES app.parent(id) ON DELETE CASCADE", "CHECK ((x > 0)) NOT
	// VALID".
	Definition string

	// Columns are the constrained columns (conkey) in the constraint's
	// order: a key's columns, those a check references, a NOT NULL's one.
	// nil for a check on no column.
	Columns []string

	// Deferrable and InitiallyDeferred: DEFERRABLE, INITIALLY DEFERRED.
	Deferrable        bool
	InitiallyDeferred bool

	// Validated is false for a constraint added NOT VALID and not yet
	// validated: the server enforces it on new rows only.
	Validated bool

	// Enforced is false for a constraint declared NOT ENFORCED (18+, check
	// and foreign key constraints); true on every constraint before 18.
	Enforced bool

	// IsLocal reports a constraint defined on the table itself;
	// InheritCount the number of parents it is inherited from (a
	// partition's copy of its parent's check or NOT NULL constraint). A
	// partition's copies of its parent's keys are not inherited, but
	// attached (pg_constraint.conparentid): they are local.
	IsLocal      bool
	InheritCount int

	// NoInherit is NO INHERIT: children do not get the constraint.
	NoInherit bool

	// Index is the index enforcing a primary key, unique or exclusion
	// constraint, in the table's schema; empty for other kinds.
	Index string

	// ReferencedTable and ReferencedColumns are a foreign key's referenced
	// table and its columns, in the key's order; zero for other kinds.
	ReferencedTable   ObjectName
	ReferencedColumns []string

	// OnUpdate, OnDelete and Match are a foreign key's actions and match
	// type; empty for other kinds.
	OnUpdate ForeignKeyAction
	OnDelete ForeignKeyAction
	Match    ForeignKeyMatch

	// Comment is COMMENT ON CONSTRAINT's text, empty for none.
	Comment string

	// nameTaken is set by the Scripter alone (markTakenNames).
	nameTaken bool
}

// constraintColumns is the names of the attnums in the int2[] expression
// keys, columns of the relation rel, in the array's order.
func constraintColumns(keys, rel string) string {
	return `ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(` + keys + `) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = ` + rel + ` AND a.attnum = k.num ORDER BY k.n)`
}

// constraintsQuery reads the constraints of the table $1 but its
// constraint triggers, by name, for a server at num. A key to a partitioned
// table has a copy on the same table for each partition of the one it
// references (conparentid), which the server keeps for itself and refuses to
// drop: it is left out. A partition's copy of its parent's key, whose parent
// is on another table, is kept.
func constraintsQuery(num int) string {
	return constraintSelect(num) + `
WHERE co.conrelid = $1 AND co.contype <> 't'
	AND NOT EXISTS (SELECT FROM pg_catalog.pg_constraint pco WHERE pco.oid = co.conparentid AND pco.conrelid = co.conrelid)
ORDER BY co.conname`
}

// referencingForeignKeysQuery reads the foreign keys referencing any table of
// $1, by the table they are on, then name. A key on a partitioned table has a
// copy on each partition of that table (conparentid), which says nothing its
// parent does not and is left out; a key's copy for each partition of the
// table it references is what acts for that partition, and is kept.
func referencingForeignKeysQuery(num int) string {
	return constraintSelect(num) + `
LEFT JOIN pg_catalog.pg_constraint pco ON pco.oid = co.conparentid
WHERE co.contype = 'f' AND co.confrelid = ANY($1::pg_catalog.oid[])
	AND (pco.oid IS NULL OR pco.confrelid <> co.confrelid)
ORDER BY tn.nspname, tc.relname, co.conname`
}

// constraintSelect is the constraint reads' select list and joins, which
// scanConstraint scans, for a server at num: conenforced is 18+, and every
// constraint before is enforced.
func constraintSelect(num int) string {
	return `SELECT co.oid, co.conname::pg_catalog.text, co.contype::pg_catalog.text,
	tn.nspname::pg_catalog.text, tc.relname::pg_catalog.text,
	pg_catalog.pg_get_constraintdef(co.oid),
	` + constraintColumns("co.conkey", "co.conrelid") + `,
	co.condeferrable, co.condeferred, co.convalidated,
	` + colSince(num, PostgreSQL18, "co.conenforced", "true") + `,
	co.conislocal, co.coninhcount::integer, co.connoinherit,
	COALESCE(ic.relname::pg_catalog.text, ''),
	COALESCE(fn.nspname::pg_catalog.text, ''), COALESCE(fc.relname::pg_catalog.text, ''),
	` + constraintColumns("co.confkey", "co.confrelid") + `,
	CASE WHEN co.contype = 'f' THEN co.confupdtype::pg_catalog.text ELSE '' END,
	CASE WHEN co.contype = 'f' THEN co.confdeltype::pg_catalog.text ELSE '' END,
	CASE WHEN co.contype = 'f' THEN co.confmatchtype::pg_catalog.text ELSE '' END,
	COALESCE(pg_catalog.obj_description(co.oid, 'pg_constraint'), '')
FROM pg_catalog.pg_constraint co
JOIN pg_catalog.pg_class tc ON tc.oid = co.conrelid
JOIN pg_catalog.pg_namespace tn ON tn.oid = tc.relnamespace
LEFT JOIN pg_catalog.pg_class ic ON ic.oid = co.conindid AND co.contype IN ('p', 'u', 'x')
LEFT JOIN pg_catalog.pg_class fc ON fc.oid = co.confrelid
LEFT JOIN pg_catalog.pg_namespace fn ON fn.oid = fc.relnamespace`
}

// scanConstraint builds a *Constraint from one constraintSelect row.
func scanConstraint(scan func(...any) error) (*Constraint, error) {
	c := &Constraint{}
	var kind, onUpdate, onDelete, match string
	if err := scan(&c.OID, &c.Name, &kind, &c.Table.Schema, &c.Table.Name, &c.Definition, &c.Columns,
		&c.Deferrable, &c.InitiallyDeferred, &c.Validated, &c.Enforced,
		&c.IsLocal, &c.InheritCount, &c.NoInherit, &c.Index,
		&c.ReferencedTable.Schema, &c.ReferencedTable.Name, &c.ReferencedColumns,
		&onUpdate, &onDelete, &match, &c.Comment); err != nil {
		return nil, err
	}
	c.Kind = ConstraintKind(kind)
	c.OnUpdate, c.OnDelete, c.Match = ForeignKeyAction(onUpdate), ForeignKeyAction(onDelete), ForeignKeyMatch(match)
	if len(c.Columns) == 0 {
		c.Columns = nil
	}
	if len(c.ReferencedColumns) == 0 {
		c.ReferencedColumns = nil
	}
	return c, nil
}

// Constraints reads the table's constraints by name: keys, checks,
// exclusions and, from 18, NOT NULL constraints. A foreign key to a
// partitioned table is one constraint, without the server's copies for that
// table's partitions. Constraint triggers are on Table.Triggers. A TableRef
// is refused (ErrHandleNotLoaded).
func (t *Table) Constraints(ctx context.Context) ([]*Constraint, error) {
	if err := t.requireLoaded("list constraints of table"); err != nil {
		return nil, err
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, "list constraints of table "+t.QualifiedName(), scanConstraint,
		constraintsQuery(int(t.db.server.version)), t.OID)
}

// ReferencingForeignKeys reads the foreign keys that reference the table —
// the keys on other tables, and a self-reference — by the table they are on
// (Constraint.Table), then name. A key on a partitioned table is listed once,
// not again for each of its partitions. A partition's keys include the copy
// of each key on its parent, as a write to the partition fires its action.
//
// OnDelete and OnUpdate say what a DELETE or an UPDATE of this table does to
// Table's rows: CASCADE, SET NULL and SET DEFAULT change them, and the
// statement's command tag counts none of it. A key not Enforced does nothing.
// A TableRef is refused (ErrHandleNotLoaded).
func (t *Table) ReferencingForeignKeys(ctx context.Context) ([]*Constraint, error) {
	if err := t.requireLoaded("list foreign keys referencing table"); err != nil {
		return nil, err
	}
	return referencingForeignKeys(ctx, t.db, []OID{t.OID}, "list foreign keys referencing table "+t.QualifiedName())
}

// ForeignKeysReferencing is Table.ReferencingForeignKeys for several tables
// of the database in one read — a partitioned table and its
// Table.Descendants: the keys referencing any of tables, each naming the one
// it references (ReferencedTable). No tables read nothing.
func (d *Database) ForeignKeysReferencing(ctx context.Context, tables []OID) ([]*Constraint, error) {
	if len(tables) == 0 {
		return nil, nil
	}
	return referencingForeignKeys(ctx, d, tables, fmt.Sprintf("list foreign keys referencing tables of database %q", d.Name))
}

// referencingForeignKeys is the read behind both, wrapped as what.
func referencingForeignKeys(ctx context.Context, d *Database, tables []OID, what string) ([]*Constraint, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	arg := make([]uint32, len(tables))
	for i, o := range tables {
		arg[i] = uint32(o)
	}
	return scanRows(ctx, q, what, scanConstraint, referencingForeignKeysQuery(int(d.server.version)), arg)
}

// constraintCopyCommentsQuery reads the constraints with a comment that tables
// below $1, at any depth, take from a parent, of the kind $2 and the name $3:
// those a constraint of $1 leaves there when it is made again, under its name.
// Not a foreign key with another like it on its table, which may be the
// partition's own: a CREATE alone finds that one, and the server takes it for
// the copy, whatever its name, and makes none. It goes from the commented
// constraints up, not down from $1, which may have thousands of partitions.
const constraintCopyCommentsQuery = `WITH RECURSIVE up(oid, parent) AS (
	SELECT co.oid, i.inhparent
	FROM pg_catalog.pg_constraint co
	JOIN pg_catalog.pg_description ds ON ds.objoid = co.oid
		AND ds.classoid = 'pg_catalog.pg_constraint'::pg_catalog.regclass AND ds.objsubid = 0
	JOIN pg_catalog.pg_inherits i ON i.inhrelid = co.conrelid
	WHERE co.contype::pg_catalog.text = $2 AND co.conname = $3::pg_catalog.text::pg_catalog.name AND NOT co.conislocal
		AND NOT (co.contype = 'f' AND EXISTS (SELECT FROM pg_catalog.pg_constraint o
			WHERE o.conrelid = co.conrelid AND o.oid <> co.oid AND o.contype = 'f'
				AND o.confrelid = co.confrelid AND o.conkey = co.conkey AND o.confkey = co.confkey
				AND o.confupdtype = co.confupdtype AND o.confdeltype = co.confdeltype AND o.confmatchtype = co.confmatchtype
				AND o.condeferrable = co.condeferrable AND o.condeferred = co.condeferred))
	UNION
	SELECT up.oid, i.inhparent
	FROM up JOIN pg_catalog.pg_inherits i ON i.inhrelid = up.parent
	WHERE up.parent <> $1)
SELECT co.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	pg_catalog.obj_description(co.oid, 'pg_constraint')
FROM up
JOIN pg_catalog.pg_constraint co ON co.oid = up.oid
JOIN pg_catalog.pg_class c ON c.oid = co.conrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE up.parent = $1
ORDER BY n.nspname, c.relname`

// constraintCopyComments reads the copies of c, t's, that partitions and
// inheritance children have with a comment of their own; of each, its OID,
// Name, Kind, Table and Comment alone. nil for a primary key, unique or
// exclusion constraint, whose copies constraintCopyIndexes reads.
func (t *Table) constraintCopyComments(ctx context.Context, c *Constraint) ([]*Constraint, error) {
	switch c.Kind {
	case ConstraintCheck, ConstraintNotNull, ConstraintForeignKey:
	default:
		return nil, nil
	}
	if c.NoInherit { // an ordinary table's foreign key too
		return nil, nil
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	what := "list the copies of constraint " + pgsql.QuoteIdent(c.Name) + " on " + t.QualifiedName()
	return scanRows(ctx, q, what, func(scan func(...any) error) (*Constraint, error) {
		x := &Constraint{Name: c.Name, Kind: c.Kind}
		if err := scan(&x.OID, &x.Table.Schema, &x.Table.Name, &x.Comment); err != nil {
			return nil, err
		}
		return x, nil
	}, constraintCopyCommentsQuery, t.OID, string(c.Kind), c.Name)
}

// foreignKeyCopiesQuery reads the copies of the foreign key $1 that partitions,
// at any depth, have under another name than the copy or key each is made with,
// or with a comment and another name than $1's: those that $1 made again does
// not leave as they are. The deepest come first. Not the server's keys for the
// partitions of a referenced table, which are on the table of the key they are
// made with. For a server at num.
func foreignKeyCopiesQuery(num int) string {
	return constraintSelect(num) + `
JOIN (WITH RECURSIVE copies(oid, relid, name, above, top, depth) AS (
		SELECT k.oid, k.conrelid, k.conname, k.conname, k.conname, 0
		FROM pg_catalog.pg_constraint k WHERE k.oid = $1
		UNION ALL
		SELECT k.oid, k.conrelid, k.conname, up.name, up.top, up.depth + 1
		FROM copies up JOIN pg_catalog.pg_constraint k ON k.conparentid = up.oid AND k.conrelid <> up.relid)
	SELECT * FROM copies) x ON x.oid = co.oid
WHERE x.name <> x.above
	OR x.name <> x.top AND pg_catalog.obj_description(co.oid, 'pg_constraint') IS NOT NULL
ORDER BY x.depth DESC, tn.nspname, tc.relname`
}

// foreignKeyCopies reads the copies of c, t's, that need making before it to
// keep their names (addForeignKeyCopies). nil unless c is a partitioned table's
// foreign key.
func (t *Table) foreignKeyCopies(ctx context.Context, c *Constraint) ([]*Constraint, error) {
	if c.Kind != ConstraintForeignKey || t.Kind != RelationPartitionedTable {
		return nil, nil
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, "list the copies of foreign key "+pgsql.QuoteIdent(c.Name)+" on "+t.QualifiedName(), scanConstraint,
		foreignKeyCopiesQuery(int(t.db.server.version)), c.OID)
}

// partitionForeignKeysQuery reads the foreign keys partitions of $1, at any
// depth, have of their own to the table the key $2 references, for a server at
// num.
func partitionForeignKeysQuery(num int) string {
	return constraintSelect(num) + `
WHERE co.contype = 'f' AND co.conparentid = 0 AND co.conrelid <> $1
	AND co.confrelid = (SELECT k.confrelid FROM pg_catalog.pg_constraint k WHERE k.oid = $2)
	AND EXISTS (SELECT FROM pg_catalog.pg_partition_ancestors(co.conrelid) a WHERE a.relid = $1)
ORDER BY tn.nspname, tc.relname, co.conname`
}

// partitionForeignKeys reads the foreign keys like c, t's, that t's partitions
// have of their own beside their copies of it. nil unless c is a partitioned
// table's foreign key. Not one that is enforced when c is not, or the reverse:
// the server refuses c beside it, however deferrable.
func (t *Table) partitionForeignKeys(ctx context.Context, c *Constraint) ([]*Constraint, error) {
	if c.Kind != ConstraintForeignKey || t.Kind != RelationPartitionedTable {
		return nil, nil
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	keys, err := scanRows(ctx, q, "list the foreign keys of partitions of "+t.QualifiedName(), scanConstraint,
		partitionForeignKeysQuery(int(t.db.server.version)), t.OID, c.OID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(keys, func(k *Constraint) bool { return !likeForeignKeys(k, c) || k.Enforced != c.Enforced }), nil
}
