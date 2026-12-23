package pgmo_test

import (
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// extensionAt answers the installed-extension lookup with schema and
// version.
func extensionAt(f *pgmotest.Fake, schema, version string) {
	f.On("FROM pg_catalog.pg_extension x", pgmotest.Rows([]any{schema, version}))
}

// The pgstattuple reads call the function in the schema the extension is
// installed in, quoted, with the relation's qualified name bound as text,
// and scan every column.
func TestTupleStatsReads(t *testing.T) {
	f := pgmotest.New(t)
	extensionAt(f, `St"ats`, "1.5")
	f.On("pgstattuple_approx(", pgmotest.Rows([]any{int64(8192), 12.5, int64(10), int64(300), 3.6, int64(1), int64(30), 0.4, int64(4000), 48.8}))
	f.On("pgstattuple(", pgmotest.Rows([]any{int64(8192), int64(10), int64(300), 3.6, int64(1), int64(30), 0.4, int64(4000), 48.8}))
	f.On("pgstatindex(", pgmotest.Rows([]any{int32(4), int32(1), int64(16384), int64(3), int64(1), int64(2), int64(0), int64(0), math.NaN(), 50.0}))
	d := f.Server().DatabaseRef(pgmotest.DefaultDatabase)

	ts, err := d.TupleStats(t.Context(), `My "S"`, "t")
	if err != nil {
		t.Fatal(err)
	}
	if want := (pgmo.TupleStats{TableBytes: 8192, LiveTuples: 10, LiveTupleBytes: 300, LivePercent: 3.6, DeadTuples: 1,
		DeadTupleBytes: 30, DeadPercent: 0.4, FreeBytes: 4000, FreePercent: 48.8}); *ts != want {
		t.Errorf("TupleStats: %+v", *ts)
	}
	as, err := d.ApproxTupleStats(t.Context(), "app", "t")
	if err != nil {
		t.Fatal(err)
	}
	if as.ScannedPercent != 12.5 || as.FreePercent != 48.8 || as.LiveTuples != 10 {
		t.Errorf("ApproxTupleStats: %+v", *as)
	}
	bs, err := d.BTreeIndexStats(t.Context(), "app", "i")
	if err != nil {
		t.Fatal(err)
	}
	if bs.Version != 4 || bs.TreeLevel != 1 || bs.LeafPages != 2 || !math.IsNaN(bs.AvgLeafDensity) || bs.LeafFragmentation != 50 {
		t.Errorf("BTreeIndexStats: %+v", *bs)
	}

	var calls []pgmotest.Query
	for _, q := range f.Queries() {
		if strings.Contains(q.Text, `"St""ats".`) {
			calls = append(calls, q)
		}
	}
	if len(calls) != 3 {
		t.Fatalf("%d calls in the extension's schema, want 3: %v", len(calls), f.Queries())
	}
	if !strings.Contains(calls[0].Text, `FROM "St""ats".pgstattuple($1::pg_catalog.text::pg_catalog.regclass) s`) ||
		calls[0].Arg(0) != `"My ""S""".t` {
		t.Errorf("TupleStats sent %q with %v", calls[0].Text, calls[0].Args)
	}
	if !strings.Contains(calls[2].Text, `"St""ats".pgstatindex(`) || calls[2].Arg(0) != "app.i" {
		t.Errorf("BTreeIndexStats sent %q with %v", calls[2].Text, calls[2].Args)
	}
}

// Without the extension each read is ErrUnsupported naming what to run, and
// nothing but the lookup is sent; a missing name is refused before it.
func TestMaintenanceChecksNeedTheirExtension(t *testing.T) {
	f := pgmotest.New(t)
	f.On("FROM pg_catalog.pg_extension x", pgmotest.Rows())
	d := f.Server().DatabaseRef(pgmotest.DefaultDatabase)
	ctx := t.Context()
	for name, call := range map[string]func() error{
		"TupleStats":       func() error { _, err := d.TupleStats(ctx, "app", "t"); return err },
		"ApproxTupleStats": func() error { _, err := d.ApproxTupleStats(ctx, "app", "t"); return err },
		"BTreeIndexStats":  func() error { _, err := d.BTreeIndexStats(ctx, "app", "i"); return err },
		"CheckIndex":       func() error { _, err := d.CheckIndex(ctx, "app", "i", pgmo.IndexCheckOptions{}); return err },
		"CheckHeap":        func() error { _, err := d.CheckHeap(ctx, "app", "t", pgmo.HeapCheckOptions{}); return err },
	} {
		before := len(f.Queries())
		err := call()
		if !errors.Is(err, pgmo.ErrUnsupported) || !strings.Contains(err.Error(), "CREATE EXTENSION") || strings.Count(err.Error(), "pgmo:") != 1 {
			t.Errorf("%s: %v, want ErrUnsupported naming CREATE EXTENSION", name, err)
		}
		if n := len(f.Queries()) - before; n != 1 {
			t.Errorf("%s: sent %d statements, want the lookup alone", name, n)
		}
	}

	before := len(f.Queries())
	for name, err := range map[string]error{
		"no schema": func() error { _, err := d.TupleStats(ctx, "", "t"); return err }(),
		"no name":   func() error { _, err := d.CheckHeap(ctx, "app", "", pgmo.HeapCheckOptions{}); return err }(),
		"root descend only": func() error {
			_, err := d.CheckIndex(ctx, "app", "i", pgmo.IndexCheckOptions{RootDescend: true})
			return err
		}(),
		"skip unknown": func() error { _, err := d.CheckHeap(ctx, "app", "t", pgmo.HeapCheckOptions{Skip: "some"}); return err }(),
	} {
		if !errors.Is(err, pgmo.ErrInvalidRequest) && !errors.Is(err, pgmo.ErrSchemaRequired) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if q := f.Queries()[before:]; len(q) != 0 {
		t.Errorf("refusals sent %v", q)
	}
}

// CheckIndex picks the function and its arguments from the options, gates
// them on amcheck's installed version, and returns the corruption the
// server raises as a row, not an error.
func TestCheckIndex(t *testing.T) {
	ctx := t.Context()
	cases := []struct {
		name    string
		version string
		opts    pgmo.IndexCheckOptions
		call    string
		args    []any
	}{
		{"check", "1.3", pgmo.IndexCheckOptions{}, `"a m".bt_index_check($1::pg_catalog.text::pg_catalog.regclass, $2)`, []any{"app.i", false}},
		{"check heapallindexed", "1.3", pgmo.IndexCheckOptions{HeapAllIndexed: true}, `"a m".bt_index_check(`, []any{"app.i", true}},
		{"parent", "1.2", pgmo.IndexCheckOptions{Parent: true, RootDescend: true},
			`"a m".bt_index_parent_check($1::pg_catalog.text::pg_catalog.regclass, $2, $3)`, []any{"app.i", false, true}},
		{"check unique", "1.4", pgmo.IndexCheckOptions{CheckUnique: true}, `"a m".bt_index_check(`, []any{"app.i", false, true}},
		{"parent unique", "1.5", pgmo.IndexCheckOptions{Parent: true, CheckUnique: true, HeapAllIndexed: true},
			`"a m".bt_index_parent_check($1::pg_catalog.text::pg_catalog.regclass, $2, $3, $4)`, []any{"app.i", true, false, true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := pgmotest.New(t)
			extensionAt(f, "a m", c.version)
			f.On("bt_index", pgmotest.Rows([]any{true}))
			got, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).CheckIndex(ctx, "app", "i", c.opts)
			if err != nil || got != nil {
				t.Fatalf("%v, %v", got, err)
			}
			q := f.Queries()[len(f.Queries())-1]
			if !strings.Contains(q.Text, c.call) || len(q.Args) != len(c.args) {
				t.Fatalf("sent %q with %v", q.Text, q.Args)
			}
			for i, a := range c.args {
				if q.Arg(i) != a {
					t.Errorf("$%d = %v, want %v", i+1, q.Arg(i), a)
				}
			}
		})
	}

	for _, v := range []string{"1.1", "1.0"} {
		f := pgmotest.New(t)
		extensionAt(f, "public", v)
		if _, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).CheckIndex(ctx, "app", "i", pgmo.IndexCheckOptions{}); !errors.Is(err, pgmo.ErrUnsupportedVersion) {
			t.Errorf("amcheck %s: %v, want ErrUnsupportedVersion", v, err)
		}
	}
	f := pgmotest.New(t)
	extensionAt(f, "public", "1.3")
	d := f.Server().DatabaseRef(pgmotest.DefaultDatabase)
	if _, err := d.CheckIndex(ctx, "app", "i", pgmo.IndexCheckOptions{CheckUnique: true}); !errors.Is(err, pgmo.ErrUnsupportedVersion) {
		t.Errorf("checkunique on 1.3: %v, want ErrUnsupportedVersion", err)
	}
	f.On("verify_heapam(", pgmotest.Rows())
	if got, err := d.CheckHeap(ctx, "app", "t", pgmo.HeapCheckOptions{}); err != nil || got != nil {
		t.Errorf("CheckHeap on 1.3: %v, %v", got, err)
	}
	f = pgmotest.New(t)
	extensionAt(f, "public", "1.2")
	if _, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).CheckHeap(ctx, "app", "t", pgmo.HeapCheckOptions{}); !errors.Is(err, pgmo.ErrUnsupportedVersion) {
		t.Errorf("CheckHeap on 1.2: %v, want ErrUnsupportedVersion", err)
	}

	// Corruption is a row; another server error is an error.
	f = pgmotest.New(t)
	extensionAt(f, "public", "1.3")
	f.On("bt_index_check", pgmotest.Fail(&pgconn.PgError{Code: "XX002", Message: `index "i" lacks a main relation fork`, Detail: "Block=1."}))
	got, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).CheckIndex(ctx, "app", "i", pgmo.IndexCheckOptions{})
	if err != nil || len(got) != 1 || got[0] != (pgmo.Corruption{Block: -1, Offset: -1, Attribute: -1,
		Message: `index "i" lacks a main relation fork`, Detail: "Block=1."}) {
		t.Errorf("corruption: %+v, %v", got, err)
	}
	f = pgmotest.New(t)
	extensionAt(f, "public", "1.3")
	f.On("bt_index_check", pgmotest.Fail(&pgconn.PgError{Code: "0A000", Message: "only B-Tree indexes are supported as targets for verification"}))
	if got, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).CheckIndex(ctx, "app", "h", pgmo.IndexCheckOptions{}); err == nil || got != nil {
		t.Errorf("a hash index: %+v, %v", got, err)
	}
}

// CheckHeap passes its options in verify_heapam's order and returns every
// row, -1 where the server has no place.
func TestCheckHeap(t *testing.T) {
	f := pgmotest.New(t)
	extensionAt(f, "public", "1.5")
	f.On("verify_heapam(", pgmotest.Rows(
		[]any{int64(0), int32(3), int32(-1), "line pointer redirection to item at offset 9 exceeds maximum offset 8"},
		[]any{int64(-1), int32(-1), int32(-1), "relation has no TOAST table"},
	))
	got, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).CheckHeap(t.Context(), "app", "t",
		pgmo.HeapCheckOptions{CheckToast: true, OnErrorStop: true, Skip: pgmo.HeapCheckSkipAllFrozen})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Block != 0 || got[0].Offset != 3 || got[0].Attribute != -1 || got[1].Block != -1 || got[1].Detail != "" {
		t.Errorf("rows: %+v", got)
	}
	q := f.Queries()[len(f.Queries())-1]
	if !strings.Contains(q.Text, `public.verify_heapam($1::pg_catalog.text::pg_catalog.regclass, $2, $3, $4)`) ||
		q.Arg(0) != "app.t" || q.Arg(1) != true || q.Arg(2) != true || q.Arg(3) != "all-frozen" {
		t.Errorf("sent %q with %v", q.Text, q.Args)
	}
	if _, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).CheckHeap(t.Context(), "app", "t", pgmo.HeapCheckOptions{}); err != nil {
		t.Fatal(err)
	}
	if q := f.Queries()[len(f.Queries())-1]; q.Arg(3) != "none" || q.Arg(1) != false {
		t.Errorf("default options sent %v", q.Args)
	}
}

// A page the server cannot read ends verify_heapam with an error, which is
// the corruption found; any other error stays one.
func TestCheckHeapUnreadablePage(t *testing.T) {
	for _, c := range []struct {
		code  string
		found int
	}{{"XX001", 1}, {"42501", 0}} {
		f := pgmotest.New(t)
		extensionAt(f, "public", "1.5")
		f.On("verify_heapam(", pgmotest.Fail(&pgconn.PgError{Code: c.code, Message: "invalid page in block 3"}))
		got, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).CheckHeap(t.Context(), "app", "t", pgmo.HeapCheckOptions{})
		if len(got) != c.found || (err == nil) != (c.found == 1) {
			t.Errorf("%s: %+v, %v", c.code, got, err)
		}
		if len(got) == 1 && got[0] != (pgmo.Corruption{Block: -1, Offset: -1, Attribute: -1, Message: "invalid page in block 3"}) {
			t.Errorf("%s: %+v", c.code, got[0])
		}
	}
}

// StorageRelations pushes the filter into its query and scans every column.
func TestStorageRelations(t *testing.T) {
	f := pgmotest.New(t)
	f.On("indislive", pgmotest.Rows(
		[]any{uint32(7), "app", "t", "r", "", int64(2)},
		[]any{uint32(8), "app", "t_pkey", "i", "t", int64(1)},
	))
	got, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).StorageRelations(t.Context(),
		pgmo.ObjectFilter{Schema: []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: "App"}}})
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v, %v", got, err)
	}
	if *got[0] != (pgmo.StorageRelation{OID: 7, Schema: "app", Name: "t", Kind: pgmo.RelationTable, Pages: 2}) ||
		*got[1] != (pgmo.StorageRelation{OID: 8, Schema: "app", Name: "t_pkey", Kind: pgmo.RelationIndex, Table: "t", Pages: 1}) {
		t.Errorf("%+v, %+v", *got[0], *got[1])
	}
	if q := f.Queries()[len(f.Queries())-1]; len(q.Args) != 1 || q.Arg(0) != "app" {
		t.Errorf("filter sent %v", q.Args)
	}
}
