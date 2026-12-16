package pgmo

// column_statistics.go reads what ANALYZE gathered on a table or
// materialized view — the planner's statistics, as against the cumulative
// counters of relation_stats.go: each column's (pg_stats) and each extended
// statistics object's (pg_stats_ext). P5.2/P6.2, for the statistics SSMS
// lists under a table and gossms's `object stats` reads.
//
// Both views hide what the role may not read, and say nothing of it: pg_stats
// a column without SELECT on it, pg_stats_ext every object of a table whose
// owner the role is not a member of; both every row of a table whose row
// security applies to the role. So each read starts from the catalog — every
// column, every statistics object — and reports Visible alongside, which
// tells "never analyzed" from "hidden".

import "context"

// ColumnStatistics is one column's statistics, a row of pg_stats with the
// column's own target. A column with none — never analyzed, or hidden — is
// one ColumnStatistics with Analyzed false; a table with inheritance
// children (or a partitioned table's own) may have two, Inherited false and
// true: ANALYZE gathers the parent alone and the parent with its children.
type ColumnStatistics struct {
	// Number and Column are the column's attnum and name.
	Number int
	Column string

	// StatisticsTarget is ALTER TABLE … SET STATISTICS's value, -1 for the
	// default (default_statistics_target).
	StatisticsTarget int

	// Visible is whether the role may read the column's statistics: SELECT
	// on the column, and no row security applying to it. Analyzed is false
	// whenever it is not.
	Visible bool

	// Analyzed is whether pg_stats has a row; the fields below are zero
	// without one. Inherited marks the statistics of the table with its
	// inheritance children.
	Analyzed  bool
	Inherited bool

	// NullFraction is the fraction of rows that are NULL; AvgWidth the mean
	// width in bytes of the non-null values. The fractions are pg_stats'
	// real (float4), kept at that precision.
	NullFraction float32
	AvgWidth     int

	// DistinctValues is n_distinct: above zero the estimated count of
	// distinct values, below zero minus its fraction of the rows (-1: all
	// distinct).
	DistinctValues float32

	// Correlation is the physical order's correlation with the logical, -1
	// to 1; HasCorrelation is false when ANALYZE computed none (a type
	// with no ordering, or every value common).
	Correlation    float32
	HasCorrelation bool

	// CommonValues counts the most-common-values list, HistogramBounds the
	// histogram's bounds; zero for none.
	CommonValues, HistogramBounds int
}

// columnStatisticsQuery reads the statistics of every column of the
// relation $1 in attnum order, the parent's alone before the inherited.
// pg_stats keys by names, which identify a column. Its visibility test is
// the view's own (has_column_privilege, row_security_active), checked on
// 15 and 18.
const columnStatisticsQuery = `SELECT a.attnum, a.attname::pg_catalog.text, COALESCE(a.attstattarget::pg_catalog.int4, -1),
	pg_catalog.has_column_privilege(c.oid, a.attnum, 'SELECT')
		AND (NOT c.relrowsecurity OR NOT pg_catalog.row_security_active(c.oid)),
	s.inherited IS NOT NULL, COALESCE(s.inherited, false),
	COALESCE(s.null_frac, 0), COALESCE(s.avg_width, 0), COALESCE(s.n_distinct, 0), s.correlation,
	COALESCE(pg_catalog.array_length(s.most_common_freqs, 1), 0),
	COALESCE(pg_catalog.array_length(s.histogram_bounds, 1), 0)
FROM pg_catalog.pg_attribute a
JOIN pg_catalog.pg_class c ON c.oid = a.attrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_stats s ON s.schemaname = n.nspname AND s.tablename = c.relname AND s.attname = a.attname
WHERE a.attrelid = $1 AND a.attnum > 0 AND NOT a.attisdropped
ORDER BY a.attnum, s.inherited`

// scanColumnStatistics builds a *ColumnStatistics from one
// columnStatisticsQuery row.
func scanColumnStatistics(scan func(...any) error) (*ColumnStatistics, error) {
	x := &ColumnStatistics{}
	var corr *float32
	if err := scan(&x.Number, &x.Column, &x.StatisticsTarget, &x.Visible, &x.Analyzed, &x.Inherited,
		&x.NullFraction, &x.AvgWidth, &x.DistinctValues, &corr, &x.CommonValues, &x.HistogramBounds); err != nil {
		return nil, err
	}
	if corr != nil {
		x.Correlation, x.HasCorrelation = *corr, true
	}
	return x, nil
}

// ColumnStatistics reads the statistics of the table's columns in column
// order (ColumnStatistics' doc: one per column, two where ANALYZE gathered
// the table with its children too). Any role may call it; what it may not
// see reads Visible false. A TableRef is refused (ErrHandleNotLoaded).
func (t *Table) ColumnStatistics(ctx context.Context) ([]*ColumnStatistics, error) {
	if err := t.requireLoaded("read column statistics of table"); err != nil {
		return nil, err
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, "read column statistics of table "+t.QualifiedName(), scanColumnStatistics,
		columnStatisticsQuery, t.OID)
}

// ColumnStatistics reads the statistics of the materialized view's
// columns, as Table.ColumnStatistics does. A MaterializedViewRef is
// refused (ErrHandleNotLoaded).
func (m *MaterializedView) ColumnStatistics(ctx context.Context) ([]*ColumnStatistics, error) {
	if err := m.requireLoaded("read column statistics of materialized view"); err != nil {
		return nil, err
	}
	q, err := m.db.server.onDatabase(ctx, m.db.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, "read column statistics of materialized view "+m.QualifiedName(), scanColumnStatistics,
		columnStatisticsQuery, m.OID)
}

// ExtendedStatistics is what ANALYZE gathered for one extended statistics
// object (StatisticsObject), a row of pg_stats_ext. An object with none —
// never analyzed, or hidden — is one ExtendedStatistics with Built false;
// one on a table with inheritance children may have two, as
// ColumnStatistics.
type ExtendedStatistics struct {
	// OID, Schema and Name are the statistics object's.
	OID          OID
	Schema, Name string

	// Visible is whether the role may read its statistics: a member of the
	// table owner's role, and no row security applying to it. Built is
	// false whenever it is not.
	Visible bool

	// Built is whether pg_stats_ext has a row: ANALYZE gathered the object.
	// Inherited as ColumnStatistics'.
	Built     bool
	Inherited bool

	// NDistinct and Dependencies are the pg_ndistinct and
	// pg_dependencies values as the server prints them — keyed by column
	// numbers, {"2, 3": 30} — empty when the object gathers neither or
	// they are not built.
	NDistinct    string
	Dependencies string

	// CommonValues counts the most-common-values list of the column
	// combinations, zero for none. Expression statistics are
	// pg_stats_ext_exprs', not read here.
	CommonValues int
}

// extendedStatisticsQuery reads the statistics of every statistics object
// on the relation $1, by schema then name, the parent's alone before the
// inherited. The visibility test is pg_stats_ext's own (pg_has_role on the
// owner, row_security_active), checked on 15 and 18.
const extendedStatisticsQuery = `SELECT s.oid, sn.nspname::pg_catalog.text, s.stxname::pg_catalog.text,
	pg_catalog.pg_has_role(c.relowner, 'USAGE')
		AND (NOT c.relrowsecurity OR NOT pg_catalog.row_security_active(c.oid)),
	e.inherited IS NOT NULL, COALESCE(e.inherited, false),
	COALESCE(e.n_distinct::pg_catalog.text, ''), COALESCE(e.dependencies::pg_catalog.text, ''),
	COALESCE(pg_catalog.array_length(e.most_common_freqs, 1), 0)
FROM pg_catalog.pg_statistic_ext s
JOIN pg_catalog.pg_class c ON c.oid = s.stxrelid
JOIN pg_catalog.pg_namespace sn ON sn.oid = s.stxnamespace
LEFT JOIN pg_catalog.pg_stats_ext e ON e.statistics_schemaname = sn.nspname AND e.statistics_name = s.stxname
WHERE s.stxrelid = $1
ORDER BY sn.nspname, s.stxname, e.inherited`

// scanExtendedStatistics builds an *ExtendedStatistics from one
// extendedStatisticsQuery row.
func scanExtendedStatistics(scan func(...any) error) (*ExtendedStatistics, error) {
	x := &ExtendedStatistics{}
	return x, scan(&x.OID, &x.Schema, &x.Name, &x.Visible, &x.Built, &x.Inherited,
		&x.NDistinct, &x.Dependencies, &x.CommonValues)
}

// ExtendedStatistics reads what ANALYZE gathered for the table's extended
// statistics objects, in StatisticsObjects' order (ExtendedStatistics'
// doc: one per object, two where it gathered the table with its children
// too). Any role may call it; what it may not see reads Visible false. A
// TableRef is refused (ErrHandleNotLoaded).
func (t *Table) ExtendedStatistics(ctx context.Context) ([]*ExtendedStatistics, error) {
	if err := t.requireLoaded("read extended statistics of table"); err != nil {
		return nil, err
	}
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, "read extended statistics of table "+t.QualifiedName(), scanExtendedStatistics,
		extendedStatisticsQuery, t.OID)
}

// ExtendedStatistics reads what ANALYZE gathered for the materialized
// view's extended statistics objects, as Table.ExtendedStatistics does. A
// MaterializedViewRef is refused (ErrHandleNotLoaded).
func (m *MaterializedView) ExtendedStatistics(ctx context.Context) ([]*ExtendedStatistics, error) {
	if err := m.requireLoaded("read extended statistics of materialized view"); err != nil {
		return nil, err
	}
	q, err := m.db.server.onDatabase(ctx, m.db.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, "read extended statistics of materialized view "+m.QualifiedName(), scanExtendedStatistics,
		extendedStatisticsQuery, m.OID)
}
