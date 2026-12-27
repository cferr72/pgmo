package pgmo

import (
	"context"
	"slices"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// A partition's indexes made with its parent's
// ============================================================
//
// CREATE TABLE … PARTITION OF, and CREATE INDEX on a partitioned table, make
// each partition's index and name it. What such an index has of its own — its
// name, tablespace, storage parameters, statistics targets and comments, and
// its being the replica identity or CLUSTER ON index — follows as statements
// here, written only for an index that has any.

// attachedChange is how an attached index's storage differs from what it is
// created with: set and reset are the parenthesised lists of ALTER INDEX …
// SET and RESET, "" for none. remake says that it is a partitioned index whose
// parameters are not its parent's, which only making it anew can give it
// (remakeAttached).
type attachedChange struct {
	tablespace bool
	set, reset string
	remake     bool
}

// indexSettings are the tablespace and storage parameters of one index above
// another; parent says that it is the one right above.
type indexSettings struct {
	parent     bool
	tablespace string
	options    []ParameterSetting
}

// attachedIndexesQuery reads, for each attached index of the table $1, the
// settings of every partitioned index above it.
const attachedIndexesQuery = `SELECT i.indexrelid, COALESCE(ts.spcname::pg_catalog.text, ''), ac.reloptions,
	a.relid::pg_catalog.oid = ih.inhparent
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_inherits ih ON ih.inhrelid = i.indexrelid
CROSS JOIN LATERAL pg_catalog.pg_partition_ancestors(i.indexrelid) AS a(relid)
JOIN pg_catalog.pg_class ac ON ac.oid = a.relid
LEFT JOIN pg_catalog.pg_tablespace ts ON ts.oid = ac.reltablespace
WHERE i.indrelid = $1 AND a.relid <> i.indexrelid
ORDER BY 1, a.relid::pg_catalog.oid`

// attachedChanges reads what differs in t's attached indexes, by OID; nothing
// is sent when it has none.
func (t *Table) attachedChanges(ctx context.Context, indexes []*Index) (map[OID]attachedChange, error) {
	if !slices.ContainsFunc(indexes, func(i *Index) bool { return i.Parent.Name != "" }) {
		return nil, nil
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	type row struct {
		oid OID
		indexSettings
	}
	rows, err := scanRows(ctx, q, "read the inherited index settings of table "+t.QualifiedName(), func(scan func(...any) error) (row, error) {
		var r row
		var options []string
		err := scan(&r.oid, &r.tablespace, &options, &r.parent)
		r.options = parseSettings(options)
		return r, err
	}, attachedIndexesQuery, t.OID)
	if err != nil {
		return nil, err
	}
	above := map[OID][]indexSettings{}
	for _, r := range rows {
		above[r.oid] = append(above[r.oid], r.indexSettings)
	}
	out := map[OID]attachedChange{}
	for _, i := range indexes {
		c, err := attachedDifference(i, above[i.OID], t.Kind == RelationPartitionedTable)
		if err != nil {
			return nil, err
		}
		out[i.OID] = c
	}
	return out, nil
}

// attachedDifference is what of i's storage differs from any index above it,
// one of which it is created like. The server takes no storage parameters for a
// partitioned index once it is made: one is made anew where they are not its
// parent's, which has its own by then.
func attachedDifference(i *Index, above []indexSettings, partitioned bool) (attachedChange, error) {
	var c attachedChange
	var set []ParameterSetting
	var reset []string
	for _, a := range above {
		c.tablespace = c.tablespace || a.tablespace != i.Tablespace
		if partitioned {
			c.remake = c.remake || a.parent && !sameSettings(a.options, i.Options)
			continue
		}
		for _, o := range i.Options {
			if !slices.Contains(a.options, o) && !slices.Contains(set, o) {
				set = append(set, o)
			}
		}
		for _, o := range a.options {
			if slices.ContainsFunc(i.Options, func(own ParameterSetting) bool { return own.Name == o.Name }) {
				continue
			}
			name, err := storageParameterName(o.Name)
			if err != nil {
				return c, err
			}
			if !slices.Contains(reset, name) {
				reset = append(reset, name)
			}
		}
	}
	if len(reset) > 0 {
		c.reset = "(" + strings.Join(reset, ", ") + ")"
	}
	var err error
	c.set, err = storageParameters(set)
	return c, err
}

// sameSettings reports that a and b set the same parameters alike, in any order.
func sameSettings(a, b []ParameterSetting) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(s ParameterSetting) bool { return !slices.Contains(b, s) })
}

// remakeAttached makes the indexes of p, a partition itself partitioned, that
// were made with its parent's anew, where one has storage parameters of its
// own; "" where none has. The server cannot change them on a partitioned index,
// but takes a partition's index as it is when it attaches the partition: a DO
// block detaches p's table, makes the indexes, on its partitions too, and
// attaches it.
//
// All are made anew, in the order of the parent's: the server attaches the
// first that fits to each of the parent's in that order, and two may fit. An
// exclusion constraint is only dropped where the server attaches none
// (attachesExclusions): it makes one of its own, beside any that is there. The
// names are the server's again, for attachedIndexStatements to set. Where that
// would take something else along — a view needing the primary key, a
// partition's own constraint — the block warns and leaves them.
//
// A key of the table's own like one of them would be attached in its place, and
// is added after it (remadeKeys).
func (sc *Scripter) remakeAttached(p *tableParts, rel string) string {
	t := p.table
	if !p.remakes() {
		return ""
	}
	lit := pgsql.QuoteLiteral
	var makes []string
	for _, i := range p.indexes {
		if !p.madeWithParent(i) {
			continue
		}
		stmt := "NULL"
		if !i.Exclusion || attachesExclusions(sc.db.server.version) {
			stmt = lit(sc.makeUnnamed(p, i, rel))
		}
		makes = append(makes, "("+lit(i.Root.QualifiedName())+", "+stmt+")")
	}
	parent := t.Parents[0].QualifiedName()
	return "DO " + pgsql.QuoteDollar(`
DECLARE
    part pg_catalog.regclass := `+lit(rel)+`;
    attached pg_catalog.oid[];
    drops pg_catalog.text[];
    makes pg_catalog.text[];
    stmt pg_catalog.text;
BEGIN
    SELECT pg_catalog.array_agg(i.indexrelid),
        pg_catalog.array_agg(CASE WHEN c.oid IS NULL THEN pg_catalog.format('DROP INDEX %s', i.indexrelid::pg_catalog.regclass)
            ELSE pg_catalog.format('ALTER TABLE %s DROP CONSTRAINT %I', part, c.conname) END),
        pg_catalog.array_agg(v.make ORDER BY h.inhparent) FILTER (WHERE v.make IS NOT NULL)
    INTO attached, drops, makes
    FROM (VALUES
        `+strings.Join(makes, ",\n        ")+`
    ) AS v(root, make)
    JOIN pg_catalog.pg_index i ON i.indrelid = part
        AND v.root::pg_catalog.regclass IN (SELECT pg_catalog.pg_partition_ancestors(i.indexrelid))
    JOIN pg_catalog.pg_inherits h ON h.inhrelid = i.indexrelid
    LEFT JOIN pg_catalog.pg_constraint c ON c.conindid = i.indexrelid AND c.conrelid = i.indrelid AND c.contype IN ('p', 'u', 'x');
    IF EXISTS (
        SELECT FROM pg_catalog.unnest(attached) AS a(oid)
        CROSS JOIN LATERAL pg_catalog.pg_partition_tree(a.oid) AS d
        JOIN pg_catalog.pg_constraint c ON c.conindid = d.relid AND c.contype IN ('p', 'u', 'x')
        WHERE c.conislocal
    ) THEN
        RAISE WARNING USING MESSAGE = pg_catalog.format('the storage parameters of the indexes of %s are not restored: a partition has a constraint of its own on one', part);
        RETURN;
    END IF;
    ALTER TABLE `+parent+` DETACH PARTITION `+rel+`;
    FOREACH stmt IN ARRAY drops || makes LOOP
        EXECUTE stmt;
    END LOOP;
    ALTER TABLE `+parent+` ATTACH PARTITION `+rel+" "+t.PartitionBound+`;
EXCEPTION WHEN dependent_objects_still_exist THEN
    RAISE WARNING USING MESSAGE = pg_catalog.format('the storage parameters of the indexes of %s are not restored: %s', part, SQLERRM);
END
`)
}

// remakes reports that remakeAttached makes p's indexes anew: not where they are
// made as they are before ATTACH PARTITION (makeFirst).
func (p *tableParts) remakes() bool {
	return !p.first && len(p.table.Parents) == 1 &&
		slices.ContainsFunc(p.indexes, func(i *Index) bool { return p.madeWithParent(i) && p.attached[i.OID].remake })
}

// makeUnnamed is the statement making p's index i, or the constraint it is of,
// on rel under a name of the server's choosing.
func (sc *Scripter) makeUnnamed(p *tableParts, i *Index, rel string) string {
	for _, c := range p.constraints {
		if i.Constraint == "" || c.Name != i.Constraint {
			continue
		}
		return "ALTER TABLE " + rel + " ADD " + definitionInTablespace(c, i)
	}
	bare := *sc
	bare.opts.IfNotExists = false // it needs a name
	def := bare.indexCreate(i, false)
	head := "CREATE INDEX "
	if i.Unique {
		head = "CREATE UNIQUE INDEX "
	}
	if at := topLevelKeyword(def, "ON ONLY"); at >= 0 {
		def = head + "ON" + def[at+len("ON ONLY"):]
	}
	return def
}

// definitionInTablespace is the definition of c, the constraint of the index i,
// with the tablespace of an exclusion constraint's; withIndexParameters adds the
// others'.
func definitionInTablespace(c *Constraint, i *Index) string {
	def := c.Definition
	if !i.Exclusion || i.Tablespace == "" {
		return def
	}
	at := len(def)
	for _, kw := range []string{"WHERE", "DEFERRABLE"} {
		if k := topLevelKeyword(def, kw); k >= 0 {
			at = min(at, k)
		}
	}
	return strings.TrimSpace(strings.TrimRight(def[:at], " ") + " USING INDEX TABLESPACE " + pgsql.QuoteIdent(i.Tablespace) + " " + def[at:])
}

// madeWithParent reports an index of p that its parent's makes: attached, and
// not the index of a constraint of the table's own, which that makes under its
// name.
func (p *tableParts) madeWithParent(i *Index) bool {
	return i.Parent.Name != "" && (i.Constraint == "" ||
		!slices.ContainsFunc(p.constraints, func(c *Constraint) bool { return c.Name == i.Constraint && c.IsLocal }))
}

// attachedIndexStatements restate what i, made with its parent's index, has of
// its own on p's table, named rel in the script; nil for nothing.
func (sc *Scripter) attachedIndexStatements(p *tableParts, i *Index, rel string) []string {
	o, name := sc.opts, sc.opts.name(p.table.Schema, i.Name)
	var stmts []string
	c := p.attached[i.OID]
	if c.tablespace {
		if i.Tablespace != "" {
			stmts = append(stmts, "ALTER INDEX "+name+" SET TABLESPACE "+pgsql.QuoteIdent(i.Tablespace))
		} else {
			stmts = append(stmts, defaultTablespace(name))
		}
	}
	if c.set != "" {
		stmts = append(stmts, "ALTER INDEX "+name+" SET "+c.set)
	}
	if c.reset != "" {
		stmts = append(stmts, "ALTER INDEX "+name+" RESET "+c.reset)
	}
	stmts = append(stmts, columnStatistics(i, name)...)
	stmts = append(stmts, indexMarks(i, rel)...)
	if s := o.comment("INDEX "+name, i.Comment); s != "" {
		stmts = append(stmts, s)
	}
	for _, k := range p.constraints {
		if k.Name == i.Constraint {
			if s := o.comment("CONSTRAINT "+pgsql.QuoteIdent(k.Name)+" ON "+rel, k.Comment); s != "" {
				stmts = append(stmts, s)
			}
		}
	}
	if len(stmts) == 0 && p.hasDefaultName(i) {
		return nil
	}
	return append([]string{renameAttached(i, rel, name)}, stmts...)
}

// hasDefaultName reports that i has the name the server gives it when it makes
// it: its default one, which no other index of the table could take first, nor
// one made with its parent's whose own default name is not certain.
func (p *tableParts) hasDefaultName(i *Index) bool {
	t := p.table
	def := defaultIndexName(t.Name, i)
	return def == i.Name && !slices.ContainsFunc(p.indexes, func(x *Index) bool {
		if x == i {
			return false
		}
		other := defaultIndexName(t.Name, x)
		return other == def ||
			other == "" && p.madeWithParent(x) && copyName{t.Schema, t.Name, other, indexLabel(x)}.takes(def)
	})
}

// defaultIndexName is the name the server gives table's index i when none is
// asked for and the name is free (ChooseIndexName), "" where that is not
// certain: an index on an expression or a name that needs quotes, and names to
// cut that are not ASCII.
func defaultIndexName(table string, i *Index) string {
	if i.Primary {
		return defaultObjectName(table, "", indexLabel(i))
	}
	columns := slices.Concat(i.KeyColumns, i.IncludedColumns)
	for _, c := range columns {
		if c == "" || strings.Trim(c, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
			return ""
		}
	}
	joined := strings.Join(columns, "_")
	if len(joined) > 63 {
		return ""
	}
	return defaultObjectName(table, joined, indexLabel(i))
}

// indexLabel is what the server ends the name it gives i with, a number apart.
func indexLabel(i *Index) string {
	switch {
	case i.Primary:
		return "pkey"
	case i.Exclusion:
		return "excl"
	case i.Constraint != "":
		return "key"
	}
	return "idx"
}

// lateKeys are the names of p's own keys and CHECK constraints that the server
// may give an index made with its parent's: CREATE TABLE … PARTITION OF makes
// that one first, and would fail on the key. ALTER TABLE adds them after it,
// their names freed (freeKeyName).
func (p *tableParts) lateKeys() []string {
	if !p.table.IsPartition {
		return nil
	}
	var late []string
	for _, x := range p.indexes {
		if x.Constraint != "" && !p.madeWithParent(x) && p.givesName(x.Name) {
			late = append(late, x.Constraint)
		}
	}
	for _, c := range p.constraints {
		if c.Kind == ConstraintCheck && inlineConstraint(c) && p.takesKeyName(c) {
			late = append(late, c.Name)
		}
	}
	return late
}

// takesKeyName reports that the server may give the name of c, a constraint of
// p's table that is not a key, to a key made with p's parent's. A plain index is
// no constraint, and shares its name with one.
func (p *tableParts) takesKeyName(c *Constraint) bool {
	return p.table.IsPartition && p.givesName(c.Name) && !strings.HasSuffix(strings.TrimRight(c.Name, "0123456789"), "_idx")
}

// notNullTakesKeyName reports a NOT NULL constraint of the partition p under a
// name the server may give a key made with its parent's (takesKeyName): CREATE
// TABLE … PARTITION OF makes that key first, and would fail on the constraint.
// Not one named as the parent's, which the server names before the key.
func (p *tableParts) notNullTakesKeyName() bool {
	return slices.ContainsFunc(p.constraints, func(c *Constraint) bool {
		return c.Kind == ConstraintNotNull && c.Validated && p.takesKeyName(c) &&
			!slices.ContainsFunc(p.columns, func(x *Column) bool { return x.Inherited != nil && x.Inherited.NotNullName == c.Name })
	})
}

// addSeparate are the statements adding c, a constraint that follows the CREATE
// of p's table, rel in the script, its name freed where the server may have
// given it to a key made with p's parent's.
func (sc *Scripter) addSeparate(p *tableParts, rel string, c *Constraint) []string {
	add := addConstraint(p.table, rel, c)
	if !p.takesKeyName(c) {
		return []string{add}
	}
	return []string{freeKeyName(rel, sc.opts.name(p.table.Schema, c.Name)), add}
}

// lastKeys are the names of p's own keys like an index attached to one of its
// parent's, where that index is not made before them: in a partition made apart,
// and beside a key of its own attached to a plain index. ATTACH PARTITION, or
// CREATE INDEX on the parent, takes the first index that fits, which has to be
// that one. ALTER TABLE adds these keys after it and after ATTACH PARTITION,
// which may give their names to the copies it makes (freeKeyName).
func (p *tableParts) lastKeys() []string {
	if !p.madeApart() {
		return nil
	}
	var last []string
	for _, x := range p.indexes {
		if x.Constraint != "" && x.Parent.Name == "" &&
			slices.ContainsFunc(p.indexes, func(i *Index) bool { return i.Parent.Name != "" && likeIndexes(x, i) }) {
			last = append(last, x.Constraint)
		}
	}
	return last
}

// attachedFirst reports a partition whose attached indexes are to be made before
// ATTACH PARTITION: with a key of its own attached to a plain index, like
// another attached one. The server would take that key for the first of the
// parent's indexes that it fits, and make an index for the other.
func (p *tableParts) attachedFirst() bool {
	return p.keyAttached() && slices.ContainsFunc(p.indexes, func(x *Index) bool {
		return x.Parent.Name != "" && !p.madeWithParent(x) &&
			slices.ContainsFunc(p.indexes, func(i *Index) bool { return i != x && i.Parent.Name != "" && likeIndexes(x, i) })
	})
}

// madeFirst reports an index that makeFirst makes. Where the server attaches no
// exclusion constraint's (attachesExclusions), ATTACH PARTITION makes that one.
func (p *tableParts) madeFirst(i *Index) bool {
	return p.first && i.Parent.Name != "" && (!i.Exclusion || attachesExclusions(p.table.db.server.version))
}

// keyMadeFirst reports a key whose index makeFirst makes.
func (p *tableParts) keyMadeFirst(name string) bool {
	return p.first && slices.ContainsFunc(p.indexes, func(i *Index) bool { return i.Constraint == name && p.madeFirst(i) })
}

// makeFirst makes the attached indexes of p's table, named rel in the script,
// before ATTACH PARTITION; "" where that is not needed (attachedFirst). For each
// of the parent's indexes, by OID, the server attaches the first that fits: a DO
// block makes them in that order, which is the replay's, not the source's.
func (sc *Scripter) makeFirst(p *tableParts, rel string) string {
	lit := pgsql.QuoteLiteral
	var makes []string
	for _, i := range p.indexes {
		if !p.madeFirst(i) {
			continue
		}
		stmt := sc.indexCreate(i, true)
		for _, c := range p.constraints {
			if i.Constraint != "" && c.Name == i.Constraint {
				placed := *c
				placed.Definition = definitionInTablespace(c, i)
				stmt = addConstraint(p.table, rel, &placed)
			}
		}
		makes = append(makes, "("+lit(i.Parent.QualifiedName())+", "+lit(stmt)+")")
	}
	if len(makes) == 0 {
		return ""
	}
	return "DO " + pgsql.QuoteDollar(`
DECLARE
    stmt pg_catalog.text;
BEGIN
    FOR stmt IN
        SELECT v.make
        FROM (VALUES
            `+strings.Join(makes, ",\n            ")+`
        ) AS v(parent, make)
        ORDER BY pg_catalog.to_regclass(v.parent)::pg_catalog.oid
    LOOP
        EXECUTE stmt;
    END LOOP;
END
`)
}

// remadeKeys are the names of p's own keys like an index that remakeAttached
// makes anew: ATTACH PARTITION takes the first index that fits, which such a key
// would be, made before, one attached to a plain index above too. ALTER TABLE
// adds them once the others have their names back.
func (p *tableParts) remadeKeys() []string {
	if !p.remakes() {
		return nil
	}
	var remade []string
	for _, x := range p.indexes {
		if x.Constraint != "" && !p.madeWithParent(x) &&
			slices.ContainsFunc(p.indexes, func(i *Index) bool { return p.madeWithParent(i) && likeIndexes(x, i) }) {
			remade = append(remade, x.Constraint)
		}
	}
	return remade
}

// remadeKey is the constraint of p's index i where it is one of p.remade, else
// nil.
func (p *tableParts) remadeKey(i *Index) *Constraint {
	if i.Constraint == "" || !slices.Contains(p.remade, i.Constraint) {
		return nil
	}
	for _, c := range p.constraints {
		if c.Name == i.Constraint {
			return c
		}
	}
	return nil
}

// givesName reports that the server may give name to an index made with p's
// parent's: the default one of an index, a number after it where several have
// the same, or, where that is not certain, any that ends as it does.
func (p *tableParts) givesName(name string) bool {
	unnumbered := strings.TrimRight(name, "0123456789")
	made := map[string]int{}
	for _, i := range p.indexes {
		if !p.madeWithParent(i) {
			continue
		}
		def := defaultIndexName(p.table.Name, i)
		if def == "" && strings.HasSuffix(unnumbered, "_"+indexLabel(i)) {
			return true
		}
		made[def]++
	}
	return made[name] > 0 || made[unnumbered] > 1
}

// freeKeyName takes the name of a key to add to the partition rel from the index
// made with its parent's that the server gave it to, if one was.
// attachedIndexStatements gives that one its own, which is another; the name until
// then is not one renameAttached uses.
func freeKeyName(rel, name string) string {
	lit := pgsql.QuoteLiteral
	return "DO " + pgsql.QuoteDollar(`
DECLARE
    taken pg_catalog.regclass := (
        SELECT i.indexrelid
        FROM pg_catalog.pg_index i
        JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid AND c.relispartition
        WHERE i.indrelid = `+lit(rel)+`::pg_catalog.regclass
            AND i.indexrelid = pg_catalog.to_regclass(`+lit(name)+`));
BEGIN
    IF taken IS NOT NULL THEN
        EXECUTE pg_catalog.format('ALTER INDEX %s RENAME TO %I', taken, 'freed ' || taken::pg_catalog.oid);
    END IF;
END
`)
}

// renameAttached gives rel's index attached to i's root its name back. A DO
// block finds it by the root's name, the one the script gives. Where the
// server gave the name to another index, that one takes this one's: having
// a name not its own, it is renamed by a block of its own.
func renameAttached(i *Index, rel, name string) string {
	lit := pgsql.QuoteLiteral
	return "DO " + pgsql.QuoteDollar(`
DECLARE
    made pg_catalog.regclass := (
        SELECT i.indexrelid
        FROM pg_catalog.pg_index i
        WHERE i.indrelid = `+lit(rel)+`::pg_catalog.regclass
            AND `+lit(i.Root.QualifiedName())+`::pg_catalog.regclass IN (SELECT pg_catalog.pg_partition_ancestors(i.indexrelid)));
    made_name pg_catalog.text := (SELECT c.relname FROM pg_catalog.pg_class c WHERE c.oid = made);
    taken pg_catalog.regclass := pg_catalog.to_regclass(`+lit(name)+`);
BEGIN
    IF made IS DISTINCT FROM taken THEN
        IF taken IS NOT NULL THEN
            EXECUTE pg_catalog.format('ALTER INDEX %s RENAME TO %I', taken, 'renaming ' || made::pg_catalog.oid);
        END IF;
        EXECUTE pg_catalog.format('ALTER INDEX %s RENAME TO %I', made, `+lit(i.Name)+`);
        IF taken IS NOT NULL THEN
            EXECUTE pg_catalog.format('ALTER INDEX %s RENAME TO %I', taken, made_name);
        END IF;
    END IF;
END
`)
}

// defaultTablespace moves the index name to its database's default tablespace,
// which has no keyword.
func defaultTablespace(name string) string {
	return "DO " + pgsql.QuoteDollar(`
BEGIN
    EXECUTE pg_catalog.format('ALTER INDEX %s SET TABLESPACE %I', `+pgsql.QuoteLiteral(name)+`, (
        SELECT t.spcname
        FROM pg_catalog.pg_database d
        JOIN pg_catalog.pg_tablespace t ON t.oid = d.dattablespace
        WHERE d.datname = pg_catalog.current_database()));
END
`)
}
