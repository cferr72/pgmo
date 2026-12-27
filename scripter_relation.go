package pgmo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripting relations: tables, views, materialized views, foreign tables,
// and a table's indexes, constraints, triggers and policies (a relation's
// rules and statistics objects are scripter_rule.go's)
// ============================================================

// tableParts is everything a table's script restates, read in one render.
type tableParts struct {
	table       *Table
	columns     []*Column
	constraints []*Constraint
	indexes     []*Index
	triggers    []*Trigger
	policies    []*Policy
	rules       []*Rule
	statistics  []*StatisticsObject
	// attached is what differs in the indexes made with a parent's, by OID.
	attached map[OID]attachedChange
	// keyNamed is notNullTakesKeyName, for a database's script too, whose table
	// items have no indexes.
	keyNamed bool
	// late are the names of the keys PARTITION OF cannot make (lateKeys).
	late []string
	// last are the names of the keys to add after all else that makes an index
	// (lastKeys).
	last []string
	// remade are the names of the keys to add once the indexes made with the
	// parent's are made anew (remadeKeys), or, in a database's script, by items
	// of their own (setKeysApart).
	remade []string
	// first says that the attached indexes are made before ATTACH PARTITION
	// (makeFirst), set by standalone alone.
	first bool
	// keyCopies are the copies of its parent's foreign keys to add before what
	// makes them, for each to keep its name (partitionKeyCopies).
	keyCopies []*Constraint
	// sequences are what its columns own (a serial's), which DROP TABLE drops
	// and a default may call; partitions are every relation DROP TABLE of a
	// partitioned one drops with it. ScriptTable reads both; a database script
	// has the sequences as items of their own.
	sequences  []*Sequence
	partitions []ChildTable
	// publications are the publications naming the table, which DROP TABLE takes
	// it out of; ScriptTable reads them for DROP and CREATE alone.
	publications []*tablePublication
	// subscriptions names those replicating into it, read likewise.
	subscriptions []string
}

func (sc *Scripter) readTable(ctx context.Context, schema, name string) (*tableParts, error) {
	t, err := sc.db.TableByName(ctx, schema, name)
	if err != nil {
		return nil, err
	}
	p := &tableParts{table: t}
	if p.columns, err = t.Columns(ctx); err != nil {
		return nil, err
	}
	if p.constraints, err = t.Constraints(ctx); err != nil {
		return nil, err
	}
	if err := sc.markTakenNames(ctx, t.QualifiedName(), t.Name, p.constraints); err != nil {
		return nil, err
	}
	if p.indexes, err = t.Indexes(ctx); err != nil {
		return nil, err
	}
	if p.attached, err = t.attachedChanges(ctx, p.indexes); err != nil {
		return nil, err
	}
	if p.keyCopies, err = t.partitionKeyCopies(ctx, p.constraints); err != nil {
		return nil, err
	}
	p.setKeys()
	if err := withIndexParameters(p.constraints, p.indexes); err != nil {
		return nil, err
	}
	if p.triggers, err = t.Triggers(ctx); err != nil {
		return nil, err
	}
	if p.policies, err = t.Policies(ctx); err != nil {
		return nil, err
	}
	if p.rules, err = t.Rules(ctx); err != nil {
		return nil, err
	}
	if p.statistics, err = t.StatisticsObjects(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

// setKeys sets which of p's own keys are added after its CREATE, and when: one
// of p.remade is in neither of the others. It needs p.keyCopies, and sets
// p.keyNamed, which they depend on.
func (p *tableParts) setKeys() {
	p.keyNamed = p.notNullTakesKeyName()
	p.remade = p.remadeKeys()
	remade := func(k string) bool { return slices.Contains(p.remade, k) }
	p.late, p.last = slices.DeleteFunc(p.lateKeys(), remade), slices.DeleteFunc(p.lastKeys(), remade)
}

// ScriptTable scripts the table schema.name (ordinary or partitioned, a
// partition included): CREATE TABLE with its columns and its constraints
// but foreign keys, then the foreign keys and any constraint not yet
// validated as ALTER TABLE … ADD CONSTRAINT, column settings, indexes,
// extended statistics objects, row-level security and its policies,
// triggers, rules, owner, comments and privileges. Its partitions and inheritance children are scripted on
// their own: DROP TABLE of a partitioned table drops its partitions, which a
// note names. The sequences its columns own (a serial's) are created before it
// and attached after, as DROP TABLE drops them too. DROP and CREATE puts the
// table back in the publications that name it. A table an extension owns
// is a note saying so.
func (sc *Scripter) ScriptTable(ctx context.Context, schema, name string) (string, error) {
	sc, err := sc.remaking(ctx, schema)
	if err != nil {
		return "", err
	}
	return scriptRestoring(ctx, sc, schema, false, func(ctx context.Context) (*tableParts, error) {
		p, err := sc.readTable(ctx, schema, name)
		if err != nil {
			return nil, err
		}
		if sc.opts.Verb != ScriptDrop {
			if p.sequences, err = sc.db.ownedSequences(ctx, p.table.OID, p.table.QualifiedName()); err != nil {
				return nil, err
			}
		}
		if sc.opts.Verb != ScriptCreate && p.table.Kind == RelationPartitionedTable {
			if p.partitions, err = p.table.Descendants(ctx); err != nil {
				return nil, err
			}
		}
		if sc.opts.Verb == ScriptDropAndCreate {
			if p.publications, err = p.table.publications(ctx); err != nil {
				return nil, err
			}
			p.subscriptions, err = p.table.subscriptions(ctx)
		}
		return p, err
	}, func(p *tableParts) ObjectAddress {
		return restoreAddress("pg_class", p.table.OID, p.table.Origin)
	}, sc.tableScript)
}

// withPartitionsNote puts before a script that drops a partitioned table a note
// naming the partitions its DROP takes along, and that the script makes none of
// them again.
func withPartitionsNote(script string, name string, partitions []ChildTable, verb ScriptVerb) string {
	if len(partitions) == 0 {
		return script
	}
	const most = 10
	var names []string
	for _, p := range partitions[:min(len(partitions), most)] {
		names = append(names, pgsql.QualifiedName(p.Schema, p.Name))
	}
	list := strings.Join(names, ", ")
	if more := len(partitions) - most; more > 0 {
		list += fmt.Sprintf(" and %d more", more)
	}
	var s scriptText
	if verb == ScriptDropAndCreate {
		s.notef("WARNING: DROP TABLE %s drops its partitions and their rows too, and this script does not create them again: %s", name, list)
	} else {
		s.notef("WARNING: DROP TABLE %s drops its partitions and their rows too: %s", name, list)
	}
	return s.String() + "\n" + script
}

func (sc *Scripter) tableScript(p *tableParts) (string, error) {
	o, t := sc.opts, p.table
	name := o.name(t.Schema, t.Name)
	if s, ok := o.member("table "+name, t.Origin); ok {
		return s, nil
	}
	op := "script table " + pgsql.QualifiedName(t.Schema, t.Name)
	script, err := o.script(op, o.drop("TABLE", name), func(s *scriptText) error {
		made, attach := p.made()
		create, err := sc.createTable(made, name)
		if err != nil {
			return wrapScript(op, err)
		}
		for _, q := range p.sequences {
			s.add(sc.sequenceCreate(q, o.sequenceName(t.Schema, q)))
		}
		s.add(create)
		for _, k := range made.late {
			s.add(freeKeyName(name, o.name(t.Schema, k)))
		}
		for _, c := range made.constraints {
			if made.addedKey(c) && !slices.Contains(made.last, c.Name) && !slices.Contains(made.remade, c.Name) {
				s.add(addConstraint(t, name, c))
			}
		}
		if attach {
			s.add(sc.makeFirst(made, name))
			for _, c := range made.keyCopies {
				s.add(addConstraint(t, name, c))
			}
			s.add("ALTER TABLE " + t.Parents[0].QualifiedName() + " ATTACH PARTITION " + name + " " + t.PartitionBound)
			for _, c := range localNotNulls(p.columns, p.constraints) {
				s.add(addConstraint(t, name, c))
			}
			for _, k := range made.last {
				s.add(freeKeyName(name, o.name(t.Schema, k)))
			}
		}
		for _, c := range made.constraints {
			if made.addedKey(c) && slices.Contains(made.last, c.Name) {
				s.add(addConstraint(t, name, c))
			}
		}
		own := *made
		own.table = t
		own.indexes = dropFailedIndexes(s, p.indexes, t.Kind == RelationPartitionedTable,
			func(i *Index) string { return o.name(t.Schema, i.Name) })
		s.add(sc.tableTail(&own, name)...)
		for _, q := range p.sequences {
			s.add(sc.sequenceTail(q, o.sequenceName(t.Schema, q), true)...)
		}
		for _, m := range p.publications {
			s.add(m.restore(name))
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return withPartitionsNote(withSubscriptionsNote(script, name, p.subscriptions), name, p.partitions, o.Verb), nil
}

// wrapScript prefixes a builder's refusal, which has none, with the
// operation.
func wrapScript(op string, err error) error {
	return fmt.Errorf("pgmo: %s: %w", op, err)
}

// addedKey reports a key of p's table that ALTER TABLE adds after the CREATE,
// or, one of p.remade, after the indexes made anew. One that makeFirst adds is
// not among them, nor in the CREATE.
func (p *tableParts) addedKey(c *Constraint) bool {
	if p.keyMadeFirst(c.Name) {
		return false
	}
	return p.repeatsKey(c) || inlineConstraint(c) && (slices.Contains(p.late, c.Name) || slices.Contains(p.last, c.Name) || slices.Contains(p.remade, c.Name))
}

// repeatsKey reports a key of p's table over the columns of another before it.
// CREATE TABLE makes one of two alike and says nothing, so ALTER TABLE adds the
// second.
func (p *tableParts) repeatsKey(c *Constraint) bool {
	key := func(k *Constraint) bool {
		return inlineConstraint(k) && (k.Kind == ConstraintPrimaryKey || k.Kind == ConstraintUnique || k.Kind == ConstraintExclusion)
	}
	if !key(c) {
		return false
	}
	for _, k := range p.constraints {
		if k == c {
			return false
		}
		if key(k) && slices.Equal(k.Columns, c.Columns) {
			return true
		}
	}
	return false
}

// reordered reports a partition whose columns are in another order than its
// parent's. PARTITION OF gives it the parent's, which would change what an
// INSERT without a column list and SELECT * mean, so it is made as a table of
// its own (standalone) and attached.
func (p *tableParts) reordered() bool {
	return p.table.IsPartition && len(p.table.Parents) == 1 && reorderedColumns(p.columns)
}

// keyAttached reports a partition with a key of its own attached to a plain
// index of its parent's. PARTITION OF makes that index a partition's of its own
// before the key, which stays apart; ATTACH PARTITION takes the key's.
func (p *tableParts) keyAttached() bool {
	return p.table.IsPartition && len(p.table.Parents) == 1 && slices.ContainsFunc(p.indexes, func(i *Index) bool {
		return i.Parent.Name != "" && !p.madeWithParent(i)
	})
}

// reorderedColumns is reordered for a partition's columns, a foreign one's too.
func reorderedColumns(columns []*Column) bool {
	last := 0
	for _, c := range columns {
		if c.Inherited == nil {
			return false
		}
		if c.Inherited.Number < last {
			return true
		}
		last = c.Inherited.Number
	}
	return false
}

// madeApart reports a partition made as a table of its own and attached, as
// PARTITION OF cannot make it as it is.
func (p *tableParts) madeApart() bool {
	return p.reordered() || p.keyAttached() || len(p.keyCopies) > 0 ||
		p.table.IsPartition && len(p.table.Parents) == 1 && (p.keyNamed || attachedNotNull(p.columns, p.constraints))
}

// foreignMadeApart is madeApart for a foreign table that is a partition.
func foreignMadeApart(columns []*Column, constraints []*Constraint) bool {
	return reorderedColumns(columns) || attachedNotNull(columns, constraints)
}

// made is p as its CREATE TABLE writes it, and whether ATTACH PARTITION follows.
func (p *tableParts) made() (*tableParts, bool) {
	if p.madeApart() {
		return p.standalone(), true
	}
	return p, false
}

// standalone is p as the table to attach: no parent, and every column and CHECK
// and NOT NULL constraint its own, as ATTACH PARTITION requires them there.
// Not a constraint not validated, which the parent's brings along, nor an
// identity, which is the parent's from 17 (and has no sequence here).
func (p *tableParts) standalone() *tableParts {
	alone := *p
	alone.late = nil // ATTACH PARTITION makes the copies, after all but the last keys
	t := *p.table
	t.IsPartition, t.Parents, t.PartitionBound, t.parentAccessMethod = false, nil, "", ""
	alone.table = &t
	if p.attachedFirst() {
		alone.first = true
		alone.last = slices.DeleteFunc(slices.Clone(p.last), alone.keyMadeFirst)
		alone.remade = slices.DeleteFunc(slices.Clone(p.remade), alone.keyMadeFirst)
	}
	alone.columns, alone.constraints = standaloneParts(p.columns, p.constraints)
	return &alone
}

// standaloneParts is standalone's columns and constraints.
func standaloneParts(columns []*Column, constraints []*Constraint) ([]*Column, []*Constraint) {
	ownColumns := make([]*Column, len(columns))
	for i, c := range columns {
		own := *c
		own.Inherited, own.IsLocal = nil, true
		if own.IdentitySequence == nil {
			own.Identity = IdentityNone
		}
		ownColumns[i] = &own
	}
	ownConstraints := make([]*Constraint, len(constraints))
	for i, c := range constraints {
		own := *c
		if c.Validated && (c.Kind == ConstraintCheck || c.Kind == ConstraintNotNull) {
			own.IsLocal = true
		}
		ownConstraints[i] = &own
	}
	return ownColumns, ownConstraints
}

// createTable is the table's CREATE TABLE statement.
func (sc *Scripter) createTable(p *tableParts, name string) (string, error) {
	o, t := sc.opts, p.table
	partition := t.IsPartition && len(t.Parents) == 1
	typed := t.OfType.Name != ""
	elems, err := columnElements(p.columns, p.constraints, t.Name, partition || typed, int(sc.db.server.version),
		o.identitySequenceName(t.Persistence == PersistenceTemporary))
	if err != nil {
		return "", err
	}
	for _, c := range p.constraints {
		if inlineConstraint(c) && !p.addedKey(c) && !p.keyMadeFirst(c.Name) {
			elems = append(elems, "CONSTRAINT "+pgsql.QuoteIdent(c.Name)+" "+c.Definition)
		}
	}
	var b strings.Builder
	b.WriteString("CREATE ")
	switch t.Persistence {
	case PersistenceUnlogged:
		b.WriteString("UNLOGGED ")
	case PersistenceTemporary:
		b.WriteString("TEMPORARY ")
		name = pgsql.QuoteIdent(t.Name) // a temporary table is created in the session's own schema
	}
	b.WriteString("TABLE")
	b.WriteString(o.ifNotExists())
	b.WriteString(" ")
	b.WriteString(name)
	if partition || typed {
		if partition {
			b.WriteString(" PARTITION OF ")
			b.WriteString(t.Parents[0].QualifiedName())
		} else {
			b.WriteString(" OF ")
			b.WriteString(t.OfType.QualifiedName())
		}
		if len(elems) > 0 {
			b.WriteString(" (\n    ")
			b.WriteString(strings.Join(elems, ",\n    "))
			b.WriteString("\n)")
		}
		if partition {
			b.WriteString("\n")
			b.WriteString(t.PartitionBound)
		}
	} else {
		b.WriteString(" (")
		if len(elems) > 0 {
			b.WriteString("\n    ")
			b.WriteString(strings.Join(elems, ",\n    "))
			b.WriteString("\n")
		}
		b.WriteString(")")
		if len(t.Parents) > 0 {
			parents := make([]string, len(t.Parents))
			for i, par := range t.Parents {
				parents[i] = par.QualifiedName()
			}
			b.WriteString("\nINHERITS (")
			b.WriteString(strings.Join(parents, ", "))
			b.WriteString(")")
		}
	}
	if t.PartitionKey != "" {
		b.WriteString("\nPARTITION BY ")
		b.WriteString(t.PartitionKey)
	}
	inherited := t.parentAccessMethod
	if inherited == "" {
		inherited = defaultAccessMethod
	}
	b.WriteString(usingClause("\n", t.AccessMethod, inherited))
	opts, err := storageParameters(t.Options)
	if err != nil {
		return "", err
	}
	if opts != "" {
		b.WriteString("\nWITH ")
		b.WriteString(opts)
	}
	if t.Tablespace != "" {
		b.WriteString("\nTABLESPACE ")
		b.WriteString(pgsql.QuoteIdent(t.Tablespace))
	}
	return b.String(), nil
}

// defaultAccessMethod is the table access method a script leaves unsaid.
const defaultAccessMethod = "heap"

// usingClause is a CREATE's USING for the table access method am, after sep;
// "" for def, what the relation gets without one, and for none (a partitioned
// table's, before 17 or unset).
func usingClause(sep, am, def string) string {
	if am == "" || am == def {
		return ""
	}
	return sep + "USING " + pgsql.QuoteIdent(am)
}

// inlineConstraint reports a constraint written inside CREATE TABLE: the
// table's own (not inherited), validated, and not a foreign key — those
// follow the CREATE, so a script of several tables can create them all
// first — nor a NOT NULL constraint (18), which the column's NOT NULL
// writes (columnNotNull).
func inlineConstraint(c *Constraint) bool {
	return c.IsLocal && c.Validated && c.Kind != ConstraintForeignKey && c.Kind != ConstraintNotNull
}

// withIndexParameters adds to the definitions of the primary key and unique
// constraints among cs the storage parameters and tablespace of their
// indexes, which pg_get_constraintdef leaves out (an exclusion constraint's
// has the first).
func withIndexParameters(cs []*Constraint, indexes []*Index) error {
	for _, c := range cs {
		if c.Kind != ConstraintPrimaryKey && c.Kind != ConstraintUnique {
			continue
		}
		k := slices.IndexFunc(indexes, func(i *Index) bool { return i.Constraint == c.Name })
		if k < 0 {
			continue
		}
		opts, err := storageParameters(indexes[k].Options)
		if err != nil {
			return err
		}
		params := ""
		if opts != "" {
			params += " WITH " + opts
		}
		if ts := indexes[k].Tablespace; ts != "" {
			params += " USING INDEX TABLESPACE " + pgsql.QuoteIdent(ts)
		}
		// They come before DEFERRABLE, the last the definition can have.
		def, tail := c.Definition, ""
		if c.Deferrable {
			if c.InitiallyDeferred {
				tail = " INITIALLY DEFERRED"
			}
			tail = " DEFERRABLE" + tail
		}
		if head, ok := strings.CutSuffix(def, tail); ok {
			c.Definition = head + params + tail
		}
	}
	return nil
}

// separateConstraint reports a constraint of the table's own that ALTER TABLE
// … ADD CONSTRAINT writes: a foreign key, or any not validated.
func separateConstraint(c *Constraint) bool {
	return c.IsLocal && !inlineConstraint(c) && !(c.Kind == ConstraintNotNull && c.Validated)
}

// alterTable is ALTER TABLE for a statement on the table alone: ONLY for an
// ordinary table, so an inheritance child is not changed with it; a
// partitioned table takes the statements for its partitions too, as
// CREATE TABLE … PARTITION OF would give them.
func alterTable(t *Table, name string) string {
	if t.Kind == RelationPartitionedTable {
		return "ALTER TABLE " + name
	}
	return "ALTER TABLE ONLY " + name
}

// alterConstraint is alterTable for a statement on t's constraint c, t named
// rel in the script. A CHECK or NOT NULL constraint is added and dropped
// without ONLY: PostgreSQL refuses to add with it one an inheritance child must
// take too (42P16), and to drop with it leaves the child's copy behind as the
// child's own.
func alterConstraint(t *Table, rel string, c *Constraint) string {
	if c.Kind == ConstraintCheck || c.Kind == ConstraintNotNull {
		return "ALTER TABLE " + rel
	}
	return alterTable(t, rel)
}

// addConstraint is ALTER TABLE … ADD CONSTRAINT restating c on t, named rel
// in the script.
func addConstraint(t *Table, rel string, c *Constraint) string {
	return alterConstraint(t, rel, c) + " ADD CONSTRAINT " + pgsql.QuoteIdent(c.Name) + " " + c.Definition
}

// dropConstraint is ALTER TABLE … DROP CONSTRAINT for c on t, named rel in the
// script.
func (o ScriptOptions) dropConstraint(t *Table, rel string, c *Constraint) string {
	drop := alterConstraint(t, rel, c) + " DROP CONSTRAINT "
	if o.IfExists {
		drop += "IF EXISTS "
	}
	drop += pgsql.QuoteIdent(c.Name)
	if o.Cascade {
		drop += " CASCADE"
	}
	return drop
}

// tableTail is every statement after the CREATE TABLE.
func (sc *Scripter) tableTail(p *tableParts, name string) []string {
	o, t := sc.opts, p.table
	alter := alterTable(t, name)
	var stmts []string
	for _, c := range p.constraints {
		if separateConstraint(c) {
			stmts = append(stmts, sc.addSeparate(p, name, c)...)
		}
	}
	seqName := o.identitySequenceName(t.Persistence == PersistenceTemporary)
	if t.OfType.Name != "" {
		// Its CREATE cannot make an identity column (0A000); ALTER TABLE can.
		for _, c := range p.columns {
			stmts = append(stmts, addIdentity(alter, c, t.Name, seqName)...)
		}
	}
	stmts = append(stmts, inheritedColumnStatements(alter, p.columns, p.constraints, t.Name, t.IsPartition, int(sc.db.server.version), seqName)...)
	stmts = append(stmts, columnSettings(alter, p.columns, false)...)
	// The catalogs' own default is NOTHING.
	if (t.ReplicaIdentity == ReplicaIdentityFull || t.ReplicaIdentity == ReplicaIdentityNothing) && t.Schema != "pg_catalog" {
		stmts = append(stmts, "ALTER TABLE ONLY "+name+" REPLICA IDENTITY "+t.ReplicaIdentity.String())
	}
	if s := sc.remakeAttached(p, name); s != "" {
		stmts = append(stmts, s)
	}
	var own []*Index
	for _, i := range p.indexes {
		if p.madeWithParent(i) {
			stmts = append(stmts, sc.attachedIndexStatements(p, i, name)...)
		} else {
			own = append(own, i)
		}
	}
	for _, i := range own {
		if c := p.remadeKey(i); c != nil {
			stmts = append(stmts, addConstraint(t, name, c))
		}
	}
	stmts = append(stmts, sc.indexStatements(own, name, t.Kind == RelationPartitionedTable)...)
	for _, i := range own {
		stmts = append(stmts, indexStatistics(i, o.name(t.Schema, i.Name))...)
	}
	stmts = append(stmts, o.relationStatistics(p.statistics, t.Schema)...)
	if t.RowSecurity {
		stmts = append(stmts, "ALTER TABLE "+name+" ENABLE ROW LEVEL SECURITY")
	}
	if t.ForceRowSecurity {
		stmts = append(stmts, "ALTER TABLE "+name+" FORCE ROW LEVEL SECURITY")
	}
	for _, pol := range p.policies {
		stmts = append(stmts, policyCreate(pol, name))
	}
	for _, tr := range p.triggers {
		if tr.Inherited {
			stmts = append(stmts, inheritedTriggerState(tr, name))
			continue
		}
		stmts = append(stmts, sc.triggerStatements(tr, name, false)...)
	}
	for _, r := range p.rules {
		stmts = append(stmts, ruleStatements(r, name, false)...)
	}
	stmts = append(stmts, o.owner("TABLE", name, t.Owner))
	stmts = append(stmts, o.comment("TABLE "+name, t.Comment))
	for _, c := range p.columns {
		stmts = append(stmts, o.comment("COLUMN "+name+"."+pgsql.QuoteIdent(c.Name), c.Comment))
	}
	seqComments, seqPrivileges := sc.identityStatements(p.columns, t.Persistence, t.Owner, seqName)
	stmts = append(stmts, seqComments...)
	for _, c := range p.constraints {
		if c.IsLocal || writtenNotNull(p.columns, c) || inheritedComment(p.columns, c) {
			stmts = append(stmts, o.comment("CONSTRAINT "+pgsql.QuoteIdent(c.Name)+" ON "+name, c.Comment))
		}
	}
	for _, i := range own {
		stmts = append(stmts, o.comment("INDEX "+o.name(t.Schema, i.Name), i.Comment))
	}
	for _, pol := range p.policies {
		stmts = append(stmts, o.comment("POLICY "+pgsql.QuoteIdent(pol.Name)+" ON "+name, pol.Comment))
	}
	for _, tr := range p.triggers {
		stmts = append(stmts, o.comment("TRIGGER "+pgsql.QuoteIdent(tr.Name)+" ON "+name, tr.Comment))
	}
	for _, r := range p.rules {
		stmts = append(stmts, o.comment("RULE "+pgsql.QuoteIdent(r.Name)+" ON "+name, r.Comment))
	}
	stmts = append(stmts, o.relationStatisticsTail(p.statistics, t.Schema)...)
	stmts = append(stmts, sc.privileges("TABLE "+name, SecurableTable, t.Owner, t.Privileges, t.PrivilegesDefault)...)
	if o.IncludePrivileges {
		stmts = append(stmts, columnACLStatements(name, p.columns)...)
	}
	return append(stmts, seqPrivileges...)
}

// ------------------------------------------------------------
// Indexes
// ------------------------------------------------------------

// indexStatements are the CREATE INDEX statements of a relation's indexes
// that no constraint creates, and CLUSTER ON for the clustered one and
// REPLICA IDENTITY USING INDEX for the replica identity, a constraint's (a
// primary key's) included. One made with a partitioned
// table's is attachedIndexStatements' to write. rel is
// the relation's name as the script writes it; partitioned says it is a
// partitioned table, whose indexes the server renders ON ONLY — created on
// the parent alone and invalid until each partition's is attached. The
// script writes them without ONLY: run after the CREATE TABLE, before any
// partition exists, that is the same index, and a partition created later
// gets its own.
func (sc *Scripter) indexStatements(indexes []*Index, rel string, partitioned bool) []string {
	var stmts []string
	for _, i := range indexes {
		if i.Constraint == "" { // the constraint's is created with it
			stmts = append(stmts, sc.indexCreate(i, partitioned))
		}
		stmts = append(stmts, indexMarks(i, rel)...)
	}
	return stmts
}

// indexMarks are CLUSTER ON and REPLICA IDENTITY USING INDEX for the index i of
// rel that is either.
func indexMarks(i *Index, rel string) []string {
	var stmts []string
	if i.Clustered {
		stmts = append(stmts, "ALTER TABLE "+rel+" CLUSTER ON "+pgsql.QuoteIdent(i.Name))
	}
	if i.ReplicaIdentity {
		stmts = append(stmts, "ALTER TABLE ONLY "+rel+" REPLICA IDENTITY USING INDEX "+pgsql.QuoteIdent(i.Name))
	}
	return stmts
}

// failedIndex reports an index a failed CREATE INDEX CONCURRENTLY left, which
// a relation's script leaves out as pg_dump does: nothing uses it. A
// partitioned table's is invalid until every partition has its own.
func failedIndex(i *Index, partitioned bool) bool { return !i.Valid && !partitioned }

// dropFailedIndexes is indexes without the failed ones, each noted in s.
func dropFailedIndexes(s *scriptText, indexes []*Index, partitioned bool, name func(*Index) string) []*Index {
	return slices.DeleteFunc(slices.Clone(indexes), func(i *Index) bool {
		if !failedIndex(i, partitioned) {
			return false
		}
		s.notef("index %s is invalid, left by a CREATE INDEX CONCURRENTLY that failed: not scripted", name(i))
		return true
	})
}

// indexStatistics are the statistics targets of the index's expressions, and
// an exclusion constraint's index's tablespace, which its definition leaves
// out.
// iname is its name as the script writes it.
func indexStatistics(i *Index, iname string) []string {
	var stmts []string
	if i.Exclusion && i.Tablespace != "" {
		// Its place in the constraint's definition is before WHERE: moved here.
		stmts = append(stmts, "ALTER INDEX "+iname+" SET TABLESPACE "+pgsql.QuoteIdent(i.Tablespace))
	}
	return append(stmts, columnStatistics(i, iname)...)
}

// columnStatistics are the statistics targets of the index's expressions.
func columnStatistics(i *Index, iname string) []string {
	var stmts []string
	for _, c := range i.ColumnStatistics {
		stmts = append(stmts, "ALTER INDEX "+iname+" ALTER COLUMN "+strconv.Itoa(c.Column)+" SET STATISTICS "+strconv.Itoa(c.Target))
	}
	return stmts
}

// indexCreate is the index's server-rendered definition with IF NOT EXISTS
// and its tablespace added, and ON ONLY dropped for a partitioned table's.
func (sc *Scripter) indexCreate(i *Index, partitioned bool) string {
	def := i.Definition
	if sc.opts.IfNotExists {
		for _, head := range []string{"CREATE UNIQUE INDEX ", "CREATE INDEX "} {
			if rest, ok := strings.CutPrefix(def, head); ok {
				def = head + "IF NOT EXISTS " + rest
				break
			}
		}
	}
	if partitioned {
		if at := topLevelKeyword(def, "ON ONLY"); at >= 0 {
			def = def[:at] + "ON" + def[at+len("ON ONLY"):]
		}
	}
	if i.Tablespace != "" {
		ts := " TABLESPACE " + pgsql.QuoteIdent(i.Tablespace)
		if at := topLevelKeyword(def, "WHERE"); at >= 0 {
			def = strings.TrimRight(def[:at], " ") + ts + " " + def[at:]
		} else {
			def += ts
		}
	}
	return def
}

// topLevelKeyword is the byte offset of the keyword phrase kw (words
// separated by single spaces, upper case) in sql's code at parenthesis depth
// zero, as a whole word, or -1: never inside a literal, a quoted name, a
// comment or a parenthesised expression.
func topLevelKeyword(sql, kw string) int {
	depth := 0
	for sp := range pgsql.Spans(sql) {
		if sp.Kind != pgsql.SpanCode {
			continue
		}
		code := sql[sp.Start:sp.End]
		for i := 0; i < len(code); i++ {
			switch code[i] {
			case '(':
				depth++
				continue
			case ')':
				depth--
				continue
			}
			if depth != 0 || !strings.HasPrefix(strings.ToUpper(code[i:min(len(code), i+len(kw))]), kw) {
				continue
			}
			before := i == 0 || !isIdentByte(code[i-1])
			after := i+len(kw) >= len(code) || !isIdentByte(code[i+len(kw)])
			if before && after {
				return sp.Start + i
			}
		}
	}
	return -1
}

// isIdentByte reports a byte that continues an unquoted identifier.
func isIdentByte(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 || unicode.IsLetter(rune(c)) || unicode.IsDigit(rune(c))
}

// ScriptIndex scripts the index name of the table or materialized view
// schema.table: its CREATE INDEX (the server's definition), CLUSTER ON
// when the relation is clustered on it, REPLICA IDENTITY USING INDEX when it
// is the table's replica identity, and its comment. DROP and CREATE of a
// partitioned table's leaves partitions the indexes of their own like it
// (createIndexApart), and restates what their copies of it have of their own
// (copyIndexStatements); it drops with it, and puts back, the keys of theirs
// attached to it (dropWithKeys). An index a constraint creates is scripted with
// the constraint (ScriptConstraint): ErrInvalidRequest here.
func (sc *Scripter) ScriptIndex(ctx context.Context, schema, table, name string) (string, error) {
	type found struct {
		index       *Index
		partitioned bool
		copies      []copyIndex // the partitions'
		apart       bool        // CREATE INDEX would not make them as they are
	}
	op := "script index " + pgsql.QualifiedName(schema, name) + " on " + pgsql.QualifiedName(schema, table)
	return scriptRestoring(ctx, sc, schema, false, func(ctx context.Context) (found, error) {
		var indexes []*Index
		partitioned := false
		t, err := sc.db.TableByName(ctx, schema, table)
		switch {
		case err == nil:
			partitioned = t.Kind == RelationPartitionedTable
			indexes, err = t.Indexes(ctx)
		case errors.Is(err, ErrNotFound):
			var m *MaterializedView
			if m, err = sc.db.MaterializedViewByName(ctx, schema, table); err == nil {
				indexes, err = m.Indexes(ctx)
			}
		}
		if err != nil {
			return found{}, err
		}
		for _, i := range indexes {
			if i.Name != name {
				continue
			}
			f := found{index: i, partitioned: partitioned}
			if partitioned && i.Constraint == "" && i.Parent.Name == "" && sc.opts.Verb == ScriptDropAndCreate {
				if f.copies, f.apart, err = t.plainCopyIndexes(ctx, i); err != nil {
					return found{}, err
				}
			}
			return f, nil
		}
		return found{}, notFoundf("pgmo: %s: no such index", op)
	}, func(f found) ObjectAddress {
		return ObjectAddress{Catalog: "pg_class", OID: f.index.OID}
	}, func(f found) (string, error) {
		o, i := sc.opts, f.index
		switch {
		case i.Constraint != "":
			return "", invalidf("pgmo: %s: the index is constraint %s's; script the constraint", op, pgsql.QuoteIdent(i.Constraint))
		case i.Parent.Name != "":
			return "", invalidf("pgmo: %s: the index is attached to %s, created with it; script that one", op, i.Parent.QualifiedName())
		}
		iname := o.name(schema, i.Name)
		drop := o.drop("INDEX", iname)
		if !o.Cascade && slices.ContainsFunc(f.copies, func(x copyIndex) bool { return x.key != nil }) {
			drop = o.dropWithKeys(o.name(schema, table), iname)
		}
		return o.script(op, drop, func(s *scriptText) error {
			if f.apart {
				s.add(sc.createIndexApart(schema, o.name(schema, table), i, f.copies)...)
			} else {
				s.add(sc.indexStatements([]*Index{i}, o.name(schema, table), f.partitioned)...)
			}
			s.add(indexStatistics(i, iname)...)
			s.add(o.comment("INDEX "+iname, i.Comment))
			if !f.apart {
				s.add(sc.copyIndexStatements(schema, f.copies, false)...)
			}
			return nil
		})
	})
}

// ------------------------------------------------------------
// Constraints
// ------------------------------------------------------------

// ScriptConstraint scripts the constraint name of the table schema.table as
// ALTER TABLE … ADD CONSTRAINT with the server's definition, and its comment;
// DROP is ALTER TABLE … DROP CONSTRAINT. The index a primary key, unique or
// exclusion constraint creates comes and goes with it: what the definition does
// not say of the index follows, as in ScriptTable. Inheritance children take a
// CHECK or NOT NULL constraint with the table, and lose it with it, as
// partitions do a foreign key: the comments of their copies follow, and the
// copies of a foreign key with names of their own come before it
// (addForeignKeyCopies). What a partition's index for a primary key, unique or
// exclusion constraint has of its own follows too (copyIndexStatements). DROP
// and CREATE of a partitioned table's foreign key leaves partitions the keys of
// their own like it (keepPartitionKeys), and of its other keys those on the same
// columns (addKeyApart). A constraint the table inherits is its parent's:
// ErrInvalidRequest.
func (sc *Scripter) ScriptConstraint(ctx context.Context, schema, table, name string) (string, error) {
	type found struct {
		table      *Table
		constraint *Constraint
		copies     []*Constraint
		named      []*Constraint // its copies as a foreign key, to add before it
		own        []*Constraint // partitions' foreign keys like it
		index      *Index        // the one it creates, nil for none
		indexes    []copyIndex
		apart      bool // a partition has a key of its own on the same columns
	}
	op := "script constraint " + pgsql.QuoteIdent(name) + " on " + pgsql.QualifiedName(schema, table)
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (found, error) {
		t, err := sc.db.TableByName(ctx, schema, table)
		if err != nil {
			return found{}, err
		}
		cs, err := t.Constraints(ctx)
		if err != nil {
			return found{}, err
		}
		indexes, err := t.Indexes(ctx)
		if err != nil {
			return found{}, err
		}
		if err := withIndexParameters(cs, indexes); err != nil {
			return found{}, err
		}
		for _, c := range cs {
			if c.Name == name {
				f := found{table: t, constraint: c}
				if k := slices.IndexFunc(indexes, func(i *Index) bool { return i.Constraint == name }); k >= 0 {
					f.index = indexes[k]
				}
				if !c.IsLocal || sc.opts.Verb == ScriptDrop {
					return f, nil
				}
				if sc.opts.Verb == ScriptDropAndCreate {
					if f.own, err = t.partitionForeignKeys(ctx, c); err != nil {
						return found{}, err
					}
				}
				if f.named, err = t.foreignKeyCopies(ctx, c); err != nil {
					return found{}, err
				}
				if sc.opts.IncludeComments {
					if f.copies, err = t.constraintCopyComments(ctx, c); err != nil {
						return found{}, err
					}
					f.copies = slices.DeleteFunc(f.copies, func(x *Constraint) bool {
						return slices.ContainsFunc(f.named, func(k *Constraint) bool { return k.OID == x.OID })
					})
				}
				if f.indexes, err = t.constraintCopyIndexes(ctx, c, indexes); err != nil {
					return found{}, err
				}
				taken := func(x copyIndex) bool { return x.taken }
				if sc.opts.Verb == ScriptDropAndCreate {
					f.apart = slices.ContainsFunc(f.indexes, taken)
				} else {
					f.indexes = slices.DeleteFunc(f.indexes, taken)
				}
				return f, nil
			}
		}
		return found{}, notFoundf("pgmo: %s: no such constraint", op)
	}, func(f found) (string, error) {
		o, c := sc.opts, f.constraint
		if !c.IsLocal {
			return "", invalidf("pgmo: %s: the constraint is inherited; script the parent's", op)
		}
		tname := o.name(schema, table)
		before, after := o.keepPartitionKeys(schema, f.own)
		return o.scriptDrops(op, append(before, o.dropConstraint(f.table, tname, c)), func(s *scriptText) error {
			s.add(o.addForeignKeyCopies(schema, f.named)...)
			if f.apart {
				s.add(o.addKeyApart(schema, tname, c, f.indexes)...)
			} else {
				s.add(addConstraint(f.table, tname, c))
			}
			s.add(after...)
			if i := f.index; i != nil {
				iname := o.name(schema, i.Name)
				s.add(indexMarks(i, tname)...)
				s.add(indexStatistics(i, iname)...)
				s.add(o.comment("INDEX "+iname, i.Comment))
			}
			s.add(o.comment("CONSTRAINT "+pgsql.QuoteIdent(c.Name)+" ON "+tname, c.Comment))
			for _, x := range slices.Concat(f.named, f.copies) {
				s.add(o.comment("CONSTRAINT "+pgsql.QuoteIdent(x.Name)+" ON "+o.nameIn(schema, x.Table.Schema, x.Table.Name), x.Comment))
			}
			s.add(sc.copyIndexStatements(schema, f.indexes, f.apart)...)
			return nil
		})
	})
}

// ------------------------------------------------------------
// Triggers
// ------------------------------------------------------------

// triggerStatements are the trigger's CREATE TRIGGER — the server's
// definition, OR REPLACE when orReplace; a constraint trigger, which has no
// such form, reads CREATE CONSTRAINT TRIGGER and is left as it is — and the
// ENABLE or DISABLE restating a state other than the default. rel is its
// relation's name as the script writes it.
func (sc *Scripter) triggerStatements(t *Trigger, rel string, orReplace bool) []string {
	def := t.Definition
	if orReplace {
		if rest, ok := strings.CutPrefix(def, "CREATE TRIGGER "); ok {
			def = "CREATE OR REPLACE TRIGGER " + rest
		}
	}
	stmts := []string{def}
	if t.Enabled != TriggerEnabledOrigin {
		stmts = append(stmts, triggerState(t, rel))
	}
	return stmts
}

// inheritedTriggerState is the state of a partition's copy of its parent's
// trigger where it is not the parent's, "" otherwise: the copy is created,
// and enabled or disabled, with the parent's.
func inheritedTriggerState(t *Trigger, rel string) string {
	if !t.Inherited || t.Enabled == t.ParentEnabled {
		return ""
	}
	return triggerState(t, rel)
}

// triggerState is the ALTER TABLE setting the trigger's state.
func triggerState(t *Trigger, rel string) string {
	alter := "ALTER TABLE "
	if t.TableKind == RelationForeignTable {
		alter = "ALTER FOREIGN TABLE "
	}
	action := "ENABLE"
	switch t.Enabled {
	case TriggerDisabled:
		action = "DISABLE"
	case TriggerEnabledReplica:
		action = "ENABLE REPLICA"
	case TriggerEnabledAlways:
		action = "ENABLE ALWAYS"
	}
	return alter + rel + " " + action + " TRIGGER " + pgsql.QuoteIdent(t.Name)
}

// ScriptTrigger scripts the trigger name on the table, view or foreign
// table schema.table: the server's CREATE TRIGGER (OR REPLACE under
// ScriptAlter, but for a constraint trigger), its enabled state, that of each
// partition's copy of it whose state is not its parent's, its comment and its
// copies'. A partition's copy of its parent's trigger is the parent's:
// ErrInvalidRequest.
func (sc *Scripter) ScriptTrigger(ctx context.Context, schema, table, name string) (string, error) {
	op := "script trigger " + pgsql.QuoteIdent(name) + " on " + pgsql.QualifiedName(schema, table)
	type parts struct {
		trigger *Trigger
		copies  []*Trigger
	}
	return scriptRestoring(ctx, sc, schema, true, func(ctx context.Context) (p parts, err error) {
		if p.trigger, err = sc.db.TriggerByName(ctx, schema, table, name); err != nil {
			return p, err
		}
		if sc.opts.Verb != ScriptDrop && p.trigger.TableKind == RelationPartitionedTable {
			p.copies, err = p.trigger.copyStates(ctx)
		}
		return p, err
	}, func(p parts) ObjectAddress {
		return restoreAddress("pg_trigger", p.trigger.OID, p.trigger.Origin)
	}, func(p parts) (string, error) {
		o, t := sc.opts, p.trigger
		rel := o.name(t.Schema, t.Table)
		if s, ok := o.member("trigger "+pgsql.QuoteIdent(t.Name)+" on "+rel, t.Origin); ok {
			return s, nil
		}
		if t.Inherited {
			return "", invalidf("pgmo: %s: the trigger is a partition's copy of its parent's; script the parent's", op)
		}
		return o.script(op, o.dropOn("TRIGGER", pgsql.QuoteIdent(t.Name), rel), func(s *scriptText) error {
			s.add(sc.triggerStatements(t, rel, o.Verb == ScriptAlter)...)
			// The copies are made, or replaced, in the trigger's state.
			for _, c := range p.copies {
				s.add(inheritedTriggerState(c, o.nameIn(t.Schema, c.Schema, c.Table)))
			}
			s.add(o.comment("TRIGGER "+pgsql.QuoteIdent(t.Name)+" ON "+rel, t.Comment))
			for _, c := range p.copies {
				s.add(o.comment("TRIGGER "+pgsql.QuoteIdent(c.Name)+" ON "+o.nameIn(t.Schema, c.Schema, c.Table), c.Comment))
			}
			return nil
		})
	})
}

// ------------------------------------------------------------
// Policies
// ------------------------------------------------------------

// policyCreate is the policy's CREATE POLICY on the table rel, from its
// fields: PostgreSQL has no function rendering one.
func policyCreate(p *Policy, rel string) string {
	var b strings.Builder
	b.WriteString("CREATE POLICY ")
	b.WriteString(pgsql.QuoteIdent(p.Name))
	b.WriteString(" ON ")
	b.WriteString(rel)
	if !p.Permissive {
		b.WriteString(" AS RESTRICTIVE")
	}
	if p.Command != PolicyAll && p.Command != "" {
		b.WriteString(" FOR ")
		b.WriteString(p.Command.String())
	}
	if len(p.Roles) > 0 && !(len(p.Roles) == 1 && p.Roles[0] == "") {
		b.WriteString(" TO ")
		b.WriteString(roleSpecs(p.Roles))
	}
	if p.Using != "" {
		b.WriteString(" USING (")
		b.WriteString(p.Using)
		b.WriteString(")")
	}
	if p.WithCheck != "" {
		b.WriteString(" WITH CHECK (")
		b.WriteString(p.WithCheck)
		b.WriteString(")")
	}
	return b.String()
}

// ScriptPolicy scripts the row-level security policy name on the table
// schema.table: CREATE POLICY and its comment. Whether the table enforces
// its policies (ENABLE ROW LEVEL SECURITY) is the table's script.
func (sc *Scripter) ScriptPolicy(ctx context.Context, schema, table, name string) (string, error) {
	op := "script policy " + pgsql.QuoteIdent(name) + " on " + pgsql.QualifiedName(schema, table)
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*Policy, error) {
		return sc.db.PolicyByName(ctx, schema, table, name)
	}, func(p *Policy) (string, error) {
		o := sc.opts
		rel := o.name(p.Schema, p.Table)
		pname := pgsql.QuoteIdent(p.Name)
		return o.script(op, o.dropOn("POLICY", pname, rel), func(s *scriptText) error {
			s.add(policyCreate(p, rel))
			s.add(o.comment("POLICY "+pname+" ON "+rel, p.Comment))
			return nil
		})
	})
}

// ------------------------------------------------------------
// Views and materialized views
// ------------------------------------------------------------

// viewQuery is a view's server-rendered query as AS takes it: pg_get_viewdef
// gives it with a leading space and a closing semicolon.
func viewQuery(def string) string {
	return strings.TrimSuffix(strings.TrimSpace(def), ";")
}

type viewParts struct {
	view     *View
	columns  []*Column
	triggers []*Trigger
	rules    []*Rule
	// replace writes CREATE OR REPLACE whatever the verb: over the view's
	// dummy (dummyView).
	replace bool
}

// ScriptView scripts the view schema.name: CREATE VIEW (OR REPLACE under
// ScriptAlter, as its triggers and rules are) with its options and the
// server's rendering of its query, column defaults, triggers, rules, owner,
// comments and privileges.
func (sc *Scripter) ScriptView(ctx context.Context, schema, name string) (string, error) {
	sc, err := sc.remaking(ctx, schema)
	if err != nil {
		return "", err
	}
	return scriptRestoring(ctx, sc, schema, true, func(ctx context.Context) (*viewParts, error) {
		return sc.readView(ctx, schema, name)
	}, func(p *viewParts) ObjectAddress {
		return restoreAddress("pg_class", p.view.OID, p.view.Origin)
	}, sc.viewScript)
}

func (sc *Scripter) readView(ctx context.Context, schema, name string) (*viewParts, error) {
	v, err := sc.db.ViewByName(ctx, schema, name)
	if err != nil {
		return nil, err
	}
	p := &viewParts{view: v}
	if p.columns, err = v.Columns(ctx); err != nil {
		return nil, err
	}
	if p.triggers, err = v.Triggers(ctx); err != nil {
		return nil, err
	}
	if p.rules, err = v.Rules(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

// viewScript is ScriptView's script of the view p.view; it writes the
// triggers and rules p holds, so a copy without them is the view alone.
func (sc *Scripter) viewScript(p *viewParts) (string, error) {
	o, v := sc.opts, p.view
	op := "script view " + pgsql.QualifiedName(v.Schema, v.Name)
	vname := o.name(v.Schema, v.Name)
	if s, ok := o.member("view "+vname, v.Origin); ok {
		return s, nil
	}
	return o.script(op, o.drop("VIEW", vname), func(s *scriptText) error {
		opts, err := storageParameters(v.Options)
		if err != nil {
			return wrapScript(op, err)
		}
		create := "CREATE " + o.orReplace()
		if p.replace {
			create = "CREATE OR REPLACE "
		}
		stmt := create + "VIEW " + vname
		if opts != "" {
			stmt += " WITH " + opts
		}
		s.add(stmt + " AS\n" + viewQuery(v.Definition))
		for _, c := range p.columns {
			if c.Default != "" {
				s.add("ALTER VIEW " + vname + " ALTER COLUMN " + pgsql.QuoteIdent(c.Name) + " SET DEFAULT " + c.Default)
			}
		}
		for _, t := range p.triggers {
			s.add(sc.triggerStatements(t, vname, o.Verb == ScriptAlter)...)
		}
		for _, r := range p.rules {
			s.add(ruleStatements(r, vname, o.Verb == ScriptAlter)...)
		}
		s.add(o.owner("VIEW", vname, v.Owner))
		s.add(o.comment("VIEW "+vname, v.Comment))
		for _, c := range p.columns {
			s.add(o.comment("COLUMN "+vname+"."+pgsql.QuoteIdent(c.Name), c.Comment))
		}
		for _, t := range p.triggers {
			s.add(o.comment("TRIGGER "+pgsql.QuoteIdent(t.Name)+" ON "+vname, t.Comment))
		}
		for _, r := range p.rules {
			s.add(o.comment("RULE "+pgsql.QuoteIdent(r.Name)+" ON "+vname, r.Comment))
		}
		s.add(sc.privileges("TABLE "+vname, SecurableTable, v.Owner, v.Privileges, v.PrivilegesDefault)...)
		if o.IncludePrivileges {
			s.add(columnACLStatements(vname, p.columns)...)
		}
		return nil
	})
}

// dummyView is a CREATE VIEW of the name and columns of a view alone, each
// NULL: what CREATE OR REPLACE VIEW can replace with the view, which takes
// the same column names, types and collations.
func dummyView(name string, columns []*Column) string {
	cols := make([]string, len(columns))
	for i, c := range columns {
		cols[i] = "\n    NULL::" + c.Type
		if c.Collation.Name != "" {
			cols[i] += " COLLATE " + c.Collation.QualifiedName()
		}
		cols[i] += " AS " + pgsql.QuoteIdent(c.Name)
	}
	return "CREATE VIEW " + name + " AS\nSELECT" + strings.Join(cols, ",")
}

// ScriptViewDefinition scripts the view schema.name's CREATE VIEW alone —
// ScriptView's statement with its options and the server's rendering of its
// query, without the column defaults, triggers and rules that follow it —
// then, as sc's options ask, its owner, comment and privileges. What
// pg_get_functiondef is to a routine: a definition to read, not a script
// to rebuild the view with.
func (sc *Scripter) ScriptViewDefinition(ctx context.Context, schema, name string) (string, error) {
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*viewParts, error) {
		v, err := sc.db.ViewByName(ctx, schema, name)
		if err != nil {
			return nil, err
		}
		return &viewParts{view: v}, nil
	}, sc.viewScript)
}

type materializedViewParts struct {
	view       *MaterializedView
	columns    []*Column
	indexes    []*Index
	statistics []*StatisticsObject
}

// ScriptMaterializedView scripts the materialized view schema.name: CREATE
// MATERIALIZED VIEW with the server's rendering of its query, WITH DATA when
// it is populated and WITH NO DATA when not, its indexes, extended
// statistics objects, owner, comments and privileges. ScriptAlter falls back to CREATE: PostgreSQL has no CREATE
// OR REPLACE MATERIALIZED VIEW.
func (sc *Scripter) ScriptMaterializedView(ctx context.Context, schema, name string) (string, error) {
	sc, err := sc.remaking(ctx, schema)
	if err != nil {
		return "", err
	}
	return scriptRestoring(ctx, sc, schema, false, func(ctx context.Context) (*materializedViewParts, error) {
		m, err := sc.db.MaterializedViewByName(ctx, schema, name)
		if err != nil {
			return nil, err
		}
		p := &materializedViewParts{view: m}
		if p.columns, err = m.Columns(ctx); err != nil {
			return nil, err
		}
		if p.indexes, err = m.Indexes(ctx); err != nil {
			return nil, err
		}
		if p.statistics, err = m.StatisticsObjects(ctx); err != nil {
			return nil, err
		}
		return p, nil
	}, func(p *materializedViewParts) ObjectAddress {
		return restoreAddress("pg_class", p.view.OID, p.view.Origin)
	}, sc.materializedViewScript)
}

// ScriptMaterializedViewDefinition scripts the materialized view
// schema.name's CREATE MATERIALIZED VIEW alone, as ScriptViewDefinition
// does a view's: without the indexes and statistics objects
// ScriptMaterializedView writes after it.
func (sc *Scripter) ScriptMaterializedViewDefinition(ctx context.Context, schema, name string) (string, error) {
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*materializedViewParts, error) {
		m, err := sc.db.MaterializedViewByName(ctx, schema, name)
		if err != nil {
			return nil, err
		}
		return &materializedViewParts{view: m}, nil
	}, sc.materializedViewScript)
}

// materializedViewScript is ScriptMaterializedView's script of p.view; it
// writes the indexes and statistics objects p holds, so a copy without them
// is the materialized view alone.
func (sc *Scripter) materializedViewScript(p *materializedViewParts) (string, error) {
	op := "script materialized view " + pgsql.QualifiedName(p.view.Schema, p.view.Name)
	o, m := sc.opts, p.view
	mname := o.name(m.Schema, m.Name)
	if s, ok := o.member("materialized view "+mname, m.Origin); ok {
		return s, nil
	}
	return o.script(op, o.drop("MATERIALIZED VIEW", mname), func(s *scriptText) error {
		opts, err := storageParameters(m.Options)
		if err != nil {
			return wrapScript(op, err)
		}
		stmt := "CREATE MATERIALIZED VIEW" + o.ifNotExists() + " " + mname + usingClause(" ", m.AccessMethod, defaultAccessMethod)
		if opts != "" {
			stmt += " WITH " + opts
		}
		if m.Tablespace != "" {
			stmt += " TABLESPACE " + pgsql.QuoteIdent(m.Tablespace)
		}
		stmt += " AS\n" + viewQuery(m.Definition)
		if m.Populated {
			stmt += "\nWITH DATA"
		} else {
			stmt += "\nWITH NO DATA"
		}
		s.add(stmt)
		s.add(columnSettings("ALTER MATERIALIZED VIEW "+mname, p.columns, false)...)
		indexes := dropFailedIndexes(s, p.indexes, false, func(i *Index) string { return o.name(m.Schema, i.Name) })
		s.add(sc.indexStatements(indexes, mname, false)...)
		for _, i := range indexes {
			s.add(indexStatistics(i, o.name(m.Schema, i.Name))...)
		}
		s.add(o.relationStatistics(p.statistics, m.Schema)...)
		s.add(o.owner("MATERIALIZED VIEW", mname, m.Owner))
		s.add(o.comment("MATERIALIZED VIEW "+mname, m.Comment))
		for _, c := range p.columns {
			s.add(o.comment("COLUMN "+mname+"."+pgsql.QuoteIdent(c.Name), c.Comment))
		}
		for _, i := range p.indexes {
			s.add(o.comment("INDEX "+o.name(m.Schema, i.Name), i.Comment))
		}
		s.add(o.relationStatisticsTail(p.statistics, m.Schema)...)
		s.add(sc.privileges("TABLE "+mname, SecurableTable, m.Owner, m.Privileges, m.PrivilegesDefault)...)
		if o.IncludePrivileges {
			s.add(columnACLStatements(mname, p.columns)...)
		}
		return nil
	})
}

// ------------------------------------------------------------
// Foreign tables
// ------------------------------------------------------------

// genericOptions is an FDW OPTIONS list's body in parentheses: each name an
// identifier, each value a literal.
func genericOptions(params []ParameterSetting) string {
	parts := make([]string, len(params))
	for i, p := range params {
		parts[i] = pgsql.QuoteIdent(p.Name) + " " + pgsql.QuoteLiteral(p.Value)
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

type foreignTableParts struct {
	table       *ForeignTable
	columns     []*Column
	constraints []*Constraint
	triggers    []*Trigger
	statistics  []*StatisticsObject
	sequences   []*Sequence // as tableParts'
}

// ScriptForeignTable scripts the foreign table schema.name: CREATE FOREIGN
// TABLE with its columns (and their OPTIONS), constraints, SERVER and
// OPTIONS — or PARTITION OF its parent — then extended statistics objects,
// triggers, owner, comments and privileges; and the sequences its columns own,
// as ScriptTable.
func (sc *Scripter) ScriptForeignTable(ctx context.Context, schema, name string) (string, error) {
	sc, err := sc.remaking(ctx, schema)
	if err != nil {
		return "", err
	}
	return scriptRestoring(ctx, sc, schema, false, func(ctx context.Context) (*foreignTableParts, error) {
		p, err := sc.readForeignTable(ctx, schema, name)
		if err == nil && sc.opts.Verb != ScriptDrop {
			p.sequences, err = sc.db.ownedSequences(ctx, p.table.OID, p.table.QualifiedName())
		}
		return p, err
	}, func(p *foreignTableParts) ObjectAddress {
		return restoreAddress("pg_class", p.table.OID, p.table.Origin)
	}, sc.foreignTableScript)
}

func (sc *Scripter) readForeignTable(ctx context.Context, schema, name string) (*foreignTableParts, error) {
	f, err := sc.db.ForeignTableByName(ctx, schema, name)
	if err != nil {
		return nil, err
	}
	p := &foreignTableParts{table: f}
	if p.columns, err = f.Columns(ctx); err != nil {
		return nil, err
	}
	if p.constraints, err = f.Constraints(ctx); err != nil {
		return nil, err
	}
	if err := sc.markTakenNames(ctx, f.QualifiedName(), f.Name, p.constraints); err != nil {
		return nil, err
	}
	if p.triggers, err = f.Triggers(ctx); err != nil {
		return nil, err
	}
	if p.statistics, err = f.StatisticsObjects(ctx); err != nil {
		return nil, err
	}
	return p, nil
}

// foreignTableScript is ScriptForeignTable's script of p.table; it writes
// the triggers and statistics objects p holds, so a copy without them is the
// foreign table alone.
func (sc *Scripter) foreignTableScript(p *foreignTableParts) (string, error) {
	o, f := sc.opts, p.table
	op := "script foreign table " + pgsql.QualifiedName(f.Schema, f.Name)
	fname := o.name(f.Schema, f.Name)
	if s, ok := o.member("foreign table "+fname, f.Origin); ok {
		return s, nil
	}
	return o.script(op, o.drop("FOREIGN TABLE", fname), func(s *scriptText) error {
		partition := f.IsPartition && len(f.Parents) == 1
		columns, constraints := p.columns, p.constraints
		attach := partition && foreignMadeApart(columns, constraints) // as tableScript's
		if attach {
			partition = false
			columns, constraints = standaloneParts(columns, constraints)
		}
		seqName := o.identitySequenceName(false)
		elems, err := columnElements(columns, constraints, f.Name, partition, int(sc.db.server.version), seqName)
		if err != nil {
			return wrapScript(op, err)
		}
		var later []string
		for _, c := range constraints {
			switch {
			case inlineConstraint(c):
				elems = append(elems, "CONSTRAINT "+pgsql.QuoteIdent(c.Name)+" "+c.Definition)
			case separateConstraint(c):
				later = append(later, "ALTER FOREIGN TABLE "+fname+" ADD CONSTRAINT "+pgsql.QuoteIdent(c.Name)+" "+c.Definition)
			}
		}
		var b strings.Builder
		b.WriteString("CREATE FOREIGN TABLE")
		b.WriteString(o.ifNotExists())
		b.WriteString(" ")
		b.WriteString(fname)
		body := ""
		if len(elems) > 0 {
			body = "\n    " + strings.Join(elems, ",\n    ") + "\n"
		}
		if partition {
			b.WriteString(" PARTITION OF ")
			b.WriteString(f.Parents[0].QualifiedName())
			if body != "" {
				b.WriteString(" (")
				b.WriteString(body)
				b.WriteString(")")
			}
			b.WriteString("\n")
			b.WriteString(f.PartitionBound)
		} else {
			b.WriteString(" (")
			b.WriteString(body)
			b.WriteString(")")
			if len(f.Parents) > 0 && !attach {
				parents := make([]string, len(f.Parents))
				for i, par := range f.Parents {
					parents[i] = par.QualifiedName()
				}
				b.WriteString("\nINHERITS (")
				b.WriteString(strings.Join(parents, ", "))
				b.WriteString(")")
			}
		}
		b.WriteString("\nSERVER ")
		b.WriteString(pgsql.QuoteIdent(f.Server))
		if len(f.Options) > 0 {
			b.WriteString("\nOPTIONS ")
			b.WriteString(genericOptions(f.Options))
		}
		for _, q := range p.sequences {
			s.add(sc.sequenceCreate(q, o.sequenceName(f.Schema, q)))
		}
		s.add(b.String())
		if attach {
			s.add("ALTER TABLE " + f.Parents[0].QualifiedName() + " ATTACH PARTITION " + fname + " " + f.PartitionBound)
			for _, c := range localNotNulls(p.columns, p.constraints) {
				s.add("ALTER FOREIGN TABLE " + fname + " ADD CONSTRAINT " + pgsql.QuoteIdent(c.Name) + " " + c.Definition)
			}
		}
		s.add(later...)
		alter := "ALTER FOREIGN TABLE ONLY " + fname
		s.add(inheritedColumnStatements(alter, columns, constraints, f.Name, f.IsPartition, int(sc.db.server.version), seqName)...)
		s.add(columnSettings(alter, columns, true)...)
		s.add(o.relationStatistics(p.statistics, f.Schema)...)
		for _, t := range p.triggers {
			if t.Inherited {
				s.add(inheritedTriggerState(t, fname))
				continue
			}
			s.add(sc.triggerStatements(t, fname, false)...)
		}
		s.add(o.owner("FOREIGN TABLE", fname, f.Owner))
		s.add(o.comment("FOREIGN TABLE "+fname, f.Comment))
		for _, c := range columns {
			s.add(o.comment("COLUMN "+fname+"."+pgsql.QuoteIdent(c.Name), c.Comment))
		}
		seqComments, seqPrivileges := sc.identityStatements(columns, PersistencePermanent, f.Owner, seqName)
		s.add(seqComments...)
		for _, c := range constraints {
			if c.IsLocal || writtenNotNull(columns, c) || inheritedComment(columns, c) {
				s.add(o.comment("CONSTRAINT "+pgsql.QuoteIdent(c.Name)+" ON "+fname, c.Comment))
			}
		}
		for _, t := range p.triggers {
			s.add(o.comment("TRIGGER "+pgsql.QuoteIdent(t.Name)+" ON "+fname, t.Comment))
		}
		s.add(o.relationStatisticsTail(p.statistics, f.Schema)...)
		s.add(sc.privileges("TABLE "+fname, SecurableTable, f.Owner, f.Privileges, f.PrivilegesDefault)...)
		if o.IncludePrivileges {
			s.add(columnACLStatements(fname, columns)...)
		}
		s.add(seqPrivileges...)
		for _, q := range p.sequences {
			s.add(sc.sequenceTail(q, o.sequenceName(f.Schema, q), true)...)
		}
		return nil
	})
}
