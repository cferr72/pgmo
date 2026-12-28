package pgmo

// health.go is the catalog as a health report asks for it: one read per
// question, over the whole database or cluster, where the families' own
// listings would need a read per table. Each returns the facts and leaves
// the judgement — what is too old, too many, too large — to the caller:
//
//   - IndexInventory: every index's shape, use and validity;
//   - TableUpkeep: every table's primary key, dead rows and ages against
//     the thresholds autovacuum applies to it;
//   - ForeignKeySupport: every foreign key, and whether an index serves it;
//   - SequenceUsage: every sequence's position and the columns it fills;
//   - DatabaseAges, PreparedTransactions, HBARules, PasswordVerifiers: the
//     cluster's.

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// IndexInfo is one index as Database.IndexInventory lists it.
type IndexInfo struct {
	// OID, Schema and Name are the index's; TableOID and Table the relation
	// it indexes, in the same schema: a table, a partitioned table or a
	// materialized view, as TableKind says.
	OID          OID
	Schema, Name string
	TableOID     OID
	Table        string
	TableKind    RelationKind

	// Partitioned reports a partitioned table's index, which holds nothing
	// itself: its partitions' indexes do, each with Root naming it.
	Partitioned bool

	// Root is the topmost partitioned index this one is a part of, "" for
	// none: such an index is dropped with it, never on its own.
	RootOID OID
	Root    string

	// Method is the access method's name.
	Method string

	// Unique, Primary, Exclusion, ReplicaIdentity, Clustered and
	// NullsNotDistinct are as Index's; Immediate is false for the index of a
	// deferrable constraint.
	Unique, Primary, Exclusion, ReplicaIdentity, Clustered bool
	Immediate, NullsNotDistinct                            bool

	// Valid is false for an index queries cannot use (Index.Valid).
	Valid bool

	// Constraint is the primary key, unique or exclusion constraint the
	// index enforces, "" for none.
	Constraint string

	// Shape identifies what the index covers and how: the table, access
	// method, key and included columns, operator classes, collations, order,
	// expressions and predicate. Two indexes of equal Shape hold the same
	// entries in the same order. Uniqueness is not part of it, nor storage
	// parameters or the tablespace. Compare it only within one read.
	Shape string

	// Bytes is the size as of the last VACUUM, ANALYZE or CREATE INDEX
	// (relpages): reading the actual size would wait for whoever holds an
	// ACCESS EXCLUSIVE lock. 0 for a partitioned index.
	Bytes int64

	// Scans are the scans started on it since the database's statistics were
	// reset (DatabaseStats.StatsReset), on this server alone; LastScan when
	// the last one ended (16; zero before, and for none).
	Scans    int64
	LastScan time.Time
}

func indexInventorySelect(num int) string {
	return `SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, t.oid, t.relname::pg_catalog.text, t.relkind::pg_catalog.text,
	c.relkind = 'I', COALESCE(r.oid, 0::pg_catalog.oid), COALESCE(r.relname::pg_catalog.text, ''), am.amname::pg_catalog.text,
	i.indisunique, i.indisprimary, i.indisexclusion, i.indisreplident, i.indisclustered,
	i.indimmediate, i.indnullsnotdistinct, i.indisvalid AND i.indisready AND i.indislive,
	COALESCE(k.conname::pg_catalog.text, ''),
	pg_catalog.concat_ws(' ', i.indrelid::pg_catalog.text, c.relam::pg_catalog.text, i.indnkeyatts::pg_catalog.text,
		'[' || i.indkey::pg_catalog.text || ']', '[' || i.indclass::pg_catalog.text || ']',
		'[' || i.indcollation::pg_catalog.text || ']', '[' || i.indoption::pg_catalog.text || ']',
		pg_catalog.pg_get_expr(i.indexprs, i.indrelid), 'WHERE ' || pg_catalog.pg_get_expr(i.indpred, i.indrelid)),
	c.relpages::bigint * pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.idx_scan, 0), ` + colSince(num, PostgreSQL16, "s.last_idx_scan", "NULL::pg_catalog.timestamptz") + `
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
JOIN pg_catalog.pg_class t ON t.oid = i.indrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_am am ON am.oid = c.relam
LEFT JOIN pg_catalog.pg_constraint k ON k.conindid = c.oid AND k.conrelid = i.indrelid AND k.contype IN ('p', 'u', 'x')
LEFT JOIN pg_catalog.pg_class r ON r.oid = pg_catalog.pg_partition_root(c.oid) AND r.oid <> c.oid
LEFT JOIN pg_catalog.pg_stat_all_indexes s ON s.indexrelid = c.oid
WHERE t.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'`
}

// IndexInventory returns the indexes f keeps of the database's tables,
// partitioned tables and materialized views, temporary ones left out, in
// schema, table and index name order. The filter's Name compares the index's
// name. Any role may read it.
func (d *Database) IndexInventory(ctx context.Context, f ObjectFilter) ([]*IndexInfo, error) {
	where, args, err := f.clause(relationFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("read the index inventory of database %q", d.Name), func(scan func(...any) error) (*IndexInfo, error) {
		var (
			x        IndexInfo
			lastScan pgtype.Timestamptz
		)
		if err := scan(&x.OID, &x.Schema, &x.Name, &x.TableOID, &x.Table, &x.TableKind, &x.Partitioned, &x.RootOID, &x.Root, &x.Method,
			&x.Unique, &x.Primary, &x.Exclusion, &x.ReplicaIdentity, &x.Clustered, &x.Immediate, &x.NullsNotDistinct,
			&x.Valid, &x.Constraint, &x.Shape, &x.Bytes, &x.Scans, &lastScan); err != nil {
			return nil, err
		}
		x.LastScan = lastScan.Time
		return &x, nil
	}, indexInventorySelect(int(d.server.version))+where+`
ORDER BY n.nspname, t.relname, c.relname`, args...)
}

// TableUpkeep is one table as Database.TableUpkeep lists it: what vacuum and
// analyze owe it, by the thresholds autovacuum applies to this table — the
// server's settings, overridden by its storage parameters.
type TableUpkeep struct {
	OID          OID
	Schema, Name string

	// Kind is a table's, a partitioned table's or a materialized view's.
	// IsPartition reports a partition. A partitioned table has no rows or
	// ages of its own: only the fields down to PrimaryKey are its.
	Kind        RelationKind
	IsPartition bool

	// PrimaryKey reports that the table has one.
	PrimaryKey bool

	// Rows and Bytes are the planner's estimates of the rows and the size of
	// the heap, as of the last VACUUM or ANALYZE. Rows is -1 before any.
	Rows, Bytes int64

	// DeadTuples, ModifiedSinceAnalyze, InsertedSinceVacuum and the last
	// vacuum and analyze, by hand or autovacuum's (zero for none), are
	// TableStats'.
	DeadTuples, ModifiedSinceAnalyze, InsertedSinceVacuum int64
	LastVacuum, LastAnalyze                               time.Time

	// Autovacuum reports autovacuum on for the table: autovacuum and
	// track_counts, and its own autovacuum_enabled. Off, it is still
	// vacuumed to prevent wraparound.
	Autovacuum bool

	// VacuumThreshold, InsertThreshold and AnalyzeThreshold are the counts
	// of DeadTuples, InsertedSinceVacuum and ModifiedSinceAnalyze past which
	// autovacuum acts on the table. InsertThreshold is -1 where inserts
	// alone never call for a vacuum.
	VacuumThreshold, InsertThreshold, AnalyzeThreshold int64

	// XIDAge and MultiXactAge are the ages of the oldest transaction and
	// multixact ids the table or its TOAST table may hold; past
	// FreezeMaxAge and MultiXactFreezeMaxAge autovacuum vacuums it whether
	// it is on or not.
	XIDAge, MultiXactAge                int64
	FreezeMaxAge, MultiXactFreezeMaxAge int64
}

// tableUpkeepSettings are the settings TableUpkeep's read brings along, in
// the order of its last column.
var tableUpkeepSettings = []string{
	"autovacuum", "track_counts",
	"autovacuum_vacuum_threshold", "autovacuum_vacuum_scale_factor", "autovacuum_vacuum_max_threshold",
	"autovacuum_vacuum_insert_threshold", "autovacuum_vacuum_insert_scale_factor",
	"autovacuum_analyze_threshold", "autovacuum_analyze_scale_factor",
	"autovacuum_freeze_max_age", "autovacuum_multixact_freeze_max_age",
}

func tableUpkeepSelect(num int) string {
	return `SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, c.relkind::pg_catalog.text, c.relispartition,
	k.oid IS NOT NULL, c.reltuples::double precision, c.relpages::bigint, ` +
		colSince(num, PostgreSQL18, "c.relallfrozen", "0") + `::bigint,
	pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	GREATEST(s.last_vacuum, s.last_autovacuum), GREATEST(s.last_analyze, s.last_autoanalyze),
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.age(c.relfrozenxid), pg_catalog.age(tc.relfrozenxid)) END::bigint,
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.mxid_age(c.relminmxid), pg_catalog.mxid_age(tc.relminmxid)) END::bigint,
	COALESCE(c.reloptions, '{}'),
	COALESCE((SELECT o.option_value::boolean FROM pg_catalog.pg_options_to_table(c.reloptions) AS o
		WHERE o.option_name = 'autovacuum_enabled'), true),
	(SELECT pg_catalog.array_agg(COALESCE(pg_catalog.current_setting(g.name, true), '') ORDER BY g.ord)
		FROM pg_catalog.unnest($1::pg_catalog.text[]) WITH ORDINALITY AS g (name, ord))
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_class tc ON tc.oid = c.reltoastrelid
LEFT JOIN pg_catalog.pg_constraint k ON k.conrelid = c.oid AND k.contype = 'p'
LEFT JOIN pg_catalog.pg_stat_all_tables s ON s.relid = c.oid
WHERE c.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'`
}

// TableUpkeep returns the upkeep of the tables, partitioned tables and
// materialized views f keeps, temporary ones left out, in schema and name
// order. Any role may read it.
func (d *Database) TableUpkeep(ctx context.Context, f ObjectFilter) ([]*TableUpkeep, error) {
	where, args, err := f.clause(relationFilterColumns, []any{tableUpkeepSettings})
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("read the upkeep of the tables of database %q", d.Name), func(scan func(...any) error) (*TableUpkeep, error) {
		var (
			u                        TableUpkeep
			rows                     float64
			pages, frozen, blockSize int64
			lastVacuum, lastAnalyze  pgtype.Timestamptz
			options, settings        []string
			on                       bool
		)
		if err := scan(&u.OID, &u.Schema, &u.Name, &u.Kind, &u.IsPartition, &u.PrimaryKey,
			&rows, &pages, &frozen, &blockSize, &u.DeadTuples, &u.ModifiedSinceAnalyze, &u.InsertedSinceVacuum,
			&lastVacuum, &lastAnalyze, &u.XIDAge, &u.MultiXactAge, &options, &on, &settings); err != nil {
			return nil, err
		}
		u.Rows, u.Bytes = int64(rows), pages*blockSize
		u.LastVacuum, u.LastAnalyze = lastVacuum.Time, lastAnalyze.Time
		return &u, u.applySettings(settings, options, on, pages, frozen)
	}, tableUpkeepSelect(int(d.server.version))+where+`
ORDER BY n.nspname, c.relname`, args...)
}

// applySettings works out the table's thresholds as autovacuum does
// (relation_needs_vacanalyze): settings are tableUpkeepSettings' values,
// options the table's reloptions, on its autovacuum_enabled.
func (u *TableUpkeep) applySettings(settings, options []string, on bool, pages, frozen int64) error {
	global := make(map[string]string, len(settings))
	for i, v := range settings {
		global[tableUpkeepSettings[i]] = v
	}
	own := make(map[string]string, len(options))
	for _, o := range parseSettings(options) {
		own[o.Name] = o.Value
	}
	var bad error
	num := func(name string) float64 {
		v := global[name]
		if o, ok := own[name]; ok {
			v = o
		}
		if v == "" {
			return -1 // the server has no such setting
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil && bad == nil {
			bad = fmt.Errorf("setting %s: %w", name, err)
		}
		return n
	}
	rows := float64(max(u.Rows, 0))
	u.Autovacuum = global["autovacuum"] == "on" && global["track_counts"] == "on" && on

	vacuum := num("autovacuum_vacuum_threshold") + num("autovacuum_vacuum_scale_factor")*rows
	if most := num("autovacuum_vacuum_max_threshold"); most >= 0 {
		vacuum = min(vacuum, most)
	}
	u.VacuumThreshold = int64(vacuum)
	u.InsertThreshold = -1
	if base := num("autovacuum_vacuum_insert_threshold"); base >= 0 {
		// From 18 the scale factor is of the pages not yet frozen.
		unfrozen := 1.0
		if pages > 0 {
			unfrozen = 1 - float64(min(frozen, pages))/float64(pages)
		}
		u.InsertThreshold = int64(base + num("autovacuum_vacuum_insert_scale_factor")*rows*unfrozen)
	}
	u.AnalyzeThreshold = int64(num("autovacuum_analyze_threshold") + num("autovacuum_analyze_scale_factor")*rows)

	// A table can only lower these two.
	lower := func(name string) int64 {
		n, err := strconv.ParseInt(global[name], 10, 64)
		if err != nil && bad == nil {
			bad = fmt.Errorf("setting %s: %w", name, err)
		}
		return min(n, int64(num(name)))
	}
	u.FreezeMaxAge, u.MultiXactFreezeMaxAge = lower("autovacuum_freeze_max_age"), lower("autovacuum_multixact_freeze_max_age")
	return bad
}

// ForeignKeyInfo is one foreign key as Database.ForeignKeySupport lists it.
type ForeignKeyInfo struct {
	// OID and Name are the constraint's, Schema and Table the table's that
	// has it, and Columns its referencing columns in the constraint's order.
	OID           OID
	Name          string
	Schema        string
	TableOID      OID
	Table         string
	Columns       []string
	Referenced    ObjectName
	ReferencedOID OID

	// Partitioned reports Table a partitioned table: it holds no rows, and
	// each of its partitions has a copy of the key. ParentOID is the key
	// this one is a copy of, 0 for none; a key that references a partitioned
	// table also has a copy on Table itself per partition of that one.
	Partitioned bool
	ParentOID   OID

	// Rows and Bytes are Table's, as TableUpkeep's.
	Rows, Bytes int64

	// Indexed reports that a valid index of Table, not a partial one, has
	// the referencing columns first, in any order: the server can find the
	// rows a DELETE or a key UPDATE of the referenced table asks about
	// without reading all of Table.
	Indexed bool
}

// indkey counts from 0, being an int2vector. @> and <@ are qualified: the
// intarray extension has its own for integer[], and with it in the path bare
// ones between two int2[] are ambiguous (42725).
const foreignKeySupportSelect = `SELECT k.oid, k.conname::pg_catalog.text, n.nspname::pg_catalog.text, c.oid, c.relname::pg_catalog.text,
	ka.names, rn.nspname::pg_catalog.text, r.relname::pg_catalog.text, r.oid, c.relkind = 'p', k.conparentid,
	c.reltuples::double precision, c.relpages::bigint * pg_catalog.current_setting('block_size')::bigint,
	EXISTS (SELECT 1 FROM pg_catalog.pg_index i
		WHERE i.indrelid = k.conrelid AND i.indisvalid AND i.indisready AND i.indpred IS NULL
			AND i.indnkeyatts >= pg_catalog.cardinality(k.conkey)
			AND (i.indkey::pg_catalog.int2[])[0:pg_catalog.cardinality(k.conkey) - 1] OPERATOR(pg_catalog.@>) k.conkey
			AND (i.indkey::pg_catalog.int2[])[0:pg_catalog.cardinality(k.conkey) - 1] OPERATOR(pg_catalog.<@) k.conkey)
FROM pg_catalog.pg_constraint k
JOIN pg_catalog.pg_class c ON c.oid = k.conrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_class r ON r.oid = k.confrelid
JOIN pg_catalog.pg_namespace rn ON rn.oid = r.relnamespace
JOIN (SELECT kk.oid, pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY u.ord) AS names
	FROM pg_catalog.pg_constraint kk
	CROSS JOIN LATERAL pg_catalog.unnest(kk.conkey) WITH ORDINALITY AS u (attnum, ord)
	JOIN pg_catalog.pg_attribute a ON a.attrelid = kk.conrelid AND a.attnum = u.attnum
	WHERE kk.contype = 'f'
	GROUP BY kk.oid) ka ON ka.oid = k.oid
WHERE k.contype = 'f' AND c.relpersistence <> 't'`

// ForeignKeySupport returns the foreign keys of the tables f keeps,
// temporary ones left out, and whether an index serves each, in schema,
// table and constraint name order. The filter's Name compares the table's
// name. Any role may read it.
func (d *Database) ForeignKeySupport(ctx context.Context, f ObjectFilter) ([]*ForeignKeyInfo, error) {
	where, args, err := f.clause(relationFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("read the foreign keys of database %q", d.Name), func(scan func(...any) error) (*ForeignKeyInfo, error) {
		var (
			k    ForeignKeyInfo
			rows float64
		)
		err := scan(&k.OID, &k.Name, &k.Schema, &k.TableOID, &k.Table, &k.Columns, &k.Referenced.Schema, &k.Referenced.Name,
			&k.ReferencedOID, &k.Partitioned, &k.ParentOID, &rows, &k.Bytes, &k.Indexed)
		k.Rows = int64(rows)
		return &k, err
	}, foreignKeySupportSelect+where+`
ORDER BY n.nspname, c.relname, k.conname, k.oid`, args...)
}

// SequenceColumn is a column a sequence fills: its owner's (serial,
// identity) or one whose default names the sequence. For a column a partition
// or an inheritance child inherits it is the parent's.
type SequenceColumn struct {
	Schema, Table, Column string

	// Type is the column's type as format_type spells it.
	Type string
}

// SequenceUsage is one sequence as Database.SequenceUsage lists it: how far
// it has come and what it fills.
type SequenceUsage struct {
	OID          OID
	Schema, Name string

	// Type, MinValue, MaxValue, Increment and Cycle are as Sequence's
	// DataType and the rest.
	Type                          string
	MinValue, MaxValue, Increment int64
	Cycle                         bool

	// LastValue is the last value handed out (the end of the block cached,
	// where the sequence caches), nil before the first; Hidden reports that
	// the role may not read it (SELECT or USAGE on the sequence), or that it
	// cannot be read here: an unlogged sequence on a standby.
	LastValue *int64
	Hidden    bool

	// Columns are the columns it fills.
	Columns []SequenceColumn
}

// Limit is the last value the sequence can reach: its own bound in the
// direction it counts, or that of a smallint or integer column it fills where
// this is as near or nearer, which column then is (nil for the sequence's
// own alone).
func (s *SequenceUsage) Limit() (limit int64, column *SequenceColumn) {
	down := s.Increment < 0
	limit = s.MaxValue
	if down {
		limit = s.MinValue
	}
	for i := range s.Columns {
		c := &s.Columns[i]
		lo, hi := int64(math.MinInt64), int64(math.MaxInt64)
		switch c.Type {
		case "smallint":
			lo, hi = math.MinInt16, math.MaxInt16
		case "integer":
			lo, hi = math.MinInt32, math.MaxInt32
		}
		if down && lo > math.MinInt64 && lo >= limit {
			limit, column = lo, c
		} else if !down && hi < math.MaxInt64 && hi <= limit {
			limit, column = hi, c
		}
	}
	return limit, column
}

// Used is the share of the way from the sequence's other bound to its Limit
// that LastValue has come: 1 at the limit, 0 before the first value or while
// it is Hidden.
func (s *SequenceUsage) Used() float64 {
	if s.LastValue == nil {
		return 0
	}
	limit, _ := s.Limit()
	from := s.MinValue
	if s.Increment < 0 {
		from = s.MaxValue
	}
	way := float64(limit) - float64(from)
	if way == 0 {
		return 1
	}
	return min(max((float64(*s.LastValue)-float64(from))/way, 0), 1)
}

// An inherited column, whose type only its parent can change, is followed up to
// the table it comes from.
const sequenceUsageSelect = `WITH RECURSIVE f (seq, rel, att, inherited) AS (
	SELECT d.seq, d.rel, a.attname, a.attinhcount > 0
	FROM (SELECT o.objid AS seq, o.refobjid AS rel, o.refobjsubid::pg_catalog.int2 AS att
		FROM pg_catalog.pg_depend o
		WHERE o.classid = 'pg_catalog.pg_class'::pg_catalog.regclass AND o.refclassid = 'pg_catalog.pg_class'::pg_catalog.regclass
			AND o.refobjsubid > 0 AND o.deptype IN ('a', 'i')
		UNION
		SELECT u.refobjid, ad.adrelid, ad.adnum
		FROM pg_catalog.pg_depend u
		JOIN pg_catalog.pg_attrdef ad ON ad.oid = u.objid
		WHERE u.classid = 'pg_catalog.pg_attrdef'::pg_catalog.regclass
			AND u.refclassid = 'pg_catalog.pg_class'::pg_catalog.regclass) d
	JOIN pg_catalog.pg_attribute a ON a.attrelid = d.rel AND a.attnum = d.att
	UNION
	SELECT f.seq, a.attrelid, a.attname, a.attinhcount > 0
	FROM f
	JOIN pg_catalog.pg_inherits i ON i.inhrelid = f.rel
	JOIN pg_catalog.pg_attribute a ON a.attrelid = i.inhparent AND a.attname = f.att AND NOT a.attisdropped
	WHERE f.inherited)
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	pg_catalog.format_type(s.seqtypid, NULL), s.seqmin, s.seqmax, s.seqincrement, s.seqcycle,
	v.hidden, CASE WHEN NOT v.hidden THEN pg_catalog.pg_sequence_last_value(c.oid::pg_catalog.regclass) END,
	COALESCE(fn.nspname::pg_catalog.text, ''), COALESCE(fc.relname::pg_catalog.text, ''), COALESCE(a.attname::pg_catalog.text, ''),
	COALESCE(pg_catalog.format_type(a.atttypid, NULL), '')
FROM pg_catalog.pg_sequence s
JOIN pg_catalog.pg_class c ON c.oid = s.seqrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
CROSS JOIN LATERAL (SELECT NOT pg_catalog.has_sequence_privilege(c.oid, 'SELECT, USAGE')
	OR c.relpersistence = 'u' AND pg_catalog.pg_is_in_recovery() AS hidden) v
LEFT JOIN f ON f.seq = c.oid AND NOT f.inherited
LEFT JOIN pg_catalog.pg_class fc ON fc.oid = f.rel
LEFT JOIN pg_catalog.pg_namespace fn ON fn.oid = fc.relnamespace
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = f.rel AND a.attname = f.att
WHERE c.relkind = 'S' AND c.relpersistence <> 't'`

// SequenceUsage returns the usage of the sequences f keeps, temporary ones
// left out, in schema and name order.
func (d *Database) SequenceUsage(ctx context.Context, f ObjectFilter) ([]*SequenceUsage, error) {
	where, args, err := f.clause(relationFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	type row struct {
		s SequenceUsage
		c SequenceColumn
	}
	rows, err := scanRows(ctx, q, fmt.Sprintf("read the sequence usage of database %q", d.Name), func(scan func(...any) error) (row, error) {
		var r row
		err := scan(&r.s.OID, &r.s.Schema, &r.s.Name, &r.s.Type, &r.s.MinValue, &r.s.MaxValue, &r.s.Increment, &r.s.Cycle,
			&r.s.Hidden, &r.s.LastValue, &r.c.Schema, &r.c.Table, &r.c.Column, &r.c.Type)
		return r, err
	}, sequenceUsageSelect+where+`
ORDER BY n.nspname, c.relname, fn.nspname, fc.relname, a.attnum`, args...)
	if err != nil {
		return nil, err
	}
	var out []*SequenceUsage
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].OID != r.s.OID {
			out = append(out, &r.s)
		}
		if r.c.Column != "" {
			last := out[len(out)-1]
			last.Columns = append(last.Columns, r.c)
		}
	}
	return out, nil
}

// DatabaseAge is one database's distance from transaction id wraparound, as
// Server.DatabaseAges lists it.
type DatabaseAge struct {
	OID  OID
	Name string

	// AllowConnections is false for a database nobody can connect to, such
	// as template0; autovacuum still freezes it.
	AllowConnections bool

	// XIDAge and MultiXactAge are the ages of the oldest ids the database
	// may hold. The server stops assigning transaction ids shortly before
	// one is 2^31 old. FreezeMaxAge and MultiXactFreezeMaxAge are the
	// settings autovacuum_freeze_max_age and
	// autovacuum_multixact_freeze_max_age, past which it vacuums whatever
	// holds them.
	XIDAge, MultiXactAge                int64
	FreezeMaxAge, MultiXactFreezeMaxAge int64
}

// DatabaseAges returns every database's ages, the oldest transaction id
// first. Any role may read it.
func (s *Server) DatabaseAges(ctx context.Context) ([]*DatabaseAge, error) {
	return scanRows(ctx, s.on(ctx), "read the ages of the databases", func(scan func(...any) error) (*DatabaseAge, error) {
		var a DatabaseAge
		err := scan(&a.OID, &a.Name, &a.AllowConnections, &a.XIDAge, &a.MultiXactAge, &a.FreezeMaxAge, &a.MultiXactFreezeMaxAge)
		return &a, err
	}, `SELECT d.oid, d.datname::pg_catalog.text, d.datallowconn,
	pg_catalog.age(d.datfrozenxid)::bigint, pg_catalog.mxid_age(d.datminmxid)::bigint,
	pg_catalog.current_setting('autovacuum_freeze_max_age')::bigint,
	pg_catalog.current_setting('autovacuum_multixact_freeze_max_age')::bigint
FROM pg_catalog.pg_database d
ORDER BY 4 DESC, 2`)
}

// PreparedTransaction is one transaction prepared for two-phase commit
// (PREPARE TRANSACTION) and not yet committed or rolled back: it holds its
// locks and holds back vacuum until it is, across restarts.
type PreparedTransaction struct {
	// GID is the identifier COMMIT PREPARED and ROLLBACK PREPARED take, from
	// a session in Database, as Owner or a superuser. XID is its transaction
	// id.
	GID             string
	XID             uint32
	Owner, Database string

	// PreparedAt is when it was prepared, SampledAt the server's time of the
	// read.
	PreparedAt, SampledAt time.Time
}

// PreparedTransactions returns the cluster's prepared transactions, the
// oldest first. Any role may read them.
func (s *Server) PreparedTransactions(ctx context.Context) ([]*PreparedTransaction, error) {
	return scanRows(ctx, s.on(ctx), "read the prepared transactions", func(scan func(...any) error) (*PreparedTransaction, error) {
		var p PreparedTransaction
		err := scan(&p.GID, &p.XID, &p.Owner, &p.Database, &p.PreparedAt, &p.SampledAt)
		return &p, err
	}, `SELECT p.gid, p.transaction, COALESCE(p.owner::pg_catalog.text, ''), COALESCE(p.database::pg_catalog.text, ''),
	p.prepared, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_prepared_xacts p
ORDER BY p.prepared, p.gid`)
}

// HBARule is one line of the client authentication files as they are now on
// disk — not necessarily as loaded: a file changed since the last reload, or
// one with an error, is not in force.
type HBARule struct {
	// File is the file's path (16, whose files may include others; "" before:
	// ServerInfo.HBAFile), Line the line in it.
	File string
	Line int

	// Type is local, host, hostssl, hostnossl, hostgssenc or hostnogssenc;
	// Databases and Users who it is for. Address is a host line's address,
	// name or keyword (all, samehost, samenet), Netmask its mask.
	Type             string
	Databases, Users []string
	Address, Netmask string

	// Method is the authentication method, Options its name=value options.
	Method  string
	Options []string

	// Error is why the line cannot be read, "" for a good one; the fields
	// above are then empty.
	Error string
}

func hbaRulesSelect(num int) string {
	return `SELECT COALESCE(` + colSince(num, PostgreSQL16, "h.file_name", "NULL::pg_catalog.text") + `, ''), COALESCE(h.line_number, 0),
	COALESCE(h.type, ''), COALESCE(h.database, '{}'), COALESCE(h.user_name, '{}'), COALESCE(h.address, ''), COALESCE(h.netmask, ''),
	COALESCE(h.auth_method, ''), COALESCE(h.options, '{}'), COALESCE(h.error, '')
FROM pg_catalog.pg_hba_file_rules h`
}

// HBARules returns the lines of pg_hba.conf and the files it includes, in
// the order the server tries them. Only a superuser may, or a role granted
// SELECT on pg_hba_file_rules and EXECUTE on its function.
func (s *Server) HBARules(ctx context.Context) ([]*HBARule, error) {
	return scanRows(ctx, s.on(ctx), "read the client authentication rules", func(scan func(...any) error) (*HBARule, error) {
		var h HBARule
		err := scan(&h.File, &h.Line, &h.Type, &h.Databases, &h.Users, &h.Address, &h.Netmask, &h.Method, &h.Options, &h.Error)
		return &h, err
	}, hbaRulesSelect(int(s.version)))
}

// PasswordKind is how a role's password is stored.
type PasswordKind string

const (
	PasswordNone  PasswordKind = ""      // no password
	PasswordMD5   PasswordKind = "md5"   // an MD5 hash, which is itself enough to log in
	PasswordSCRAM PasswordKind = "scram" // a SCRAM-SHA-256 verifier
)

// RolePassword is how one role's password is stored, never the password or
// its verifier.
type RolePassword struct {
	RoleOID  OID
	Role     string
	CanLogin bool
	Kind     PasswordKind
}

// RolePasswords returns how each role's password is stored, in name order.
// Only a superuser may read it.
func (s *Server) RolePasswords(ctx context.Context) ([]*RolePassword, error) {
	return scanRows(ctx, s.on(ctx), "read how the roles' passwords are stored", func(scan func(...any) error) (*RolePassword, error) {
		var p RolePassword
		err := scan(&p.RoleOID, &p.Role, &p.CanLogin, &p.Kind)
		return &p, err
	}, `SELECT a.oid, a.rolname::pg_catalog.text, a.rolcanlogin,
	CASE WHEN a.rolpassword IS NULL THEN '' WHEN pg_catalog.starts_with(a.rolpassword, 'md5') THEN 'md5' ELSE 'scram' END
FROM pg_catalog.pg_authid a
ORDER BY a.rolname`)
}
