package pgmo

// maintenance.go is the maintenance a DBA runs by hand or on a schedule:
// VACUUM, ANALYZE, REINDEX, CLUSTER and REPACK, on a whole database or on chosen
// relations (P6.6) — gosmo's database_maintenance.go and index management,
// PostgreSQL's way. REFRESH MATERIALIZED VIEW is MaterializedView.Refresh
// (view_write.go); a command's progress is Server.Progress (progress.go);
// the amcheck and pgstattuple reads are maintenance_check.go's.
//
// Each is a write: it goes through Database.exec, on the database's own
// session — VACUUM and REINDEX DATABASE act on the database they run in —
// so WithScript captures it. None reads anything back: a vacuum's effect
// is in the statistics (Database.TableStats), not on a handle. Every
// statement is sent once and never retried, and Server.Close cancels one
// still running (execOn).
//
// What PostgreSQL refuses in a transaction block is refused under
// InTransaction before anything is sent (refuseInTx): VACUUM, REINDEX
// DATABASE / SYSTEM / SCHEMA, any REINDEX or REPACK CONCURRENTLY, REPACK with
// ANALYZE, and CLUSTER or REPACK of the whole database. ANALYZE, REINDEX of one table or index and
// CLUSTER or REPACK of one table may run inside it — but not on a partitioned table, which the
// server refuses there (25001) and pgmo, holding only a name, cannot tell
// apart.
//
// VERBOSE is not offered: its report is INFO notices, which a write's
// statement does not return (Session collects them, session.go).

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// MaintenanceTarget is one relation a Database-wide VACUUM or ANALYZE
// names: a table, a materialized view, or (ANALYZE) a foreign table.
type MaintenanceTarget struct {
	Schema, Name string

	// Columns limit ANALYZE — or VACUUM with Analyze — to these columns;
	// nil is every column.
	Columns []string
}

// clause is the target as the statement names it: schema.name, then its
// column list. what is the operation, for a refusal.
func (t MaintenanceTarget) clause(what string) (string, error) {
	if err := checkQualified(what, t.Schema, t.Name); err != nil {
		return "", err
	}
	if err := requireNames("the columns", t.Columns); err != nil {
		return "", err
	}
	s := pgsql.QualifiedName(t.Schema, t.Name)
	if len(t.Columns) > 0 {
		s += " (" + identList(t.Columns) + ")"
	}
	return s, nil
}

// maintenanceStatement is verb, its parenthesized options and its targets,
// comma-separated; no targets is the whole database. what is the operation
// ("vacuum"), for a target's refusal.
func maintenanceStatement(verb, what string, options []string, targets []MaintenanceTarget) (string, error) {
	stmt := verb
	if len(options) > 0 {
		stmt += " (" + strings.Join(options, ", ") + ")"
	}
	for i, t := range targets {
		c, err := t.clause(what)
		if err != nil {
			return "", err
		}
		if i > 0 {
			stmt += ","
		}
		stmt += " " + c
	}
	return stmt, nil
}

// maintenanceOp is the operation verb on targets as an error names it:
// `vacuum app.t, app.u in database "app"`, or `vacuum database "app"`.
func (d *Database) maintenanceOp(verb string, targets []MaintenanceTarget) string {
	if len(targets) == 0 {
		return fmt.Sprintf("%s database %q", verb, d.Name)
	}
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = pgsql.QualifiedName(t.Schema, t.Name)
	}
	return fmt.Sprintf("%s %s in database %q", verb, strings.Join(names, ", "), d.Name)
}

// ============================================================
// VACUUM
// ============================================================

// IndexCleanup is VACUUM's INDEX_CLEANUP: whether it removes the dead
// entries from the indexes.
type IndexCleanup string

const (
	// IndexCleanupDefault sends nothing: the table's vacuum_index_cleanup
	// storage parameter decides, AUTO unless it is set.
	IndexCleanupDefault IndexCleanup = ""
	// IndexCleanupAuto lets VACUUM skip the indexes when few pages have
	// dead tuples.
	IndexCleanupAuto IndexCleanup = "AUTO"
	// IndexCleanupOn always vacuums the indexes.
	IndexCleanupOn IndexCleanup = "ON"
	// IndexCleanupOff never does: the fastest vacuum, for an emergency
	// against transaction ID wraparound; the dead index entries stay.
	IndexCleanupOff IndexCleanup = "OFF"
)

// maxVacuumParallel is the most parallel workers VACUUM accepts
// (PARALLEL), the server's MAX_PARALLEL_WORKER_LIMIT.
const maxVacuumParallel = 1024

// VacuumOptions are the choices of VACUUM. The zero value is a plain
// VACUUM: dead tuples removed, space kept for reuse, no statistics.
type VacuumOptions struct {
	// Full is FULL: the table is rewritten without its dead space and the
	// space given back to the operating system, under an ACCESS EXCLUSIVE
	// lock, needing room for the copy. It reports its progress as a
	// ClusterProgress.
	Full bool

	// Freeze is FREEZE: every tuple is frozen, as with
	// vacuum_freeze_min_age and vacuum_freeze_table_age at zero.
	Freeze bool

	// Analyze is ANALYZE: the planner's statistics are updated afterwards.
	// A target's Columns need it.
	Analyze bool

	// DisablePageSkipping is DISABLE_PAGE_SKIPPING: no page is skipped for
	// the visibility map, for when it is suspected wrong. Not with Full.
	DisablePageSkipping bool

	// SkipLocked is SKIP_LOCKED: a relation that cannot be locked at once
	// is skipped, with a warning, instead of waited for.
	SkipLocked bool

	// IndexCleanup is INDEX_CLEANUP; IndexCleanupDefault sends nothing.
	IndexCleanup IndexCleanup

	// ProcessToast is PROCESS_TOAST: false leaves the TOAST table out. nil
	// sends nothing (true). Full needs it true.
	ProcessToast *bool

	// Truncate is TRUNCATE: false keeps the empty pages at the table's end
	// instead of taking an ACCESS EXCLUSIVE lock to give them back. nil
	// sends nothing: the table's vacuum_truncate storage parameter decides.
	Truncate *bool

	// Parallel is PARALLEL n: up to n background workers vacuum and clean
	// up the indexes, 0 none; nil sends nothing, so the server picks from
	// the indexes and max_parallel_maintenance_workers. At most 1024; not
	// with Full.
	Parallel *int
}

// options is opts as VACUUM's option list, or the refusal of a combination
// the server rejects. No prefix: the caller names the operation.
func (o VacuumOptions) options(targets []MaintenanceTarget) ([]string, error) {
	switch {
	case o.Full && o.DisablePageSkipping:
		return nil, invalidf("FULL and DISABLE_PAGE_SKIPPING together; the server takes only one")
	case o.Full && o.Parallel != nil:
		return nil, invalidf("FULL with PARALLEL; VACUUM FULL is never parallel")
	case o.Full && o.ProcessToast != nil && !*o.ProcessToast:
		return nil, invalidf("FULL without PROCESS_TOAST; VACUUM FULL always processes the TOAST table")
	case o.Parallel != nil && (*o.Parallel < 0 || *o.Parallel > maxVacuumParallel):
		return nil, invalidf("PARALLEL %d: workers are 0 to %d", *o.Parallel, maxVacuumParallel)
	}
	switch o.IndexCleanup {
	case IndexCleanupDefault, IndexCleanupAuto, IndexCleanupOn, IndexCleanupOff:
	default:
		return nil, invalidf("INDEX_CLEANUP %q: want AUTO, ON or OFF", string(o.IndexCleanup))
	}
	if !o.Analyze {
		for _, t := range targets {
			if len(t.Columns) > 0 {
				return nil, invalidf("a column list for %s without ANALYZE; VACUUM takes columns only to analyze them",
					pgsql.QualifiedName(t.Schema, t.Name))
			}
		}
	}
	var opts []string
	for _, f := range []struct {
		on   bool
		name string
	}{{o.Full, "FULL"}, {o.Freeze, "FREEZE"}, {o.Analyze, "ANALYZE"},
		{o.DisablePageSkipping, "DISABLE_PAGE_SKIPPING"}, {o.SkipLocked, "SKIP_LOCKED"}} {
		if f.on {
			opts = append(opts, f.name)
		}
	}
	if o.IndexCleanup != IndexCleanupDefault {
		opts = append(opts, "INDEX_CLEANUP "+string(o.IndexCleanup))
	}
	if o.ProcessToast != nil {
		opts = append(opts, "PROCESS_TOAST "+strconv.FormatBool(*o.ProcessToast))
	}
	if o.Truncate != nil {
		opts = append(opts, "TRUNCATE "+strconv.FormatBool(*o.Truncate))
	}
	if o.Parallel != nil {
		opts = append(opts, "PARALLEL "+strconv.Itoa(*o.Parallel))
	}
	return opts, nil
}

// Vacuum vacuums targets in this database, or with none every relation in
// it the role may vacuum (VACUUM). It is refused inside InTransaction: the
// server runs it outside a transaction block only.
//
// The role must own each relation, or the database, or be a superuser (or,
// on 17 and later, hold MAINTAIN or pg_maintain); a relation it may not
// vacuum is skipped with a warning, not an error.
func (d *Database) Vacuum(ctx context.Context, opts VacuumOptions, targets ...MaintenanceTarget) error {
	return d.vacuum(ctx, d.maintenanceOp("vacuum", targets), opts, targets)
}

func (d *Database) vacuum(ctx context.Context, op string, opts VacuumOptions, targets []MaintenanceTarget) error {
	if err := refuseInTx(ctx, d.server, op); err != nil {
		return err
	}
	o, err := opts.options(targets)
	if err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	stmt, err := maintenanceStatement("VACUUM", "vacuum", o, targets)
	if err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	if err := d.exec(ctx, stmt); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

// ============================================================
// ANALYZE
// ============================================================

// AnalyzeOptions are the choices of ANALYZE.
type AnalyzeOptions struct {
	// SkipLocked is SKIP_LOCKED: a relation that cannot be locked at once
	// is skipped, with a warning, instead of waited for.
	SkipLocked bool
}

// Analyze collects the planner's statistics for targets in this database,
// or with none for every relation in it the role may analyze (ANALYZE). It
// may run inside InTransaction, where the statistics are kept or rolled
// back with it. Permissions are VACUUM's.
func (d *Database) Analyze(ctx context.Context, opts AnalyzeOptions, targets ...MaintenanceTarget) error {
	return d.analyze(ctx, d.maintenanceOp("analyze", targets), opts, targets)
}

func (d *Database) analyze(ctx context.Context, op string, opts AnalyzeOptions, targets []MaintenanceTarget) error {
	var o []string
	if opts.SkipLocked {
		o = append(o, "SKIP_LOCKED")
	}
	stmt, err := maintenanceStatement("ANALYZE", "analyze", o, targets)
	if err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	if err := d.exec(ctx, stmt); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

// ============================================================
// REINDEX
// ============================================================

// ReindexOptions are the choices of REINDEX.
type ReindexOptions struct {
	// Concurrently is CONCURRENTLY: each index is rebuilt beside the old
	// one without blocking writes, then swapped in — slower, and it leaves
	// an invalid index named …_ccnew behind if it fails. Refused inside
	// InTransaction, and for the system catalogs (ReindexSystem).
	Concurrently bool

	// Tablespace is TABLESPACE: the rebuilt indexes move there. "" keeps
	// each where it is.
	Tablespace string
}

// reindexStatement is REINDEX of kind ("TABLE", "INDEX", "SCHEMA",
// "DATABASE", "SYSTEM") name, quoted by the caller.
func reindexStatement(kind, name string, opts ReindexOptions) string {
	stmt := "REINDEX "
	if opts.Tablespace != "" {
		stmt += "(TABLESPACE " + pgsql.QuoteIdent(opts.Tablespace) + ") "
	}
	stmt += kind + " "
	if opts.Concurrently {
		stmt += "CONCURRENTLY "
	}
	return stmt + name
}

// reindex runs REINDEX of kind name as op, refused inside InTransaction
// when inTx is false or opts.Concurrently.
func (d *Database) reindex(ctx context.Context, op, kind, name string, opts ReindexOptions, inTx bool) error {
	if !inTx || opts.Concurrently {
		if err := refuseInTx(ctx, d.server, op); err != nil {
			return err
		}
	}
	if err := d.exec(ctx, reindexStatement(kind, name, opts)); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

// Reindex rebuilds every index in this database (REINDEX DATABASE). The
// server's scope differs by release: 15 includes the system catalogs
// (without Concurrently, which skips them), 16 and later never do —
// ReindexSystem rebuilds those. Refused inside InTransaction. The role
// must own the database or be a superuser (or, on 17 and later, hold
// pg_maintain).
func (d *Database) Reindex(ctx context.Context, opts ReindexOptions) error {
	return d.reindex(ctx, fmt.Sprintf("reindex database %q", d.Name), "DATABASE", pgsql.QuoteIdent(d.Name), opts, false)
}

// ReindexSystem rebuilds the indexes of this database's system catalogs,
// shared ones included (REINDEX SYSTEM). The server rebuilds them only
// in place, never concurrently or into another tablespace. Refused inside
// InTransaction.
func (d *Database) ReindexSystem(ctx context.Context) error {
	return d.reindex(ctx, fmt.Sprintf("reindex system catalogs of database %q", d.Name), "SYSTEM", pgsql.QuoteIdent(d.Name), ReindexOptions{}, false)
}

// ReindexSchema rebuilds every index in schema (REINDEX SCHEMA). Refused
// inside InTransaction.
func (d *Database) ReindexSchema(ctx context.Context, schema string, opts ReindexOptions) error {
	if schema == "" {
		return fmt.Errorf("pgmo: reindex schema: %w", ErrSchemaRequired)
	}
	return d.reindex(ctx, fmt.Sprintf("reindex schema %s in database %q", pgsql.QuoteIdent(schema), d.Name),
		"SCHEMA", pgsql.QuoteIdent(schema), opts, false)
}

// reindex is REINDEX TABLE of the relation — a materialized view is
// reindexed as TABLE — and its TOAST table's index.
func (r relationIndexes) reindex(ctx context.Context, opts ReindexOptions) error {
	op, err := r.op("reindex")
	if err != nil {
		return err
	}
	return r.db.reindex(ctx, op, "TABLE", pgsql.QualifiedName(r.schema, r.name), opts, true)
}

// reindexIndex is REINDEX INDEX of the relation's index name.
func (r relationIndexes) reindexIndex(ctx context.Context, name string, opts ReindexOptions) error {
	idx, op, err := r.index("reindex", name)
	if err != nil {
		return err
	}
	return r.db.reindex(ctx, op, "INDEX", idx, opts, true)
}

// ============================================================
// CLUSTER
// ============================================================

// ClusterOptions are the choices of CLUSTER on one relation.
type ClusterOptions struct {
	// Index is the index, in the relation's schema, whose order the
	// relation is rewritten in (USING); it is marked as the relation's
	// clustering index for later. "" takes the index marked by the last
	// CLUSTER, and the server refuses a relation with none.
	Index string
}

// cluster is CLUSTER of the relation, rewritten in index order under an
// ACCESS EXCLUSIVE lock.
func (r relationIndexes) cluster(ctx context.Context, opts ClusterOptions) error {
	op, err := r.op("cluster")
	if err != nil {
		return err
	}
	stmt := "CLUSTER " + pgsql.QualifiedName(r.schema, r.name)
	if opts.Index != "" {
		stmt += " USING " + pgsql.QuoteIdent(opts.Index)
	}
	if err := r.db.exec(ctx, stmt); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

// Cluster rewrites again every relation in this database that was
// clustered before, in its clustering index's order, as the role may
// (CLUSTER) — those it owns, or all for a superuser. Refused inside
// InTransaction.
func (d *Database) Cluster(ctx context.Context) error {
	op := fmt.Sprintf("cluster database %q", d.Name)
	if err := refuseInTx(ctx, d.server, op); err != nil {
		return err
	}
	if err := d.exec(ctx, "CLUSTER"); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

// ============================================================
// REPACK
// ============================================================

// RepackOptions are the choices of REPACK. The zero value rewrites in physical
// order, as VACUUM FULL does; Database.Repack takes UsingIndex alone.
type RepackOptions struct {
	// Analyze is ANALYZE: the planner's statistics are updated afterwards, of
	// Columns alone when given (which need it). The server refuses it for a
	// partitioned table; refused inside InTransaction.
	Analyze bool
	Columns []string

	// Concurrently is CONCURRENTLY: reads and writes go on while the copy is
	// made and the changes made meanwhile are applied to it, the ACCESS
	// EXCLUSIVE lock being taken only for the swap at the end. A transaction
	// whose snapshot is older than the REPACK then sees the table empty. It
	// uses a replication slot (max_repack_replication_slots), and the server
	// refuses it for a table with no index to identify a row by
	// (Table.IdentityIndex), an unlogged or a partitioned one or one not of
	// the heap access method, and a materialized view. Refused inside
	// InTransaction.
	Concurrently bool

	// UsingIndex is USING INDEX: the rows are rewritten in the order of the
	// index marked by the last CLUSTER or REPACK, and the server refuses a
	// relation with none.
	UsingIndex bool

	// Index is USING INDEX's index, in the relation's schema; it is marked as
	// the relation's clustering index for later. It implies UsingIndex.
	Index string
}

// repack runs REPACK of rel, the relation's qualified name or "" for the
// whole database, as op.
func (d *Database) repack(ctx context.Context, op, rel string, opts RepackOptions) error {
	if before(int(d.server.version), PostgreSQL19) {
		return refusalf(ErrUnsupportedVersion, "pgmo: %s: REPACK needs %s or later; the server is %s", op, PostgreSQL19, d.server.version)
	}
	if err := requireNames("the columns", opts.Columns); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	if len(opts.Columns) > 0 && !opts.Analyze {
		return invalidf("pgmo: %s: a column list without ANALYZE; REPACK takes columns only to analyze them", op)
	}
	if rel == "" || opts.Analyze || opts.Concurrently {
		if err := refuseInTx(ctx, d.server, op); err != nil {
			return err
		}
	}
	stmt := "REPACK"
	switch {
	case opts.Analyze && opts.Concurrently:
		stmt += " (ANALYZE, CONCURRENTLY)"
	case opts.Analyze:
		stmt += " (ANALYZE)"
	case opts.Concurrently:
		stmt += " (CONCURRENTLY)"
	}
	if rel != "" {
		stmt += " " + rel
	}
	if len(opts.Columns) > 0 {
		stmt += " (" + identList(opts.Columns) + ")"
	}
	if opts.UsingIndex || opts.Index != "" {
		stmt += " USING INDEX"
	}
	if opts.Index != "" {
		stmt += " " + pgsql.QuoteIdent(opts.Index)
	}
	if err := d.exec(ctx, stmt); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

// repack is REPACK of the relation.
func (r relationIndexes) repack(ctx context.Context, opts RepackOptions) error {
	op, err := r.op("repack")
	if err != nil {
		return err
	}
	return r.db.repack(ctx, op, pgsql.QualifiedName(r.schema, r.name), opts)
}

// Repack rewrites every table and materialized view of this database, the
// system catalogs included, each under an ACCESS EXCLUSIVE lock (REPACK); with
// UsingIndex only those clustered before, each in its clustering index's order
// (REPACK USING INDEX), as Cluster does. The server takes the other options
// for one relation only, so they are refused here. A relation the role may not
// maintain — its owner, a superuser, or a holder of MAINTAIN or pg_maintain
// may; owning the database is not enough — is skipped with a warning, or
// silently with UsingIndex. PostgreSQL 19 or later: ErrUnsupportedVersion
// before. Refused inside InTransaction.
func (d *Database) Repack(ctx context.Context, opts RepackOptions) error {
	op := fmt.Sprintf("repack database %q", d.Name)
	if opts.Analyze || opts.Concurrently || opts.Index != "" {
		return invalidf("pgmo: %s: ANALYZE, CONCURRENTLY and an index's name go with one relation, not a whole database", op)
	}
	return d.repack(ctx, op, "", opts)
}

// ============================================================
// The handles' forms
// ============================================================

// target is the table as a MaintenanceTarget, every column.
func (t *Table) target() []MaintenanceTarget {
	return []MaintenanceTarget{{Schema: t.Schema, Name: t.Name}}
}

// Vacuum vacuums the table, and its TOAST table unless opts says not
// (VACUUM), as Database.Vacuum does; a partitioned table's partitions are
// vacuumed. Refused inside InTransaction.
func (t *Table) Vacuum(ctx context.Context, opts VacuumOptions) error {
	if err := requireQualified("vacuum table", t.Schema, t.Name); err != nil {
		return err
	}
	return t.db.vacuum(ctx, "vacuum table "+t.QualifiedName(), opts, t.target())
}

// Analyze collects the table's statistics (ANALYZE), as Database.Analyze
// does; a partitioned table's are sampled from its partitions, which are
// analyzed too.
func (t *Table) Analyze(ctx context.Context, opts AnalyzeOptions) error {
	if err := requireQualified("analyze table", t.Schema, t.Name); err != nil {
		return err
	}
	return t.db.analyze(ctx, "analyze table "+t.QualifiedName(), opts, t.target())
}

// Reindex rebuilds every index of the table and of its TOAST table
// (REINDEX TABLE); a partitioned table's partitions' are rebuilt, outside
// InTransaction only. With Concurrently it is refused inside InTransaction.
func (t *Table) Reindex(ctx context.Context, opts ReindexOptions) error {
	return t.indexes().reindex(ctx, opts)
}

// ReindexIndex rebuilds the table's index name (REINDEX INDEX, in the
// table's schema). With Concurrently it is refused inside InTransaction.
func (t *Table) ReindexIndex(ctx context.Context, name string, opts ReindexOptions) error {
	return t.indexes().reindexIndex(ctx, name, opts)
}

// Cluster rewrites the table in the order of an index (CLUSTER … USING),
// as ClusterOptions says, giving its dead space back like VACUUM FULL. Not
// for a partitioned table inside InTransaction, which the server refuses.
func (t *Table) Cluster(ctx context.Context, opts ClusterOptions) error {
	return t.indexes().cluster(ctx, opts)
}

// Repack rewrites the table without its dead space (REPACK), under an ACCESS
// EXCLUSIVE lock unless opts.Concurrently, as RepackOptions says; a partitioned
// table's partitions are rewritten, outside InTransaction only. The server
// refuses a table with an invalid index, which VACUUM FULL takes. PostgreSQL 19
// or later — ErrUnsupportedVersion before — where it does the work of VACUUM
// FULL and CLUSTER.
func (t *Table) Repack(ctx context.Context, opts RepackOptions) error {
	return t.indexes().repack(ctx, opts)
}

// Vacuum vacuums the materialized view (VACUUM), as Table.Vacuum does.
// Refused inside InTransaction.
func (m *MaterializedView) Vacuum(ctx context.Context, opts VacuumOptions) error {
	if err := requireQualified("vacuum materialized view", m.Schema, m.Name); err != nil {
		return err
	}
	return m.db.vacuum(ctx, "vacuum materialized view "+m.QualifiedName(), opts,
		[]MaintenanceTarget{{Schema: m.Schema, Name: m.Name}})
}

// Analyze collects the materialized view's statistics (ANALYZE).
func (m *MaterializedView) Analyze(ctx context.Context, opts AnalyzeOptions) error {
	if err := requireQualified("analyze materialized view", m.Schema, m.Name); err != nil {
		return err
	}
	return m.db.analyze(ctx, "analyze materialized view "+m.QualifiedName(), opts,
		[]MaintenanceTarget{{Schema: m.Schema, Name: m.Name}})
}

// Reindex rebuilds every index of the materialized view (REINDEX TABLE,
// which takes one). With Concurrently it is refused inside InTransaction.
func (m *MaterializedView) Reindex(ctx context.Context, opts ReindexOptions) error {
	return m.indexes().reindex(ctx, opts)
}

// ReindexIndex rebuilds the materialized view's index name (REINDEX
// INDEX). With Concurrently it is refused inside InTransaction.
func (m *MaterializedView) ReindexIndex(ctx context.Context, name string, opts ReindexOptions) error {
	return m.indexes().reindexIndex(ctx, name, opts)
}

// Cluster rewrites the materialized view in the order of one of its
// indexes (CLUSTER … USING), as Table.Cluster does.
func (m *MaterializedView) Cluster(ctx context.Context, opts ClusterOptions) error {
	return m.indexes().cluster(ctx, opts)
}

// Repack rewrites the materialized view without its dead space (REPACK), as
// Table.Repack does; the server refuses Concurrently.
func (m *MaterializedView) Repack(ctx context.Context, opts RepackOptions) error {
	return m.indexes().repack(ctx, opts)
}
