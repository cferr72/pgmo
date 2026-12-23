package pgmo

// maintenance_check.go is what the contrib extensions pgstattuple and
// amcheck tell about a relation's storage (P6.6): pgstattuple's live, dead
// and free space of a table and a B-tree's density, measured by reading
// it; amcheck's verification of a B-tree index or a table's heap — gosmo's
// fragmentation reads and DBCC CHECKDB, PostgreSQL's way.
//
// Neither is part of the server: each is read only where CREATE EXTENSION
// installed it in the database read, in whatever schema it was created in,
// which every call reads first (installedExtension) and names its function
// by — never the session's search_path. A missing extension is
// ErrUnsupported naming what to run; Database.ExtensionByName answers
// beforehand whether it is there. amcheck's arguments follow its installed
// version, not the server's (extensionAtLeast): 1.3 on 15 and 16, 1.4 on
// 17, 1.5 on 18 when created there.
//
// Both read every page of the relation, with the I/O that costs, and need
// privileges a plain role lacks: pgstattuple a superuser or
// pg_stat_scan_tables, amcheck a superuser or an EXECUTE grant. The server
// refuses the others (42501, IsPermissionDenied). The relation is named by
// its qualified name, bound as text and cast to regclass, so it resolves
// exactly, and one that does not exist is the server's 42P01
// (IsUndefinedObject).

import (
	"context"
	"fmt"

	"github.com/radix29/pgmo/pgsql"
)

// installedExtensionQuery is the schema and version of an extension
// installed in the database read.
const installedExtensionQuery = `SELECT n.nspname::pg_catalog.text, x.extversion
FROM pg_catalog.pg_extension x
JOIN pg_catalog.pg_namespace n ON n.oid = x.extnamespace
WHERE x.extname = $1`

// installedExtension reads where extension name is installed on q, and its
// version; ErrUnsupported when it is not. what is the operation, for the
// error.
func installedExtension(ctx context.Context, q Querier, name, what string) (schema, version string, err error) {
	if err := queryRowScan(ctx, q, installedExtensionQuery, []any{name}, &schema, &version); err != nil {
		return "", "", rowErr(err, unsupportedf("pgmo: %s: the extension %s is not installed in this database (CREATE EXTENSION %s)",
			what, name, pgsql.QuoteIdent(name)), what)
	}
	return schema, version, nil
}

// relationArg is the SQL naming a relation passed as $n: text, cast to
// regclass by the server, so a quoted qualified name resolves exactly.
func relationArg(n int) string {
	return fmt.Sprintf("$%d::pg_catalog.text::pg_catalog.regclass", n)
}

// checkTarget refuses a relation without schema or name and returns the
// operation verb on it, as an error names it, in database d.
func (d *Database) checkTarget(verb, kind, schema, name string) (string, error) {
	if err := requireQualified(verb+" "+kind, schema, name); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s %s %s in database %q", verb, kind, pgsql.QualifiedName(schema, name), d.Name), nil
}

// ============================================================
// pgstattuple
// ============================================================

// measureTarget is the first half of every pgstattuple read of the relation
// schema.name: the connection to read on, the schema pgstattuple is
// installed in, and the operation verb on kind, as an error names it.
func (d *Database) measureTarget(ctx context.Context, verb, kind, schema, name string) (q Querier, ext, op string, err error) {
	if op, err = d.checkTarget(verb, kind, schema, name); err != nil {
		return nil, "", "", err
	}
	if q, err = d.server.onDatabase(ctx, d.Name); err != nil {
		return nil, "", "", err
	}
	if ext, _, err = installedExtension(ctx, q, "pgstattuple", op); err != nil {
		return nil, "", "", err
	}
	return q, ext, op, nil
}

// TupleStats is pgstattuple's exact measure of a relation's space, from
// reading every page: a table's, a materialized view's, a TOAST table's
// or an index's (an index's figures are its entries').
type TupleStats struct {
	// TableBytes is the relation's size.
	TableBytes int64

	// LiveTuples are the live tuples, LiveTupleBytes their total length
	// and LivePercent its share of TableBytes.
	LiveTuples, LiveTupleBytes int64
	LivePercent                float64

	// DeadTuples are the dead tuples VACUUM has not removed yet,
	// DeadTupleBytes and DeadPercent as the live ones'.
	DeadTuples, DeadTupleBytes int64
	DeadPercent                float64

	// FreeBytes is the free space, FreePercent its share of TableBytes.
	FreeBytes   int64
	FreePercent float64
}

// TupleStats measures the relation schema.name exactly (pgstattuple),
// reading every page of it under an ACCESS SHARE lock. Needs pgstattuple
// in this database.
func (d *Database) TupleStats(ctx context.Context, schema, name string) (*TupleStats, error) {
	q, ext, op, err := d.measureTarget(ctx, "measure", "relation", schema, name)
	if err != nil {
		return nil, err
	}
	var s TupleStats
	if err := queryRowScan(ctx, q, `SELECT s.table_len, s.tuple_count, s.tuple_len, s.tuple_percent,
	s.dead_tuple_count, s.dead_tuple_len, s.dead_tuple_percent, s.free_space, s.free_percent
FROM `+pgsql.QualifiedName(ext, "pgstattuple")+`(`+relationArg(1)+`) s`, []any{pgsql.QualifiedName(schema, name)},
		&s.TableBytes, &s.LiveTuples, &s.LiveTupleBytes, &s.LivePercent,
		&s.DeadTuples, &s.DeadTupleBytes, &s.DeadPercent, &s.FreeBytes, &s.FreePercent); err != nil {
		return nil, wrapRead(op, err)
	}
	return &s, nil
}

// ApproxTupleStats is pgstattuple_approx's estimate of a table's space:
// the pages the visibility map marks all-visible are not read but
// estimated from the free space map, so the live figures are estimates
// and the dead ones exact.
type ApproxTupleStats struct {
	// TableBytes is the table's size; ScannedPercent the share of it read
	// rather than estimated.
	TableBytes     int64
	ScannedPercent float64

	// LiveTuples, LiveTupleBytes and LivePercent are the live tuples, their
	// length and its share of TableBytes: estimates.
	LiveTuples, LiveTupleBytes int64
	LivePercent                float64

	// DeadTuples, DeadTupleBytes and DeadPercent are the dead tuples'.
	DeadTuples, DeadTupleBytes int64
	DeadPercent                float64

	// FreeBytes and FreePercent are the free space: an estimate.
	FreeBytes   int64
	FreePercent float64
}

// ApproxTupleStats estimates the space of the table or materialized view
// schema.name (pgstattuple_approx), much faster than TupleStats on a
// table mostly all-visible. Needs pgstattuple in this database.
func (d *Database) ApproxTupleStats(ctx context.Context, schema, name string) (*ApproxTupleStats, error) {
	q, ext, op, err := d.measureTarget(ctx, "estimate", "relation", schema, name)
	if err != nil {
		return nil, err
	}
	var s ApproxTupleStats
	if err := queryRowScan(ctx, q, `SELECT s.table_len, s.scanned_percent,
	s.approx_tuple_count, s.approx_tuple_len, s.approx_tuple_percent,
	s.dead_tuple_count, s.dead_tuple_len, s.dead_tuple_percent, s.approx_free_space, s.approx_free_percent
FROM `+pgsql.QualifiedName(ext, "pgstattuple_approx")+`(`+relationArg(1)+`) s`, []any{pgsql.QualifiedName(schema, name)},
		&s.TableBytes, &s.ScannedPercent, &s.LiveTuples, &s.LiveTupleBytes, &s.LivePercent,
		&s.DeadTuples, &s.DeadTupleBytes, &s.DeadPercent, &s.FreeBytes, &s.FreePercent); err != nil {
		return nil, wrapRead(op, err)
	}
	return &s, nil
}

// BTreeIndexStats is pgstatindex's measure of a B-tree index: its shape,
// and how full and how ordered its leaf pages are — what decides whether a
// REINDEX would shrink it.
type BTreeIndexStats struct {
	// Version is the B-tree's on-disk version; TreeLevel the root's level
	// (0 for a root that is a leaf); IndexBytes the index's size; RootBlock
	// the root page's block, 0 for an empty index.
	Version, TreeLevel int
	IndexBytes         int64
	RootBlock          int64

	// InternalPages, LeafPages, EmptyPages and DeletedPages count the pages
	// of each kind; the metapage is none of them.
	InternalPages, LeafPages, EmptyPages, DeletedPages int64

	// AvgLeafDensity is the leaf pages' mean fill percentage (NaN with no
	// leaf page); LeafFragmentation the percentage of leaf pages whose next
	// page is physically before them, which makes a range scan seek.
	AvgLeafDensity, LeafFragmentation float64
}

// BTreeIndexStats measures the B-tree index schema.name (pgstatindex),
// reading every page; the server refuses an index of another access
// method (42809). Needs pgstattuple in this database.
func (d *Database) BTreeIndexStats(ctx context.Context, schema, name string) (*BTreeIndexStats, error) {
	q, ext, op, err := d.measureTarget(ctx, "measure", "index", schema, name)
	if err != nil {
		return nil, err
	}
	var s BTreeIndexStats
	if err := queryRowScan(ctx, q, `SELECT s.version, s.tree_level, s.index_size, s.root_block_no,
	s.internal_pages, s.leaf_pages, s.empty_pages, s.deleted_pages, s.avg_leaf_density, s.leaf_fragmentation
FROM `+pgsql.QualifiedName(ext, "pgstatindex")+`(`+relationArg(1)+`) s`, []any{pgsql.QualifiedName(schema, name)},
		&s.Version, &s.TreeLevel, &s.IndexBytes, &s.RootBlock,
		&s.InternalPages, &s.LeafPages, &s.EmptyPages, &s.DeletedPages, &s.AvgLeafDensity, &s.LeafFragmentation); err != nil {
		return nil, wrapRead(op, err)
	}
	return &s, nil
}

// ============================================================
// amcheck
// ============================================================

// Corruption is one problem amcheck found. Finding one is not an error —
// the check did its job — so it is returned as a row.
type Corruption struct {
	// Block, Offset and Attribute locate it in a heap: the block, the line
	// pointer in it and the column; -1 where the problem has no such place
	// (one about the whole relation, or an index's).
	Block             int64
	Offset, Attribute int

	// Message is what is wrong; Detail the server's detail of an index's
	// problem ("" for a heap's).
	Message, Detail string
}

// corruptionCodes are the SQLSTATEs amcheck raises an index's corruption
// with: XX001 data_corrupted, XX002 index_corrupted.
var corruptionCodes = []string{"XX001", "XX002"}

// IndexCheckOptions are the choices of CheckIndex.
type IndexCheckOptions struct {
	// Parent checks with bt_index_parent_check instead of bt_index_check:
	// each parent page against its children too, which finds more but
	// takes a SHARE lock — writes to the table wait for it — and cannot run
	// on a standby.
	Parent bool

	// HeapAllIndexed also checks that every tuple of the table that should
	// be in the index is (heapallindexed), reading the whole table.
	HeapAllIndexed bool

	// RootDescend re-finds each leaf tuple from the root (rootdescend).
	// Parent only.
	RootDescend bool

	// CheckUnique checks that a unique index has no duplicate visible
	// entries (checkunique). Needs amcheck 1.4 (17 and later).
	CheckUnique bool
}

// CheckIndex verifies the B-tree index schema.name with amcheck, under an
// ACCESS SHARE lock (Parent: SHARE). It returns the corruption found —
// none for a sound index, else the first problem, where the check stops —
// and an error only when the check could not run: the server refuses an
// index of another access method (0A000). Inside InTransaction, a
// corruption found aborts the transaction, as the server's error it is.
//
// Needs amcheck 1.2 or later in this database: ErrUnsupportedVersion
// otherwise, and for CheckUnique before 1.4.
func (d *Database) CheckIndex(ctx context.Context, schema, name string, opts IndexCheckOptions) ([]Corruption, error) {
	op, err := d.checkTarget("check", "index", schema, name)
	if err != nil {
		return nil, err
	}
	if opts.RootDescend && !opts.Parent {
		return nil, invalidf("pgmo: %s: RootDescend without Parent; only bt_index_parent_check descends from the root", op)
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	ext, version, err := installedExtension(ctx, q, "amcheck", op)
	if err != nil {
		return nil, err
	}
	if !extensionAtLeast(version, "1.2") {
		return nil, refusalf(ErrUnsupportedVersion, "pgmo: %s: amcheck %s is older than 1.2 (ALTER EXTENSION amcheck UPDATE)", op, version)
	}
	if opts.CheckUnique && !extensionAtLeast(version, "1.4") {
		return nil, refusalf(ErrUnsupportedVersion, "pgmo: %s: checkunique needs amcheck 1.4 (PostgreSQL 17), this database has %s", op, version)
	}
	fn, args := "bt_index_check", []any{pgsql.QualifiedName(schema, name), opts.HeapAllIndexed}
	if opts.Parent {
		fn, args = "bt_index_parent_check", append(args, opts.RootDescend)
	}
	if opts.CheckUnique {
		args = append(args, true)
	}
	call := pgsql.QualifiedName(ext, fn) + "(" + relationArg(1)
	for i := 2; i <= len(args); i++ {
		call += fmt.Sprintf(", $%d", i)
	}
	var ok bool
	err = queryRowScan(ctx, q, `SELECT true FROM `+call+`) c`, args, &ok)
	if pe, found := AsPgError(err); found && hasSQLState(err, corruptionCodes...) {
		return []Corruption{{Block: -1, Offset: -1, Attribute: -1, Message: pe.Message, Detail: pe.Detail}}, nil
	}
	if err != nil {
		return nil, wrapRead(op, err)
	}
	return nil, nil
}

// HeapCheckSkip is which pages CheckHeap skips.
type HeapCheckSkip string

const (
	// HeapCheckSkipNone checks every page.
	HeapCheckSkipNone HeapCheckSkip = ""
	// HeapCheckSkipAllVisible skips the pages the visibility map marks
	// all-visible.
	HeapCheckSkipAllVisible HeapCheckSkip = "all-visible"
	// HeapCheckSkipAllFrozen skips the pages it marks all-frozen.
	HeapCheckSkipAllFrozen HeapCheckSkip = "all-frozen"
)

// HeapCheckOptions are the choices of CheckHeap.
type HeapCheckOptions struct {
	// CheckToast also checks the TOAST table's values the heap points to
	// (check_toast).
	CheckToast bool

	// OnErrorStop stops at the end of the first page with corruption
	// (on_error_stop).
	OnErrorStop bool

	// Skip is which pages to skip (skip); HeapCheckSkipNone checks all.
	Skip HeapCheckSkip
}

// CheckHeap verifies the heap of the table, materialized view or TOAST
// table schema.name with amcheck (verify_heapam), under an ACCESS SHARE
// lock, and returns every corruption found — none for a sound heap, the
// error alone for a page the server cannot read.
//
// Needs amcheck 1.3 or later in this database: ErrUnsupportedVersion
// otherwise.
func (d *Database) CheckHeap(ctx context.Context, schema, name string, opts HeapCheckOptions) ([]Corruption, error) {
	op, err := d.checkTarget("check", "relation", schema, name)
	if err != nil {
		return nil, err
	}
	skip := "none"
	switch opts.Skip {
	case HeapCheckSkipNone:
	case HeapCheckSkipAllVisible, HeapCheckSkipAllFrozen:
		skip = string(opts.Skip)
	default:
		return nil, invalidf("pgmo: %s: skip %q: want all-visible or all-frozen", op, string(opts.Skip))
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	ext, version, err := installedExtension(ctx, q, "amcheck", op)
	if err != nil {
		return nil, err
	}
	if !extensionAtLeast(version, "1.3") {
		return nil, refusalf(ErrUnsupportedVersion, "pgmo: %s: verify_heapam needs amcheck 1.3, this database has %s (ALTER EXTENSION amcheck UPDATE)", op, version)
	}
	found, err := scanRows(ctx, q, op, func(scan func(...any) error) (Corruption, error) {
		var c Corruption
		err := scan(&c.Block, &c.Offset, &c.Attribute, &c.Message)
		return c, err
	}, `SELECT COALESCE(v.blkno, -1), COALESCE(v.offnum, -1), COALESCE(v.attnum, -1), COALESCE(v.msg, '')
FROM `+pgsql.QualifiedName(ext, "verify_heapam")+`(`+relationArg(1)+`, $2, $3, $4) v`,
		pgsql.QualifiedName(schema, name), opts.OnErrorStop, opts.CheckToast, skip)
	if pe, ok := AsPgError(err); ok && hasSQLState(err, corruptionCodes...) {
		// A page the server could not read at all (a failed checksum, a torn
		// header) ends the function with an error, not a row.
		return []Corruption{{Block: -1, Offset: -1, Attribute: -1, Message: pe.Message, Detail: pe.Detail}}, nil
	}
	if err != nil {
		return nil, err
	}
	return found, nil
}

// ============================================================
// What there is to check
// ============================================================

// StorageRelation is one relation CheckHeap, or CheckIndex and
// BTreeIndexStats, can read.
type StorageRelation struct {
	OID          OID
	Schema, Name string

	// Kind is a table's, a materialized view's, a TOAST table's
	// (CheckHeap's) or an index's (a B-tree: CheckIndex's and
	// BTreeIndexStats'). Table is an index's table, in the same schema; ""
	// for the others.
	Kind  RelationKind
	Table string

	// Pages is the server's estimate of the relation's pages (relpages), as
	// of its last VACUUM, ANALYZE or CREATE INDEX: 0 before any. Its actual
	// size is not read: that would wait for whoever holds an ACCESS
	// EXCLUSIVE lock on any relation listed.
	Pages int64
}

// storageRelationsSelect is StorageRelations' read, ready for a filter's
// " AND …" terms.
const storageRelationsSelect = `SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	c.relkind::pg_catalog.text, COALESCE(t.relname::pg_catalog.text, ''),
	c.relpages::pg_catalog.int8
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_am a ON a.oid = c.relam
LEFT JOIN pg_catalog.pg_index i ON i.indexrelid = c.oid
LEFT JOIN pg_catalog.pg_class t ON t.oid = i.indrelid
WHERE (c.relkind IN ('r', 'm', 't') AND a.amname = 'heap'
	OR c.relkind = 'i' AND a.amname = 'btree' AND i.indisvalid AND i.indisready AND i.indislive)
	AND c.relpersistence <> 't'
	AND NOT (c.relpersistence = 'u' AND pg_catalog.pg_is_in_recovery())`

// StorageRelations returns the database's relations f keeps that CheckHeap,
// or CheckIndex and BTreeIndexStats, can read — a whole-database check's
// work list, as pg_amcheck builds its own: the heaps (tables, partitions,
// materialized views, TOAST tables) and the valid B-tree indexes, system
// catalogs included unless f leaves them out. Left out are what those reads
// refuse or cannot see: partitioned tables and indexes (their partitions are
// listed), other access methods, an index a failed CREATE INDEX CONCURRENTLY
// left invalid, temporary relations, and on a standby unlogged ones. It
// needs no extension and locks none of them, and any role may read it. In schema and name order;
// the filter's Name compares the index's own name.
func (d *Database) StorageRelations(ctx context.Context, f ObjectFilter) ([]*StorageRelation, error) {
	where, args, err := f.clause(relationFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("read the storage relations of database %q", d.Name), func(scan func(...any) error) (*StorageRelation, error) {
		var r StorageRelation
		err := scan(&r.OID, &r.Schema, &r.Name, &r.Kind, &r.Table, &r.Pages)
		return &r, err
	}, storageRelationsSelect+where+`
ORDER BY n.nspname, c.relname`, args...)
}
