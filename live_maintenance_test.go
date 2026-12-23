//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/radix29/pgmo/pgsql"
)

// TestLiveMaintenance runs P6.6's maintenance in a throwaway database:
// VACUUM (every option, the dead tuples gone as pgstattuple measures them),
// ANALYZE (pg_stats filled), REINDEX in each form (the index's file
// replaced), CLUSTER (the clustering index marked, then reused), the
// refusals inside InTransaction and what runs there; then the pgstattuple
// measures and amcheck's checks — a sound index and heap, a corrupt index
// (an operator class whose comparison is reversed after the build) found
// and returned as a row, and the gates on amcheck's installed version.
func TestLiveMaintenance(t *testing.T) {
	admin, ctx, done := liveDBTimeout(t, 3*time.Minute)
	t.Cleanup(done)
	q := pgsql.QuoteIdent
	db := fmt.Sprintf(`pgmo_live_maint_%d "DB"`, time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+q(db)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+q(db)+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database: %v", err)
		}
	})
	conn := liveScratchConn(t, ctx, db)
	for _, stmt := range []string{
		`CREATE SCHEMA "M s"`,
		`CREATE SCHEMA "ext tools"`,
		`CREATE EXTENSION amcheck SCHEMA "ext tools"`,
		`CREATE EXTENSION pgstattuple SCHEMA "ext tools"`,
		`CREATE TABLE "M s"."T" (a integer PRIMARY KEY, b text NOT NULL)`,
		`ALTER TABLE "M s"."T" SET (autovacuum_enabled = off)`,
		`INSERT INTO "M s"."T" SELECT g, pg_catalog.repeat('x', 100) FROM pg_catalog.generate_series(1, 5000) g`,
		`CREATE INDEX t_b ON "M s"."T" USING hash (b)`,
		`DELETE FROM "M s"."T" WHERE a % 2 = 0`,
		`CREATE MATERIALIZED VIEW "M s".mv AS SELECT a FROM "M s"."T"`,
		`CREATE UNIQUE INDEX mv_a ON "M s".mv (a)`,
		// The index to corrupt: its comparison is reversed after the REINDEX
		// tests, which would otherwise rebuild it in the new order.
		`CREATE TABLE "M s".bad (a integer)`,
		`INSERT INTO "M s".bad SELECT pg_catalog.generate_series(1, 1000)`,
		`CREATE FUNCTION "M s".cmp(integer, integer) RETURNS integer LANGUAGE sql IMMUTABLE
		   AS 'SELECT CASE WHEN $1 < $2 THEN -1 WHEN $1 > $2 THEN 1 ELSE 0 END'`,
		`CREATE OPERATOR CLASS "M s".bad_ops FOR TYPE integer USING btree AS
		   OPERATOR 1 <, OPERATOR 2 <=, OPERATOR 3 =, OPERATOR 4 >=, OPERATOR 5 >, FUNCTION 1 "M s".cmp(integer, integer)`,
		`CREATE INDEX bad_a ON "M s".bad (a "M s".bad_ops)`,
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	// The amcheck gates are function arguments; hold them to this database's
	// installed version, which the lab's own database lacks.
	if n := checkExtensionGates(t, ctx, conn); n == 0 {
		t.Error("no extension gate checked")
	}

	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, Database: "postgres", ApplicationName: "pgmo - live maintenance"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	d := s.DatabaseRef(db)
	tb := d.TableRef("M s", "T")
	mv := d.MaterializedViewRef("M s", "mv")
	ok := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	scalar := func(sql string, dest any) {
		t.Helper()
		if err := conn.QueryRow(ctx, sql).Scan(dest); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	filenode := func(rel string) (n int64) {
		t.Helper()
		scalar("SELECT pg_catalog.pg_relation_filenode('"+rel+"')::bigint", &n)
		return n
	}

	// pgstattuple measures the half left; VACUUM leaves no dead tuple
	// (page pruning has already removed most) and fills the visibility
	// map, which no vacuum had (autovacuum is off for the table).
	allVisible := func() (n int) {
		t.Helper()
		scalar(`SELECT relallvisible FROM pg_catalog.pg_class WHERE oid = '"M s"."T"'::pg_catalog.regclass`, &n)
		return n
	}
	ts, err := d.TupleStats(ctx, "M s", "T")
	ok("tuple stats", err)
	if ts.LiveTuples != 2500 || ts.TableBytes == 0 || allVisible() != 0 {
		t.Errorf("before vacuum: %+v", *ts)
	}
	ok("vacuum table", tb.Vacuum(ctx, VacuumOptions{Freeze: true, Analyze: true, SkipLocked: true, DisablePageSkipping: true,
		IndexCleanup: IndexCleanupOn, ProcessToast: new(true), Truncate: new(false), Parallel: new(2)}))
	ts, err = d.TupleStats(ctx, "M s", "T")
	ok("tuple stats", err)
	if ts.LiveTuples != 2500 || ts.DeadTuples != 0 || allVisible() == 0 {
		t.Errorf("after vacuum: %+v", *ts)
	}
	as, err := d.ApproxTupleStats(ctx, "M s", "T")
	ok("approx tuple stats", err)
	if as.TableBytes != ts.TableBytes || as.LiveTuples == 0 {
		t.Errorf("approx: %+v", *as)
	}
	ok("vacuum columns", d.Vacuum(ctx, VacuumOptions{Analyze: true, IndexCleanup: IndexCleanupAuto},
		MaintenanceTarget{Schema: "M s", Name: "T", Columns: []string{"b"}}, MaintenanceTarget{Schema: "M s", Name: "mv"}))
	ok("vacuum database", d.Vacuum(ctx, VacuumOptions{}))
	ok("vacuum full matview", mv.Vacuum(ctx, VacuumOptions{Full: true}))
	before := filenode(`"M s"."T"`)
	ok("vacuum full", tb.Vacuum(ctx, VacuumOptions{Full: true, Freeze: true}))
	if filenode(`"M s"."T"`) == before {
		t.Error("VACUUM FULL did not rewrite the table")
	}

	// ANALYZE fills pg_stats.
	ok("analyze", d.Analyze(ctx, AnalyzeOptions{SkipLocked: true}, MaintenanceTarget{Schema: "M s", Name: "bad", Columns: []string{"a"}}))
	var n int
	scalar(`SELECT pg_catalog.count(*)::integer FROM pg_catalog.pg_stats WHERE schemaname = 'M s' AND tablename = 'bad'`, &n)
	if n != 1 {
		t.Errorf("pg_stats has %d rows for bad, want its column a", n)
	}
	ok("analyze table", tb.Analyze(ctx, AnalyzeOptions{}))
	ok("analyze matview", mv.Analyze(ctx, AnalyzeOptions{}))
	ok("analyze database", d.Analyze(ctx, AnalyzeOptions{}))

	// REINDEX replaces the index's file, in every form.
	for _, c := range []struct {
		what  string
		index string
		run   func() error
	}{
		{"reindex table", `"M s"."T_pkey"`, func() error { return tb.Reindex(ctx, ReindexOptions{}) }},
		{"reindex table concurrently", `"M s"."T_pkey"`, func() error { return tb.Reindex(ctx, ReindexOptions{Concurrently: true}) }},
		{"reindex index", `"M s".t_b`, func() error { return tb.ReindexIndex(ctx, "t_b", ReindexOptions{Tablespace: "pg_default"}) }},
		{"reindex index concurrently", `"M s"."T_pkey"`, func() error {
			return tb.ReindexIndex(ctx, "T_pkey", ReindexOptions{Concurrently: true})
		}},
		{"reindex matview", `"M s".mv_a`, func() error { return mv.Reindex(ctx, ReindexOptions{}) }},
		{"reindex matview index concurrently", `"M s".mv_a`, func() error {
			return mv.ReindexIndex(ctx, "mv_a", ReindexOptions{Concurrently: true})
		}},
		{"reindex schema", `"M s"."T_pkey"`, func() error { return d.ReindexSchema(ctx, "M s", ReindexOptions{}) }},
		{"reindex schema concurrently", `"M s"."T_pkey"`, func() error {
			return d.ReindexSchema(ctx, "M s", ReindexOptions{Concurrently: true, Tablespace: "pg_default"})
		}},
		{"reindex database", `"M s"."T_pkey"`, func() error { return d.Reindex(ctx, ReindexOptions{}) }},
		{"reindex system", "pg_catalog.pg_class_oid_index", func() error { return d.ReindexSystem(ctx) }},
	} {
		before := filenode(c.index)
		ok(c.what, c.run())
		if filenode(c.index) == before {
			t.Errorf("%s: %s kept its file", c.what, c.index)
		}
	}

	// CLUSTER marks its index and reuses it.
	ok("cluster using", tb.Cluster(ctx, ClusterOptions{Index: "T_pkey"}))
	var clustered bool
	scalar(`SELECT indisclustered FROM pg_catalog.pg_index WHERE indexrelid = '"M s"."T_pkey"'::pg_catalog.regclass`, &clustered)
	if !clustered {
		t.Error("CLUSTER … USING did not mark the index")
	}
	ok("cluster again", tb.Cluster(ctx, ClusterOptions{}))
	ok("cluster matview", mv.Cluster(ctx, ClusterOptions{Index: "mv_a"}))
	ok("cluster database", d.Cluster(ctx))
	noIndex := d.TableRef("M s", "bad").Cluster(ctx, ClusterOptions{})
	if pgErrCode(noIndex) != "42704" {
		t.Errorf("cluster with no clustering index: %v, want 42704", noIndex)
	}

	// Inside InTransaction, on a Server bound to the database: VACUUM and
	// REINDEX CONCURRENTLY refused before sending, ANALYZE, REINDEX TABLE
	// and CLUSTER of a table run.
	ts2, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, Database: db, ApplicationName: "pgmo - live maintenance (tx)"})
	ok("connect to the database", err)
	t.Cleanup(ts2.Close)
	d2 := ts2.DatabaseRef(db)
	tb2 := d2.TableRef("M s", "T")
	boom := errors.New("roll back")
	err = ts2.InTransaction(ctx, func(ctx context.Context) error {
		for what, err := range map[string]error{
			"vacuum":                  func() error { return tb2.Vacuum(ctx, VacuumOptions{}) }(),
			"reindex concurrently":    func() error { return tb2.Reindex(ctx, ReindexOptions{Concurrently: true}) }(),
			"reindex database":        func() error { return d2.Reindex(ctx, ReindexOptions{}) }(),
			"cluster every clustered": func() error { return d2.Cluster(ctx) }(),
		} {
			if !errors.Is(err, ErrUnsupported) {
				return fmt.Errorf("%s in a transaction: %v", what, err)
			}
		}
		return errors.Join(tb2.Analyze(ctx, AnalyzeOptions{}), tb2.Reindex(ctx, ReindexOptions{}),
			tb2.ReindexIndex(ctx, "t_b", ReindexOptions{}), tb2.Cluster(ctx, ClusterOptions{}), boom)
	})
	if !errors.Is(err, boom) || err.Error() != boom.Error() {
		t.Errorf("InTransaction: %v, want only the rollback", err)
	}

	// The measures and checks of a sound index and heap.
	bs, err := d.BTreeIndexStats(ctx, "M s", "T_pkey")
	ok("btree stats", err)
	if bs.Version < 4 || bs.LeafPages == 0 || bs.IndexBytes == 0 {
		t.Errorf("btree stats: %+v", *bs)
	}
	if _, err := d.BTreeIndexStats(ctx, "M s", "t_b"); pgErrCode(err) != "42809" {
		t.Errorf("btree stats of a hash index: %v, want 42809", err)
	}
	if _, err := d.TupleStats(ctx, "M s", "nope"); !IsUndefinedObject(err) {
		t.Errorf("tuple stats of a missing relation: %v", err)
	}
	var version string
	scalar(`SELECT extversion FROM pg_catalog.pg_extension WHERE extname = 'amcheck'`, &version)
	for _, o := range []IndexCheckOptions{{}, {HeapAllIndexed: true}, {Parent: true}, {Parent: true, HeapAllIndexed: true, RootDescend: true}} {
		found, err := d.CheckIndex(ctx, "M s", "T_pkey", o)
		if err != nil || len(found) != 0 {
			t.Errorf("check %+v: %+v, %v", o, found, err)
		}
	}
	found, err := d.CheckIndex(ctx, "M s", "T_pkey", IndexCheckOptions{CheckUnique: true, Parent: true})
	switch {
	case extensionAtLeast(version, "1.4") && (err != nil || len(found) != 0):
		t.Errorf("checkunique on amcheck %s: %+v, %v", version, found, err)
	case !extensionAtLeast(version, "1.4") && !errors.Is(err, ErrUnsupportedVersion):
		t.Errorf("checkunique on amcheck %s: %v, want ErrUnsupportedVersion", version, err)
	}
	if _, err := d.CheckIndex(ctx, "M s", "t_b", IndexCheckOptions{}); pgErrCode(err) != "0A000" {
		t.Errorf("check of a hash index: %v, want 0A000", err)
	}
	heap, err := d.CheckHeap(ctx, "M s", "T", HeapCheckOptions{CheckToast: true})
	if err != nil || len(heap) != 0 {
		t.Errorf("check heap: %+v, %v", heap, err)
	}
	heap, err = d.CheckHeap(ctx, "M s", "mv", HeapCheckOptions{OnErrorStop: true, Skip: HeapCheckSkipAllFrozen})
	if err != nil || len(heap) != 0 {
		t.Errorf("check matview heap: %+v, %v", heap, err)
	}

	// The work list: heaps and valid B-trees, no hash index.
	rels, err := d.StorageRelations(ctx, ObjectFilter{Schema: []TextCriterion{{Op: TextEquals, Value: `"M s"`}}})
	ok("storage relations", err)
	var names []string
	for _, r := range rels {
		names = append(names, r.Kind.String()+" "+r.Name+" "+r.Table)
	}
	slices.Sort(names)
	if want := []string{"index T_pkey T", "index bad_a bad", "index mv_a mv", "materialized view mv ", "table T ", "table bad "}; !slices.Equal(names, want) {
		t.Errorf("storage relations: %q, want %q", names, want)
	}

	// A corrupt heap, by SQL alone: a freeze horizon past its rows' xmin.
	if _, err := conn.Exec(ctx, `UPDATE pg_catalog.pg_class
	   SET relfrozenxid = (pg_catalog.pg_current_xact_id()::pg_catalog.text::pg_catalog.int8 % 4294967296)::pg_catalog.text::pg_catalog.xid
	   WHERE oid = '"M s".bad'::pg_catalog.regclass`); err != nil {
		t.Fatal(err)
	}
	heap, err = d.CheckHeap(ctx, "M s", "bad", HeapCheckOptions{})
	if err != nil || len(heap) != 1000 || heap[0].Block != 0 || heap[0].Offset != 1 || heap[0].Attribute != -1 || heap[0].Message == "" {
		t.Errorf("check of a corrupt heap: %d rows, %v", len(heap), err)
	}

	// The corrupt index: found, as a row.
	if _, err := conn.Exec(ctx, `CREATE OR REPLACE FUNCTION "M s".cmp(integer, integer) RETURNS integer LANGUAGE sql IMMUTABLE
	   AS 'SELECT CASE WHEN $1 < $2 THEN 1 WHEN $1 > $2 THEN -1 ELSE 0 END'`); err != nil {
		t.Fatal(err)
	}
	found, err = d.CheckIndex(ctx, "M s", "bad_a", IndexCheckOptions{})
	if err != nil || len(found) != 1 || found[0].Block != -1 || found[0].Message == "" || found[0].Detail == "" {
		t.Errorf("check of a corrupt index: %+v, %v", found, err)
	} else {
		t.Logf("found: %s (%s)", found[0].Message, found[0].Detail)
	}
}
