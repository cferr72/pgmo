package pgmo

import (
	"context"
	"math"
	"slices"
	"strconv"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripting columns: a table's, a foreign table's and a materialized view's
// ============================================================
//
// A column a parent has too is created with the parent's default, generation
// expression, NOT NULL, storage and compression (CREATE TABLE … INHERITS and
// PARTITION OF copy them), so those are written where they differ from Column.Inherited's, not
// from the type's.

// columnElements are the columns as the CREATE of the relation named table
// writes them: each of its own in full; of one whose columns are given, a
// partition (its parent's) or a typed table (its type's), those with a
// default, a generation expression (16+) or a NOT NULL of their own; and from
// 18 the NOT NULL of its own of a column an inheritance child only inherits,
// which the server refuses to add beside the parent's afterwards. num is the
// server's version; seqName is an identity sequence's name as the script writes
// it (identitySequenceName).
func columnElements(columns []*Column, constraints []*Constraint, table string, given bool, num int,
	seqName func(*IdentitySequence) ObjectName) ([]string, error) {
	var elems []string
	for _, c := range columns {
		nn := columnNotNull(c, constraints, table)
		switch {
		case given:
			def := ""
			if nn.write {
				def = notNullClause(nn.name, nn.noInherit)
			}
			if ownDefault(c) {
				def += " DEFAULT " + c.Default
			}
			if ownGeneration(c) {
				def += generationClause(c.Generated, c.GenerationExpression)
			}
			if def != "" {
				elems = append(elems, pgsql.QuoteIdent(c.Name)+def)
			}
		case c.IsLocal:
			def, err := columnDefinition(c, nn, table, num, seqName)
			if err != nil {
				return nil, err
			}
			elems = append(elems, def)
		case nn.write && atLeast(num, PostgreSQL18):
			elem := "NOT NULL " + pgsql.QuoteIdent(c.Name)
			if nn.name != "" {
				elem = "CONSTRAINT " + pgsql.QuoteIdent(nn.name) + " " + elem
			}
			if nn.noInherit {
				elem += " NO INHERIT"
			}
			elems = append(elems, elem)
		}
	}
	return elems, nil
}

// columnDefinition is a column as the CREATE TABLE of table writes it,
// through the write path's ColumnSpec.
func columnDefinition(c *Column, nn notNull, table string, num int, seqName func(*IdentitySequence) ObjectName) (string, error) {
	spec := ColumnSpec{Name: c.Name, Type: c.Type, Collation: c.Collation,
		NotNull: nn.write, NotNullName: nn.name, NotNullNoInherit: nn.noInherit,
		Default: c.Default, Identity: c.Identity, Generated: c.Generated, GenerationExpression: c.GenerationExpression}
	if before(num, PostgreSQL16) && c.Inherited != nil && c.Inherited.GenerationExpression != "" {
		spec.Generated, spec.GenerationExpression = GeneratedNone, "" // it takes its parent's; restating it is refused
	}
	if q := c.IdentitySequence; q != nil {
		spec.IdentityOptions = identityOptions(q)
		if q.Name != defaultIdentityName(table, c.Name) {
			spec.IdentitySequenceName = seqName(q)
		}
	}
	if len(c.FDWOptions) > 0 {
		spec.Type += " OPTIONS " + genericOptions(c.FDWOptions)
	}
	return spec.definition(num)
}

// identityOptions are q's options that are not what GENERATED … AS IDENTITY
// gives a column of its type.
func identityOptions(q *IdentitySequence) SequenceOptions {
	var o SequenceOptions
	lowest, highest := int64(math.MinInt64), int64(math.MaxInt64)
	switch q.DataType {
	case "smallint":
		lowest, highest = math.MinInt16, math.MaxInt16
	case "integer":
		lowest, highest = math.MinInt32, math.MaxInt32
	}
	first, minimum, maximum := q.MinValue, int64(1), highest
	if q.Increment < 0 {
		first, minimum, maximum = q.MaxValue, lowest, -1
	}
	set := func(field **int64, v, def int64) {
		if v != def {
			*field = &v
		}
	}
	set(&o.Increment, q.Increment, 1)
	set(&o.MinValue, q.MinValue, minimum)
	set(&o.MaxValue, q.MaxValue, maximum)
	set(&o.Start, q.Start, first)
	set(&o.Cache, q.Cache, 1)
	if q.Cycle {
		o.Cycle = &q.Cycle
	}
	return o
}

// defaultIdentityName is the name the server gives the sequence of table's
// identity column when none is asked for and the name is free:
// table_column_seq, the longer of the two names cut until it fits 63 bytes
// (makeObjectName). It is "" where that is not certain — names to cut that
// are not ASCII, which the server cuts by the database's encoding.
func defaultIdentityName(table, column string) string {
	return defaultObjectName(table, column, "seq")
}

// defaultObjectName is table_column_label, or table_label for no column, cut as
// defaultIdentityName says.
func defaultObjectName(table, column, label string) string {
	room := 63 - len("_") - len(label)
	if column != "" {
		room -= len("_")
	}
	if len(table)+len(column) > room {
		for _, s := range []string{table, column} {
			for i := range len(s) {
				if s[i] >= 0x80 {
					return ""
				}
			}
		}
	}
	t, c := len(table), len(column)
	for t+c > room {
		if t > c {
			t--
		} else {
			c--
		}
	}
	if column == "" {
		return table[:t] + "_" + label
	}
	return table[:t] + "_" + column[:c] + "_" + label
}

// identitySequenceName gives an identity sequence's name as the script
// writes it: bare for a temporary table's, created in the session's own
// schema.
func (o ScriptOptions) identitySequenceName(temporary bool) func(*IdentitySequence) ObjectName {
	return func(q *IdentitySequence) ObjectName {
		if temporary || !o.SchemaQualify {
			return ObjectName{Name: q.Name}
		}
		return q.ObjectName
	}
}

// identityStatements restate the comments and the privileges of the identity
// sequences columnElements and inheritedColumnStatements create, and before the
// comments a persistence that is not the table's, table. The owner is the
// table's (ALTER TABLE … OWNER TO takes the sequence along), so it is not
// written.
func (sc *Scripter) identityStatements(columns []*Column, table Persistence, owner string,
	seqName func(*IdentitySequence) ObjectName) (comments, privileges []string) {
	for _, c := range columns {
		q := c.IdentitySequence
		if q == nil {
			continue
		}
		on := "SEQUENCE " + seqName(q).QualifiedName()
		switch {
		case q.Persistence == table:
		case q.Persistence == PersistencePermanent:
			comments = append(comments, "ALTER "+on+" SET LOGGED")
		case q.Persistence == PersistenceUnlogged:
			comments = append(comments, "ALTER "+on+" SET UNLOGGED")
		}
		comments = append(comments, sc.opts.comment(on, q.Comment))
		privileges = append(privileges, sc.privileges(on, SecurableSequence, owner, q.Privileges, q.PrivilegesDefault)...)
	}
	return comments, privileges
}

// notNull is how a script writes a column's NOT NULL: name is "" for the
// server's own choice, where that is the name it has.
type notNull struct {
	write     bool
	name      string
	noInherit bool
}

// columnNotNull is the NOT NULL of the column c of the relation named table.
// Nothing is written for one it inherits, unless it has a name of its own or is
// validated where the parent's is not (18+), nor for one not validated, which ADD
// CONSTRAINT writes (separateConstraint). constraints hold it from 18; before,
// the column's flag is all there is.
func columnNotNull(c *Column, constraints []*Constraint, table string) notNull {
	if !c.NotNull {
		return notNull{}
	}
	for _, k := range constraints {
		if k.Kind != ConstraintNotNull || len(k.Columns) != 1 || k.Columns[0] != c.Name {
			continue
		}
		if !k.Validated || !k.IsLocal && !differsFromInherited(c, k) {
			return notNull{}
		}
		nn := notNull{write: true, name: k.Name, noInherit: k.NoInherit}
		if !k.nameTaken && defaultNotNullName(table, k) {
			nn.name = ""
		}
		return nn
	}
	return notNull{write: c.Inherited == nil || !c.Inherited.NotNull}
}

// defaultNotNullName reports that the NOT NULL constraint k of the relation
// named table has the name the server gives it where that is free. A name the
// server had to cut is not told, and so written.
func defaultNotNullName(table string, k *Constraint) bool {
	return k.Kind == ConstraintNotNull && len(k.Columns) == 1 && k.Name == table+"_"+k.Columns[0]+"_not_null"
}

// takenNamesQuery reads which of the constraints $1 have the name of another
// constraint of their schema. Not of one that is inherited: it is made with or
// after its parent's, whose name it has.
const takenNamesQuery = `SELECT co.oid
FROM pg_catalog.pg_constraint co
WHERE co.oid = ANY($1::pg_catalog.oid[])
	AND EXISTS (SELECT FROM pg_catalog.pg_constraint o
		WHERE o.conname = co.conname AND o.connamespace = co.connamespace AND o.oid <> co.oid AND o.coninhcount = 0)`

// markTakenNames sets nameTaken on the NOT NULL constraints of the relation
// named table that have their default name and share it with another table's:
// CREATE TABLE … (LIKE …) copies the names (18+), and a CREATE that leaves the
// name to the server then gets another, with a number. shown is the relation
// in an error.
func (sc *Scripter) markTakenNames(ctx context.Context, shown, table string, constraints []*Constraint) error {
	var oids []uint32
	for _, k := range constraints {
		if defaultNotNullName(table, k) {
			oids = append(oids, uint32(k.OID))
		}
	}
	if len(oids) == 0 {
		return nil
	}
	q, err := sc.db.server.onDatabase(ctx, sc.db.Name)
	if err != nil {
		return err
	}
	taken, err := scanRows(ctx, q, "read the constraint names taken beside table "+shown, func(scan func(...any) error) (OID, error) {
		var o OID
		err := scan(&o)
		return o, err
	}, takenNamesQuery, oids)
	if err != nil {
		return err
	}
	for _, k := range constraints {
		k.nameTaken = slices.Contains(taken, k.OID)
	}
	return nil
}

// differsFromInherited reports that the NOT NULL constraint k, which the column
// c inherits, is not the one its creation would give it.
func differsFromInherited(c *Column, k *Constraint) bool {
	par := c.Inherited
	return par != nil && par.NotNullName != "" && (par.NotNullName != k.Name || par.NotNullUnvalidated)
}

// ownDefault reports a default that is not the parent's column's.
func ownDefault(c *Column) bool {
	return c.Default != "" && (c.Inherited == nil || c.Default != c.Inherited.Default)
}

// ownGeneration reports a generation expression that is not the parent's
// column's.
func ownGeneration(c *Column) bool {
	return c.Generated != GeneratedNone && (c.Inherited == nil || c.GenerationExpression != c.Inherited.GenerationExpression)
}

// inheritedColumnStatements restate, after the CREATE, what a column has or
// lacks beyond its parent's and the CREATE could not say: a default the
// parent alone has, dropped; the foreign column options and identity (a
// partition's before 17, which gave it its parent's) of a column not written in
// full; and the default, generation expression (17+) and, before 18, NOT NULL of
// an inheritance child's column it does not define itself (a partition's, and
// the NOT NULL from 18, are in its CREATE: columnElements). alter is the ALTER statement's start, up to the
// name; num and seqName as columnElements takes them.
func inheritedColumnStatements(alter string, columns []*Column, constraints []*Constraint, table string, partition bool, num int,
	seqName func(*IdentitySequence) ObjectName) []string {
	var stmts []string
	for _, c := range columns {
		if c.Inherited == nil {
			continue
		}
		col := pgsql.QuoteIdent(c.Name)
		if c.Default == "" && c.Inherited.Default != "" && (c.Identity == IdentityNone || c.IdentitySequence != nil) && c.Generated == GeneratedNone {
			stmts = append(stmts, alter+" ALTER COLUMN "+col+" DROP DEFAULT")
		}
		if c.IsLocal && !partition {
			continue
		}
		if len(c.FDWOptions) > 0 {
			stmts = append(stmts, alter+" ALTER COLUMN "+col+" OPTIONS "+genericOptions(c.FDWOptions))
		}
		if partition {
			stmts = append(stmts, addIdentity(alter, c, table, seqName)...)
			continue
		}
		if ownDefault(c) {
			stmts = append(stmts, alter+" ALTER COLUMN "+col+" SET DEFAULT "+c.Default)
		}
		if ownGeneration(c) {
			stmts = append(stmts, alter+" ALTER COLUMN "+col+" SET EXPRESSION AS ("+c.GenerationExpression+")")
		}
		if before(num, PostgreSQL18) && columnNotNull(c, constraints, table).write {
			stmts = append(stmts, alter+" ALTER COLUMN "+col+" SET NOT NULL")
		}
		stmts = append(stmts, addIdentity(alter, c, table, seqName)...) // needs the NOT NULL
	}
	return stmts
}

// addIdentity makes the column c of the relation named table an identity
// column over its own sequence, if it has one.
func addIdentity(alter string, c *Column, table string, seqName func(*IdentitySequence) ObjectName) []string {
	q := c.IdentitySequence
	if q == nil {
		return nil
	}
	var name ObjectName
	if q.Name != defaultIdentityName(table, c.Name) {
		name = seqName(q)
	}
	clause, _ := identityClause(c.Identity, name, identityOptions(q)) // refuses only what identityOptions never sets
	return []string{alter + " ALTER COLUMN " + pgsql.QuoteIdent(c.Name) + " ADD" + clause}
}

// columnSettings are the ALTER COLUMN statements restating each column's
// statistics target, storage, compression and options where they are not
// what its creation gives it. alter is the ALTER statement's start, up to
// the name; foreign says it is a foreign table's, which takes no COMPRESSION.
func columnSettings(alter string, columns []*Column, foreign bool) []string {
	var stmts []string
	for _, c := range columns {
		set := func(what string) {
			stmts = append(stmts, alter+" ALTER COLUMN "+pgsql.QuoteIdent(c.Name)+" SET "+what)
		}
		if c.StatisticsTarget >= 0 {
			set("STATISTICS " + strconv.Itoa(c.StatisticsTarget))
		}
		storage, compression := c.DefaultStorage, CompressionDefault
		if c.Inherited != nil {
			storage, compression = c.Inherited.Storage, c.Inherited.Compression
		}
		if c.Storage != storage {
			set("STORAGE " + c.Storage.String())
		}
		if c.Compression != compression && !foreign {
			set("COMPRESSION " + c.Compression.String())
		}
		if opts := columnOptions(c.Options); opts != "" {
			set(opts)
		}
	}
	return stmts
}

// columnOptions is SET (…)'s list of the options PostgreSQL defines for a
// column, "" for none. A patched server can store others of its own (the lab's
// pg_attver), which mean nothing on the server the script runs on.
func columnOptions(options []ParameterSetting) string {
	var own []ParameterSetting
	for _, p := range options {
		if p.Name == "n_distinct" || p.Name == "n_distinct_inherited" {
			own = append(own, p)
		}
	}
	s, _ := storageParameters(own) // refuses only a malformed name: none here
	return s
}
