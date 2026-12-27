package pgmo_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// rowsOf answers a read with rows typed as types.
func rowsOf(types []uint32, rows ...[]any) pgmotest.Responder {
	return func(pgmotest.Query) pgmotest.Result { return pgmotest.Result{Types: types, Rows: rows} }
}

// The column types of each read, in SELECT order, as the server sends them.
var (
	aclTypes   = []uint32{pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.BoolArrayOID}
	tableTypes = append([]uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID, pgtype.TextOID,
		pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextOID, pgtype.TextArrayOID,
		pgtype.BoolOID, pgtype.BoolOID, pgtype.Int8OID, pgtype.BoolOID}, append(aclTypes, pgtype.TextOID, pgtype.TextOID,
		pgtype.BoolOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID)...)
	columnTypes = append([]uint32{pgtype.Int4OID, pgtype.TextOID, pgtype.OIDOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID,
		pgtype.TextOID, pgtype.Int4OID, pgtype.BoolOID, pgtype.Int4OID}, append(aclTypes, pgtype.TextArrayOID, pgtype.TextOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.TextArrayOID,
		pgtype.BoolOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.Int8OID, pgtype.Int8OID, pgtype.Int8OID, pgtype.Int8OID, pgtype.Int8OID, pgtype.BoolOID, pgtype.TextOID,
		pgtype.BoolOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.Int4OID, pgtype.TextOID, pgtype.BoolOID,
		pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.BoolArrayOID, pgtype.BoolOID, pgtype.TextOID)...)
	constraintTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextArrayOID,
		pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.Int4OID, pgtype.BoolOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextArrayOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID}
	indexTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID,
		pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID, pgtype.BoolOID,
		pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID,
		pgtype.TextArrayOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.Int4ArrayOID, pgtype.Int4ArrayOID, pgtype.BoolOID,
		pgtype.TextOID, pgtype.TextOID}
	policyTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextArrayOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.TextOID}
	childTypes = append([]uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID,
		pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID}, aclTypes...)
	sizeTypes = []uint32{pgtype.Int8OID, pgtype.Int8OID, pgtype.Int8OID}
	// indexSizeTypes is indexSizesQuery's row: OID, name, size.
	indexSizeTypes = []uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.Int8OID}
)

// A partition as pg18 answered for the live test's fixture, with every
// column set to something its neighbours are not: an extension member in a
// tablespace, with storage parameters (its TOAST table's prefixed), two
// parents, both RLS flags, a row estimate, a set ACL and a comment.
var rowTable = []any{uint32(30001), "app", "kid", "own", false, "citext",
	"r", "u", true, "", "FOR VALUES IN (1)",
	[]string{"app", "Other"}, []string{"base", "B b"}, "fast", []string{"fillfactor=70", "toast.autovacuum_enabled=false"},
	true, true, int64(42), false,
	[]string{"own", ""}, []string{"own", "own"}, []string{"SELECT", "SELECT"}, []bool{true, false},
	"the kid", "f", true, "Other", "T t", "columnar", "heap"}

// loadedTable reads rowTable through TableByName from database appdb of a
// fresh fake, which answers each read of a table's parts with the
// responders given.
func loadedTable(t *testing.T, parts map[string]pgmotest.Responder) (*pgmotest.Fake, *pgmotest.Fake, *pgmo.Table) {
	t.Helper()
	f := pgmotest.New(t)
	other := f.Database("appdb")
	other.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, rowTable))
	for match, r := range parts {
		other.On(match, r)
	}
	tb, err := f.Server().DatabaseRef("appdb").TableByName(t.Context(), "app", "kid")
	if err != nil {
		t.Fatal(err)
	}
	return f, other, tb
}

// lastQuery is the last statement sent to f.
func lastQuery(f *pgmotest.Fake) pgmotest.Query {
	q := f.Queries()
	return q[len(q)-1]
}

// Every field is filled from its own column, the names are bound as $1 and
// $2, never written into the text, and the read goes to the table's own
// database.
func TestTableByNameFillsEveryField(t *testing.T) {
	f, other, got := loadedTable(t, nil)
	if got.Database() == nil || got.Database().Name != "appdb" {
		t.Errorf("Database() = %v", got.Database())
	}
	want := pgmo.Table{
		Origin: pgmo.Origin{Extension: "citext"}, OID: 30001, Schema: "app", Name: "kid", Owner: "own",
		Kind: pgmo.RelationTable, Persistence: pgmo.PersistenceUnlogged, IsPartition: true, PartitionBound: "FOR VALUES IN (1)",
		Parents: []pgmo.ObjectName{{Schema: "app", Name: "base"}, {Schema: "Other", Name: "B b"}},
		OfType:  pgmo.ObjectName{Schema: "Other", Name: "T t"}, AccessMethod: "columnar",
		Tablespace:  "fast",
		Options:     []pgmo.ParameterSetting{{Name: "fillfactor", Value: "70"}, {Name: "toast.autovacuum_enabled", Value: "false"}},
		RowSecurity: true, ForceRowSecurity: true, ReplicaIdentity: pgmo.ReplicaIdentityFull, IdentityIndex: true, RowEstimate: 42,
		Privileges: []pgmo.PrivilegeGrant{{Grantee: "own", Grantor: "own", Privilege: pgmo.PrivilegeSelect, Grantable: true},
			{Grantee: "", Grantor: "own", Privilege: pgmo.PrivilegeSelect}},
		Comment: "the kid",
	}
	g := *got
	g.SetDatabase(nil)
	if am := g.TakeParentAccessMethod(); am != "heap" {
		t.Errorf("the parent's access method = %q, want heap", am)
	}
	if !reflect.DeepEqual(g, want) {
		t.Errorf("TableByName =\n%+v\nwant\n%+v", g, want)
	}
	if n := reflect.TypeFor[pgmo.Table]().NumField(); n != 25 {
		t.Errorf("Table has %d fields; this test checks 25 — add the new one", n)
	}
	if n := len(f.Queries()); n != 1 {
		t.Errorf("%d statements on the Server's own database, want 1: the table read went there", n)
	}
	last := lastQuery(other)
	if last.Arg(0) != "app" || last.Arg(1) != "kid" || strings.Contains(last.Text, "'kid'") {
		t.Errorf("names not bound as $1, $2: args %v, text\n%s", last.Args, last.Text)
	}
	for _, w := range []string{"WHERE c.relkind IN ('r', 'p')",
		"AND n.nspname = $1::pg_catalog.text AND c.relname = $2::pg_catalog.text",
		"COALESCE(c.relacl, pg_catalog.acldefault('r', c.relowner))", "c.relacl IS NULL", "c.relreplident::pg_catalog.text, ri.indexrelid IS NOT NULL,\n",
		"'toast.' || o FROM pg_catalog.unnest(tc.reloptions)", "ORDER BY i.inhseqno"} {
		if !strings.Contains(last.Text, w) {
			t.Errorf("no %q in\n%s", w, last.Text)
		}
	}
	if got.QualifiedName() != "app.kid" || got.IsPartitioned() || got.IsDefaultPartition() {
		t.Errorf("QualifiedName %s, IsPartitioned %v, IsDefaultPartition %v", got.QualifiedName(), got.IsPartitioned(), got.IsDefaultPartition())
	}
}

// The listing pushes its filter into the query and orders by schema then
// name; empty arrays and a NULL ACL read as none.
func TestTablesFiltered(t *testing.T) {
	f := pgmotest.New(t)
	bare := []any{uint32(30002), "app", "Parent", "own", false, "",
		"p", "p", false, "RANGE (at)", "", []string{}, []string{}, "", []string{},
		false, false, int64(-1), true, nil, nil, nil, nil, "", "d", false, "", "", "", ""}
	f.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, bare))
	d := f.Server().DatabaseRef(pgmotest.DefaultDatabase)
	yes := true
	ts, err := d.Tables(t.Context(), pgmo.ObjectFilter{
		Name:            []pgmo.TextCriterion{{Op: pgmo.TextContains, Value: "PAR"}},
		Schema:          []pgmo.TextCriterion{{Op: pgmo.TextEquals, Value: "app"}},
		System:          &yes,
		ExtensionMember: &yes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 1 || ts[0].Parents != nil || ts[0].Options != nil || ts[0].Privileges != nil || !ts[0].PrivilegesDefault ||
		!ts[0].IsPartitioned() || ts[0].PartitionKey != "RANGE (at)" || ts[0].RowEstimate != -1 {
		t.Fatalf("Tables = %+v", ts)
	}
	last := lastQuery(f)
	const tail = "WHERE c.relkind IN ('r', 'p') AND pg_catalog.strpos(c.relname, $1) > 0 AND n.nspname = $2::pg_catalog.text" +
		" AND (pg_catalog.starts_with(n.nspname, 'pg_') OR n.nspname = 'information_schema') AND EXISTS ("
	if !strings.Contains(last.Text, tail) || !strings.HasSuffix(last.Text, "\nORDER BY n.nspname, c.relname") ||
		!strings.Contains(last.Text, "d.classid = 'pg_catalog.pg_class'::pg_catalog.regclass AND d.objid = c.oid") ||
		len(last.Args) != 2 || last.Arg(0) != "par" || last.Arg(1) != "app" {
		t.Errorf("filter not pushed down, then ordered: args %v\n%s", last.Args, last.Text)
	}

	n := len(f.Queries())
	if _, err := d.Tables(t.Context(), pgmo.ObjectFilter{Name: []pgmo.TextCriterion{{Op: 99, Value: "x"}}}); !errors.Is(err, pgmo.ErrInvalidRequest) {
		t.Errorf("unknown operator: err = %v, want ErrInvalidRequest", err)
	}
	if len(f.Queries()) != n {
		t.Errorf("a refused filter was sent")
	}
}

// No schema is refused before anything is sent; no row is ErrNotFound; a
// server error and a malformed row are wrapped once, naming the read.
func TestTableByNameErrors(t *testing.T) {
	f := pgmotest.New(t)
	f.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes))
	d := f.Server().DatabaseRef(pgmotest.DefaultDatabase)
	n := len(f.Queries())
	if _, err := d.TableByName(t.Context(), "", "kid"); !errors.Is(err, pgmo.ErrSchemaRequired) || !strings.HasPrefix(err.Error(), "pgmo: ") {
		t.Errorf("no schema: err = %v, want ErrSchemaRequired", err)
	}
	if len(f.Queries()) != n {
		t.Errorf("a schema-less read was sent")
	}
	_, err := d.TableByName(t.Context(), "app", "gone")
	if !errors.Is(err, pgmo.ErrNotFound) || !strings.Contains(err.Error(), `table app.gone not found in database "`+pgmotest.DefaultDatabase+`"`) {
		t.Errorf("missing: err = %v, want ErrNotFound naming it", err)
	}

	f = pgmotest.New(t)
	f.On("FROM pg_catalog.pg_class c\nJOIN", pgmotest.Fail(&pgconn.PgError{Code: "57014", Message: "canceled"}))
	_, err = f.Server().DatabaseRef(pgmotest.DefaultDatabase).TableByName(t.Context(), "app", "kid")
	if err == nil || errors.Is(err, pgmo.ErrNotFound) || !strings.HasPrefix(err.Error(), "pgmo: read table app.kid of database ") ||
		strings.Count(err.Error(), "pgmo: ") != 1 {
		t.Errorf("server error: err = %v, want it wrapped once naming the read", err)
	}

	// The parent arrays (11, 12) and an ACL array (20) cut short.
	for _, col := range []int{11, 12, 20} {
		row := append([]any(nil), rowTable...)
		v := row[col].([]string)
		row[col] = v[:len(v)-1]
		f = pgmotest.New(t)
		f.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, row))
		_, err = f.Server().DatabaseRef(pgmotest.DefaultDatabase).Tables(t.Context(), pgmo.ObjectFilter{})
		if err == nil || !strings.HasPrefix(err.Error(), "pgmo: list tables of database ") || !strings.Contains(err.Error(), "different lengths") {
			t.Errorf("column %d short: err = %v, want the mismatch wrapped naming the read", col, err)
		}
	}
}

// TableRef reads nothing, holds the names alone, and every read of a part
// refuses it before sending anything.
func TestTableRef(t *testing.T) {
	f := pgmotest.New(t)
	d := f.Server().DatabaseRef("appdb")
	n := len(f.Queries())
	tb := d.TableRef("app", "kid")
	g := *tb
	g.SetDatabase(nil)
	if tb.Database() != d || !reflect.DeepEqual(g, pgmo.Table{Schema: "app", Name: "kid"}) {
		t.Errorf("TableRef = %+v", tb)
	}
	ctx := t.Context()
	for name, read := range map[string]func() error{
		"Columns":     func() error { _, err := tb.Columns(ctx); return err },
		"Constraints": func() error { _, err := tb.Constraints(ctx); return err },
		"Indexes":     func() error { _, err := tb.Indexes(ctx); return err },
		"Triggers":    func() error { _, err := tb.Triggers(ctx); return err },
		"Policies":    func() error { _, err := tb.Policies(ctx); return err },
		"Children":    func() error { _, err := tb.Children(ctx); return err },
		"Descendants": func() error { _, err := tb.Descendants(ctx); return err },
		"Referencing": func() error { _, err := tb.ReferencingForeignKeys(ctx); return err },
		"Size":        func() error { _, err := tb.Size(ctx); return err },
		"IndexSizes":  func() error { _, err := tb.IndexSizes(ctx); return err },
	} {
		if err := read(); !errors.Is(err, pgmo.ErrHandleNotLoaded) || !strings.Contains(err.Error(), "app.kid") ||
			!strings.HasPrefix(err.Error(), "pgmo: ") {
			t.Errorf("%s on a TableRef: err = %v, want ErrHandleNotLoaded naming app.kid", name, err)
		}
	}
	if len(f.Queries()) != n || f.Database("appdb").Opens() != 0 {
		t.Errorf("a TableRef read sent a statement")
	}
}

// partRead is one read of a table's parts, for the checks every one of them
// shares.
type partRead struct {
	name, match, what string
	types             []uint32
	call              func(context.Context, *pgmo.Table) error
}

var partReads = []partRead{
	{"Columns", "FROM pg_catalog.pg_attribute a", "list columns of table app.kid", columnTypes,
		func(ctx context.Context, t *pgmo.Table) error { _, err := t.Columns(ctx); return err }},
	{"Constraints", "FROM pg_catalog.pg_constraint co", "list constraints of table app.kid", constraintTypes,
		func(ctx context.Context, t *pgmo.Table) error { _, err := t.Constraints(ctx); return err }},
	{"Indexes", "FROM pg_catalog.pg_index i", "list indexes of table app.kid", indexTypes,
		func(ctx context.Context, t *pgmo.Table) error { _, err := t.Indexes(ctx); return err }},
	{"Triggers", "FROM pg_catalog.pg_trigger tg", "list triggers of table app.kid", triggerTypes,
		func(ctx context.Context, t *pgmo.Table) error { _, err := t.Triggers(ctx); return err }},
	{"Policies", "FROM pg_catalog.pg_policy po", "list policies of table app.kid", policyTypes,
		func(ctx context.Context, t *pgmo.Table) error { _, err := t.Policies(ctx); return err }},
	{"Children", "FROM pg_catalog.pg_inherits i", "list children of table app.kid", childTypes,
		func(ctx context.Context, t *pgmo.Table) error { _, err := t.Children(ctx); return err }},
	{"Descendants", "WITH RECURSIVE tree(oid, detaching)", "list descendants of table app.kid", childTypes,
		func(ctx context.Context, t *pgmo.Table) error { _, err := t.Descendants(ctx); return err }},
	{"Size", "pg_catalog.pg_table_size(c.oid)", "read size of table app.kid", sizeTypes,
		func(ctx context.Context, t *pgmo.Table) error { _, err := t.Size(ctx); return err }},
	{"IndexSizes", "pg_catalog.pg_table_size(i.indexrelid)", "read index sizes of table app.kid", indexSizeTypes,
		func(ctx context.Context, t *pgmo.Table) error { _, err := t.IndexSizes(ctx); return err }},
}

// Every read of a part goes to the table's database, keyed by its OID bound
// as $1; a server error is wrapped once, naming the read.
func TestTablePartReadsRouteAndWrap(t *testing.T) {
	for _, r := range partReads {
		t.Run(r.name, func(t *testing.T) {
			f, other, tb := loadedTable(t, map[string]pgmotest.Responder{
				r.match: pgmotest.Fail(&pgconn.PgError{Code: "57014", Message: "canceled"})})
			err := r.call(t.Context(), tb)
			if err == nil || !strings.HasPrefix(err.Error(), "pgmo: "+r.what+": ") || strings.Count(err.Error(), "pgmo: ") != 1 {
				t.Errorf("err = %v, want it wrapped once as %q", err, r.what)
			}
			if n := len(f.Queries()); n != 1 {
				t.Errorf("%d statements on the Server's own database, want 1", n)
			}
			last := lastQuery(other)
			if !strings.Contains(last.Text, r.match) || len(last.Args) != 1 || last.Arg(0) != pgmo.OID(30001) && last.Arg(0) != uint32(30001) {
				t.Errorf("not keyed by the OID as $1: args %v (%T)\n%s", last.Args, last.Arg(0), last.Text)
			}
		})
	}
}

// Columns: every field from its own column; a NULL column ACL is none.
func TestTableColumns(t *testing.T) {
	_, other, tb := loadedTable(t, map[string]pgmotest.Responder{
		"FROM pg_catalog.pg_attribute a": rowsOf(columnTypes,
			[]any{int32(6), "label", uint32(25), "text", true, "'x'::text", "", "", "", "pg_catalog", "C",
				"e", int32(500), false, int32(2), []string{"B b"}, []string{"own"}, []string{"UPDATE"}, []bool{true},
				[]string{"column_name=Label", "x=a=b"}, "lbl",
				"x", "l", []string{"n_distinct=100"}, false, "", "", "", int64(0), int64(0), int64(0), int64(0), int64(0), false, "",
				true, "8", true, "m", "p", "(a * 2)", int32(4), "kid_nn", true, nil, nil, nil, nil, false, ""},
			[]any{int32(9), "tripled", uint32(1700), "numeric", false, "", "d", "v", "(amount * (3)::numeric)", "", "",
				"m", int32(-1), true, int32(0), nil, nil, nil, nil, []string{}, "",
				"p", "", []string{}, true, "app", "kid_id_seq", "integer", int64(10), int64(5), int64(1), int64(99), int64(7), true, "u",
				false, "", false, "", "", "", int32(0), "", false, []string{"R r"}, []string{"own"}, []string{"USAGE"}, []bool{true}, true, "its seq"}),
	})
	cols, err := tb.Columns(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []pgmo.Column{
		{Number: 6, Name: "label", TypeOID: 25, Type: "text", NotNull: true, Default: "'x'::text",
			Collation: pgmo.ObjectName{Schema: "pg_catalog", Name: "C"}, Storage: pgmo.StorageExternal, StatisticsTarget: 500,
			DefaultStorage: pgmo.StorageExtended, Compression: pgmo.CompressionLZ4, Options: []pgmo.ParameterSetting{{Name: "n_distinct", Value: "100"}},
			Inherited: &pgmo.InheritedColumn{Default: "8", GenerationExpression: "(a * 2)", NotNull: true, Storage: pgmo.StorageMain, Compression: pgmo.CompressionPGLZ,
				Number: 4, NotNullName: "kid_nn", NotNullUnvalidated: true},
			InheritCount: 2, Privileges: []pgmo.PrivilegeGrant{{Grantee: "B b", Grantor: "own", Privilege: pgmo.PrivilegeUpdate, Grantable: true}},
			FDWOptions: []pgmo.ParameterSetting{{Name: "column_name", Value: "Label"}, {Name: "x", Value: "a=b"}},
			Comment:    "lbl"},
		{Number: 9, Name: "tripled", TypeOID: 1700, Type: "numeric", Identity: pgmo.IdentityByDefault, Generated: pgmo.GeneratedVirtual,
			GenerationExpression: "(amount * (3)::numeric)", Storage: pgmo.StorageMain, DefaultStorage: pgmo.StoragePlain, StatisticsTarget: -1, IsLocal: true,
			IdentitySequence: &pgmo.IdentitySequence{ObjectName: pgmo.ObjectName{Schema: "app", Name: "kid_id_seq"}, DataType: "integer",
				Start: 10, Increment: 5, MinValue: 1, MaxValue: 99, Cache: 7, Cycle: true, Persistence: pgmo.PersistenceUnlogged,
				Privileges:        []pgmo.PrivilegeGrant{{Grantee: "R r", Grantor: "own", Privilege: pgmo.PrivilegeUsage, Grantable: true}},
				PrivilegesDefault: true, Comment: "its seq"}},
	}
	if len(cols) != 2 || !reflect.DeepEqual(*cols[0], want[0]) || !reflect.DeepEqual(*cols[1], want[1]) {
		t.Errorf("Columns =\n%+v\n%+v\nwant\n%+v", cols[0], cols[1], want)
	}
	if n := reflect.TypeFor[pgmo.Column]().NumField(); n != 22 {
		t.Errorf("Column has %d fields; this test checks 22 — add the new one", n)
	}
	last := lastQuery(other)
	for _, w := range []string{"WHERE a.attrelid = $1 AND a.attnum > 0 AND NOT a.attisdropped\nORDER BY a.attnum",
		"COALESCE(a.attstattarget, -1)::integer", "CASE WHEN a.attcollation <> t.typcollation",
		"pg_catalog.format_type(a.atttypid, a.atttypmod)", "pg_catalog.aclexplode(a.attacl)",
		"COALESCE(a.attfdwoptions, '{}'),\n\tCOALESCE(pg_catalog.col_description(a.attrelid, a.attnum), '')",
		"t.typstorage::pg_catalog.text, a.attcompression::pg_catalog.text, COALESCE(a.attoptions, '{}')",
		"AND d.deptype = 'i') AS sq ON a.attidentity <> ''", "ORDER BY ih.inhseqno LIMIT 1) AS par ON a.attinhcount > 0",
		"CASE WHEN a.attgenerated = '' THEN COALESCE(pg_catalog.pg_get_expr(ad.adbin, ad.adrelid), '') ELSE '' END"} {
		if !strings.Contains(last.Text, w) {
			t.Errorf("no %q in\n%s", w, last.Text)
		}
	}
}

// Constraints: every field from its own column; empty arrays are none;
// conenforced is read from 18 and true before; constraint triggers are
// not read.
func TestTableConstraints(t *testing.T) {
	for _, c := range []struct {
		version pgmo.ServerVersion
		want    string
	}{{pgmo.PostgreSQL15, "\n\ttrue,\n"}, {pgmo.PostgreSQL17, "\n\ttrue,\n"}, {pgmo.PostgreSQL18, "\n\tco.conenforced,\n"}} {
		f := pgmotest.New(t)
		f.Version = c.version
		other := f.Database("appdb")
		other.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, rowTable))
		other.On("FROM pg_catalog.pg_constraint co", rowsOf(constraintTypes,
			[]any{uint32(40001), "kid_fk", "f", "app", "kid", "FOREIGN KEY (pid) REFERENCES app.parent(id) MATCH FULL", []string{"pid", "q"},
				true, true, false, false, false, int32(1), true, "",
				"app", "parent", []string{"id", "r"}, "c", "n", "f", "fk"},
			[]any{uint32(40002), "kid_pk", "p", "app", "kid", "PRIMARY KEY (id)", []string{"id"},
				false, false, true, true, true, int32(0), false, "kid_pk",
				"", "", []string{}, "", "", "", ""}))
		tb, err := f.Server().DatabaseRef("appdb").TableByName(t.Context(), "app", "kid")
		if err != nil {
			t.Fatal(err)
		}
		cons, err := tb.Constraints(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		want := []pgmo.Constraint{
			{OID: 40001, Name: "kid_fk", Kind: pgmo.ConstraintForeignKey, Table: pgmo.ObjectName{Schema: "app", Name: "kid"}, Definition: "FOREIGN KEY (pid) REFERENCES app.parent(id) MATCH FULL",
				Columns: []string{"pid", "q"}, Deferrable: true, InitiallyDeferred: true, InheritCount: 1, NoInherit: true,
				ReferencedTable: pgmo.ObjectName{Schema: "app", Name: "parent"}, ReferencedColumns: []string{"id", "r"},
				OnUpdate: pgmo.ForeignKeyCascade, OnDelete: pgmo.ForeignKeySetNull, Match: pgmo.ForeignKeyMatchFull, Comment: "fk"},
			{OID: 40002, Name: "kid_pk", Kind: pgmo.ConstraintPrimaryKey, Table: pgmo.ObjectName{Schema: "app", Name: "kid"}, Definition: "PRIMARY KEY (id)", Columns: []string{"id"},
				Validated: true, Enforced: true, IsLocal: true, Index: "kid_pk"},
		}
		if len(cons) != 2 || !reflect.DeepEqual(*cons[0], want[0]) || !reflect.DeepEqual(*cons[1], want[1]) {
			t.Errorf("%s: Constraints =\n%+v\n%+v\nwant\n%+v", c.version, cons[0], cons[1], want)
		}
		last := lastQuery(other)
		if !strings.Contains(last.Text, c.want) || !strings.Contains(last.Text, "WHERE co.conrelid = $1 AND co.contype <> 't'\n") ||
			!strings.Contains(last.Text, "pco.oid = co.conparentid AND pco.conrelid = co.conrelid)\nORDER BY co.conname") {
			t.Errorf("%s: no %q, or constraint triggers or a key's copies read:\n%s", c.version, c.want, last.Text)
		}
	}
	// 20, and nameTaken, which the Scripter sets.
	if n := reflect.TypeFor[pgmo.Constraint]().NumField(); n != 21 {
		t.Errorf("Constraint has %d fields; this test checks 21 — add the new one", n)
	}
}

// Indexes: every field from its own column; no INCLUDE and no options are
// none.
func TestTableIndexes(t *testing.T) {
	_, other, tb := loadedTable(t, map[string]pgmotest.Responder{
		"FROM pg_catalog.pg_index i": rowsOf(indexTypes,
			[]any{uint32(50001), "kid_expr", "CREATE INDEX kid_expr ON app.kid USING gist (b) INCLUDE (c) WHERE (a > 0)", "gist",
				true, true, true, true, true, false, []string{"lower(b::text)", "a"}, []string{"c"}, "a > 0", "kid_pk", "fast",
				[]string{"fillfactor=80"}, "idx", "app", "mom_expr", []int32{1, 2}, []int32{500, 0}, true, "top", "gran_expr"},
			[]any{uint32(50002), "plain", "CREATE INDEX plain ON app.kid USING btree (a)", "btree",
				false, false, false, false, false, true, []string{"a"}, []string{}, "", "", "", nil, "", "", "", nil, nil, false, "", ""}),
	})
	xs, err := tb.Indexes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []pgmo.Index{
		{OID: 50001, Name: "kid_expr", Definition: "CREATE INDEX kid_expr ON app.kid USING gist (b) INCLUDE (c) WHERE (a > 0)", Method: "gist",
			Unique: true, Primary: true, Exclusion: true, NullsNotDistinct: true, Clustered: true, ReplicaIdentity: true,
			KeyColumns: []string{"lower(b::text)", "a"}, IncludedColumns: []string{"c"}, Predicate: "a > 0", Constraint: "kid_pk",
			Tablespace: "fast", Options: []pgmo.ParameterSetting{{Name: "fillfactor", Value: "80"}}, Comment: "idx",
			ColumnStatistics: []pgmo.IndexColumnStatistics{{Column: 1, Target: 500}, {Column: 2, Target: 0}},
			Parent:           pgmo.ObjectName{Schema: "app", Name: "mom_expr"}, Root: pgmo.ObjectName{Schema: "top", Name: "gran_expr"}},
		{OID: 50002, Name: "plain", Definition: "CREATE INDEX plain ON app.kid USING btree (a)", Method: "btree", Valid: true,
			KeyColumns: []string{"a"}},
	}
	if len(xs) != 2 || !reflect.DeepEqual(*xs[0], want[0]) || !reflect.DeepEqual(*xs[1], want[1]) {
		t.Errorf("Indexes =\n%+v\n%+v\nwant\n%+v", xs[0], xs[1], want)
	}
	if n := reflect.TypeFor[pgmo.Index]().NumField(); n != 21 {
		t.Errorf("Index has %d fields; this test checks 21 — add the new one", n)
	}
	last := lastQuery(other)
	for _, w := range []string{"pg_catalog.generate_series(1, i.indnkeyatts)", "pg_catalog.generate_series(i.indnkeyatts + 1, i.indnatts)",
		"st.targets, i.indisreplident,\n", "rc.oid = pg_catalog.pg_partition_root(i.indexrelid)", "AND co.contype IN ('p', 'u', 'x')", "LEFT JOIN pg_catalog.pg_inherits ih ON ih.inhrelid = i.indexrelid",
		"WHERE i.indrelid = $1\nORDER BY ic.relname"} {
		if !strings.Contains(last.Text, w) {
			t.Errorf("no %q in\n%s", w, last.Text)
		}
	}
}

// Policies: PUBLIC is "", in stored order.
func TestTablePolicies(t *testing.T) {
	_, other, tb := loadedTable(t, map[string]pgmotest.Responder{
		"FROM pg_catalog.pg_policy po": rowsOf(policyTypes,
			[]any{uint32(70001), "app", "kid", "p1", "w", false, []string{"B b", ""}, "(a > 0)", "(b > 0)", "pol"}),
	})
	ps, err := tb.Policies(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := pgmo.Policy{OID: 70001, Schema: "app", Table: "kid", Name: "p1", Command: pgmo.PolicyUpdate, Roles: []string{"B b", ""},
		Using: "(a > 0)", WithCheck: "(b > 0)", Comment: "pol"}
	if len(ps) != 1 || ps[0].Database() != tb.Database() {
		t.Fatalf("Policies = %+v: want one policy of the table's database", ps)
	}
	got := *ps[0]
	got.SetDatabase(nil)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Policies = %+v, want %+v", ps, want)
	}
	if !strings.Contains(lastQuery(other).Text, "CASE WHEN r.oid = 0 THEN ''") {
		t.Errorf("PUBLIC not read as '':\n%s", lastQuery(other).Text)
	}
}

// Children, Descendants and Size: every field; a dropped table's size is ErrNotFound.
func TestTableChildrenAndSize(t *testing.T) {
	_, _, tb := loadedTable(t, map[string]pgmotest.Responder{
		"FROM pg_catalog.pg_inherits i": rowsOf(childTypes,
			[]any{uint32(80001), "app", "p1", "f", "o'wner", "DEFAULT", true, "p", "", "n", false, false,
				[]string{"m", ""}, []string{"o'wner", "g"}, []string{"MAINTAIN", "SELECT"}, []bool{true, false}},
			[]any{uint32(80002), "Other", "kid 2", "r", "app", "", false, "u", "heap", "i", true, true, nil, nil, nil, nil}),
		"pg_catalog.pg_table_size(c.oid)": rowsOf(sizeTypes, []any{int64(8192), int64(16384), int64(24576)}),
	})
	cs, err := tb.Children(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []pgmo.ChildTable{
		{OID: 80001, ObjectName: pgmo.ObjectName{Schema: "app", Name: "p1"}, Kind: pgmo.RelationForeignTable, Owner: "o'wner", PartitionBound: "DEFAULT", DetachPending: true,
			Persistence: pgmo.PersistencePermanent, ReplicaIdentity: pgmo.ReplicaIdentityNothing,
			Privileges: []pgmo.PrivilegeGrant{{Grantee: "m", Grantor: "o'wner", Privilege: pgmo.PrivilegeMaintain, Grantable: true},
				{Grantee: "", Grantor: "g", Privilege: pgmo.PrivilegeSelect}}},
		{OID: 80002, ObjectName: pgmo.ObjectName{Schema: "Other", Name: "kid 2"}, Kind: pgmo.RelationTable, Owner: "app", PrivilegesDefault: true,
			Persistence: pgmo.PersistenceUnlogged, AccessMethod: "heap", ReplicaIdentity: pgmo.ReplicaIdentityIndex, IdentityIndex: true},
	}
	if ds, err := tb.Descendants(t.Context()); err != nil || !reflect.DeepEqual(ds, want) {
		t.Errorf("Descendants = %+v, %v, want %+v", ds, err, want)
	}
	if !reflect.DeepEqual(cs, want) || !cs[0].IsDefaultPartition() || cs[1].IsDefaultPartition() {
		t.Errorf("Children = %+v, want %+v", cs, want)
	}
	if cs[1].QualifiedName() != `"Other"."kid 2"` || (pgmo.ObjectName{Name: "t"}).QualifiedName() != "t" {
		t.Errorf("QualifiedName = %s", cs[1].QualifiedName())
	}
	sz, err := tb.Size(t.Context())
	if err != nil || sz != (pgmo.TableSize{Data: 8192, Indexes: 16384, Total: 24576}) {
		t.Errorf("Size = %+v, %v", sz, err)
	}

	_, _, tb = loadedTable(t, map[string]pgmotest.Responder{"pg_catalog.pg_table_size(c.oid)": rowsOf(sizeTypes)})
	if _, err := tb.Size(t.Context()); !errors.Is(err, pgmo.ErrNotFound) || !strings.Contains(err.Error(), "table app.kid not found") {
		t.Errorf("dropped: err = %v, want ErrNotFound", err)
	}
}

// String spells each code as its statement does; an unknown code is shown
// as itself.
func TestTableCodeStrings(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{pgmo.RelationTable.String(), "table"}, {pgmo.RelationPartitionedTable.String(), "partitioned table"},
		{pgmo.RelationView.String(), "view"}, {pgmo.RelationMaterializedView.String(), "materialized view"},
		{pgmo.RelationForeignTable.String(), "foreign table"}, {pgmo.RelationSequence.String(), "sequence"},
		{pgmo.RelationIndex.String(), "index"}, {pgmo.RelationPartitionedIndex.String(), "partitioned index"},
		{pgmo.RelationCompositeType.String(), "composite type"}, {pgmo.RelationTOASTTable.String(), "TOAST table"},
		{pgmo.RelationKind("x").String(), `RelationKind("x")`},
		{pgmo.PersistencePermanent.String(), "permanent"}, {pgmo.PersistenceUnlogged.String(), "UNLOGGED"},
		{pgmo.PersistenceTemporary.String(), "TEMPORARY"}, {pgmo.Persistence("x").String(), `Persistence("x")`},
		{pgmo.StoragePlain.String(), "PLAIN"}, {pgmo.StorageExternal.String(), "EXTERNAL"},
		{pgmo.CompressionDefault.String(), "DEFAULT"}, {pgmo.CompressionPGLZ.String(), "pglz"}, {pgmo.CompressionLZ4.String(), "lz4"},
		{pgmo.ReplicaIdentityDefault.String(), "DEFAULT"}, {pgmo.ReplicaIdentityNothing.String(), "NOTHING"},
		{pgmo.ReplicaIdentityFull.String(), "FULL"}, {pgmo.ReplicaIdentityIndex.String(), "USING INDEX"},
		{pgmo.StorageMain.String(), "MAIN"}, {pgmo.StorageExtended.String(), "EXTENDED"},
		{pgmo.StorageKind("z").String(), `StorageKind("z")`},
		{pgmo.ConstraintPrimaryKey.String(), "PRIMARY KEY"}, {pgmo.ConstraintUnique.String(), "UNIQUE"},
		{pgmo.ConstraintForeignKey.String(), "FOREIGN KEY"}, {pgmo.ConstraintCheck.String(), "CHECK"},
		{pgmo.ConstraintExclusion.String(), "EXCLUDE"}, {pgmo.ConstraintNotNull.String(), "NOT NULL"},
		{pgmo.ConstraintKind("z").String(), `ConstraintKind("z")`},
		{pgmo.ForeignKeyNoAction.String(), "NO ACTION"}, {pgmo.ForeignKeyRestrict.String(), "RESTRICT"},
		{pgmo.ForeignKeyCascade.String(), "CASCADE"}, {pgmo.ForeignKeySetNull.String(), "SET NULL"},
		{pgmo.ForeignKeySetDefault.String(), "SET DEFAULT"}, {pgmo.ForeignKeyAction("x").String(), `ForeignKeyAction("x")`},
		{pgmo.ForeignKeyMatchSimple.String(), "SIMPLE"}, {pgmo.ForeignKeyMatchFull.String(), "FULL"},
		{pgmo.ForeignKeyMatchPartial.String(), "PARTIAL"}, {pgmo.ForeignKeyMatch("x").String(), `ForeignKeyMatch("x")`},
		{pgmo.TriggerEnabledOrigin.String(), "ENABLE"}, {pgmo.TriggerEnabledReplica.String(), "ENABLE REPLICA"},
		{pgmo.TriggerEnabledAlways.String(), "ENABLE ALWAYS"}, {pgmo.TriggerDisabled.String(), "DISABLE"},
		{pgmo.TriggerEnabled("x").String(), `TriggerEnabled("x")`},
		{pgmo.PolicyAll.String(), "ALL"}, {pgmo.PolicySelect.String(), "SELECT"}, {pgmo.PolicyInsert.String(), "INSERT"},
		{pgmo.PolicyUpdate.String(), "UPDATE"}, {pgmo.PolicyDelete.String(), "DELETE"},
		{pgmo.PolicyCommand("x").String(), `PolicyCommand("x")`},
	} {
		if c.got != c.want {
			t.Errorf("String() = %q, want %q", c.got, c.want)
		}
	}
}

// ReferencingForeignKeys and ForeignKeysReferencing are one read, of the
// table's own OID and of the OIDs given: each key names the table it is on
// and the one it references, a partition's copy of a key is dropped by the
// query, and no tables send nothing.
func TestReferencingForeignKeys(t *testing.T) {
	const match = "co.confrelid = ANY($1::pg_catalog.oid[])"
	_, other, tb := loadedTable(t, map[string]pgmotest.Responder{match: rowsOf(constraintTypes,
		[]any{uint32(40003), "item_fk", "f", "shop", "item", "FOREIGN KEY (kid) REFERENCES app.kid(id) ON DELETE CASCADE", []string{"kid"},
			false, false, true, true, true, int32(0), true, "",
			"app", "kid", []string{"id"}, "a", "c", "s", ""})})
	want := pgmo.Constraint{OID: 40003, Name: "item_fk", Kind: pgmo.ConstraintForeignKey, Table: pgmo.ObjectName{Schema: "shop", Name: "item"},
		Definition: "FOREIGN KEY (kid) REFERENCES app.kid(id) ON DELETE CASCADE", Columns: []string{"kid"},
		Validated: true, Enforced: true, IsLocal: true, NoInherit: true,
		ReferencedTable: pgmo.ObjectName{Schema: "app", Name: "kid"}, ReferencedColumns: []string{"id"},
		OnUpdate: pgmo.ForeignKeyNoAction, OnDelete: pgmo.ForeignKeyCascade, Match: pgmo.ForeignKeyMatchSimple}
	keys, err := tb.ReferencingForeignKeys(t.Context())
	if err != nil || len(keys) != 1 || !reflect.DeepEqual(*keys[0], want) {
		t.Fatalf("ReferencingForeignKeys = %+v, %v; want %+v", keys, err, want)
	}
	last := lastQuery(other)
	if !reflect.DeepEqual(last.Arg(0), []uint32{30001}) || !strings.Contains(last.Text, "pco.confrelid <> co.confrelid") {
		t.Errorf("args %v, want the table's OID, and partitions' copies left out:\n%s", last.Args, last.Text)
	}
	keys, err = tb.Database().ForeignKeysReferencing(t.Context(), []pgmo.OID{30001, 30002})
	if err != nil || len(keys) != 1 || !reflect.DeepEqual(lastQuery(other).Arg(0), []uint32{30001, 30002}) {
		t.Errorf("ForeignKeysReferencing = %+v, %v; args %v", keys, err, lastQuery(other).Args)
	}
	n := len(other.Queries())
	if keys, err := tb.Database().ForeignKeysReferencing(t.Context(), nil); err != nil || keys != nil || len(other.Queries()) != n {
		t.Errorf("no tables: %+v, %v, %d statements; want nothing sent", keys, err, len(other.Queries())-n)
	}
}

// ScriptConstraint writes the comments the read gives of a constraint's copies
// after its own, one in another schema qualified whatever SchemaQualify. The
// read is keyed by the table, the kind and the name, and not sent for a DROP,
// without IncludeComments, for a constraint no child takes and for a key, whose
// copies have names of the server's choosing.
func TestScriptConstraintCopyComments(t *testing.T) {
	const copiesMatch = "WITH RECURSIVE up"
	row := func(kind string, noInherit bool) []any {
		return []any{uint32(40001), "C c", kind, "app", "kid", "DEF", []string{"id"},
			false, false, true, true, true, int32(0), noInherit, "", "", "", []string{}, "", "", "", "own"}
	}
	const (
		create = "ALTER TABLE kid ADD CONSTRAINT \"C c\" DEF;\n"
		only   = "ALTER TABLE ONLY kid ADD CONSTRAINT \"C c\" DEF;\n"
		own    = "\nCOMMENT ON CONSTRAINT \"C c\" ON kid IS 'own';\n"
		copies = "\nCOMMENT ON CONSTRAINT \"C c\" ON \"O o\".a IS 'it''s';\n\nCOMMENT ON CONSTRAINT \"C c\" ON z IS 'z';\n"
	)
	comments := pgmo.ScriptOptions{IncludeComments: true}
	for _, tc := range []struct {
		name      string
		kind      string
		noInherit bool
		o         pgmo.ScriptOptions
		want      string
		read      bool
	}{
		{"check", "c", false, comments, create + own + copies, true},
		{"not null", "n", false, comments, create + own + copies, true},
		{"foreign key", "f", false, comments, only + own + copies, true},
		{"no inherit", "c", true, comments, create + own, false},
		{"unique", "u", false, comments, only + own, false},
		{"no comments", "c", false, pgmo.ScriptOptions{}, create, false},
		{"drop", "c", false, pgmo.ScriptOptions{Verb: pgmo.ScriptDrop, IncludeComments: true}, "ALTER TABLE kid DROP CONSTRAINT \"C c\";\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := pgmotest.New(t)
			other := f.Database("appdb")
			other.On(copiesMatch, rowsOf([]uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID},
				[]any{uint32(40002), "O o", "a", "it's"}, []any{uint32(40003), "app", "z", "z"}))
			other.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, rowTable))
			other.On("WHERE co.conrelid = $1", rowsOf(constraintTypes, row(tc.kind, tc.noInherit)))
			other.On("FROM pg_catalog.pg_index i", rowsOf(indexTypes))
			got, err := pgmo.NewScripter(f.Server().DatabaseRef("appdb"), tc.o).ScriptConstraint(t.Context(), "app", "kid", "C c")
			if err != nil || got != tc.want {
				t.Errorf("err %v, script\n%s\nwant\n%s", err, got, tc.want)
			}
			read := false
			for _, q := range other.Queries() {
				if strings.Contains(q.Text, copiesMatch) {
					read = true
					if len(q.Args) != 3 || q.Arg(0) != pgmo.OID(30001) && q.Arg(0) != uint32(30001) || q.Arg(1) != tc.kind || q.Arg(2) != "C c" {
						t.Errorf("copies read with %v", q.Args)
					}
				}
			}
			if read != tc.read {
				t.Errorf("copies read: %v, want %v", read, tc.read)
			}
		})
	}
}

// A partitioned table's foreign key follows its copies that have a name of
// their own, whose comments are written once.
func TestScriptConstraintForeignKeyCopies(t *testing.T) {
	row := func(oid int, name, schema, table, comment string) []any {
		return []any{uint32(oid), name, "f", schema, table, "DEF", []string{"id"},
			false, false, true, true, oid == 40001, int32(0), false, "", "app", "r", []string{"id"}, "a", "a", "s", comment}
	}
	parent := slices.Clone(rowTable)
	parent[6] = "p"
	const (
		drop   = "ALTER TABLE kid DROP CONSTRAINT fk;\n"
		copies = "ALTER TABLE \"O o\".leaf ADD CONSTRAINT \"C c\" DEF;\n\nALTER TABLE mid ADD CONSTRAINT midk DEF;\n\n"
		create = "ALTER TABLE kid ADD CONSTRAINT fk DEF;\n"
		notes  = "\nCOMMENT ON CONSTRAINT \"C c\" ON \"O o\".leaf IS 'leaf';\n\nCOMMENT ON CONSTRAINT fk ON other IS 'other';\n"
	)
	for _, tc := range []struct {
		name string
		o    pgmo.ScriptOptions
		want string
	}{
		{"create", pgmo.ScriptOptions{IncludeComments: true}, copies + create + notes},
		{"drop and create", pgmo.ScriptOptions{Verb: pgmo.ScriptDropAndCreate}, drop + "\n" + copies + create},
		{"drop", pgmo.ScriptOptions{Verb: pgmo.ScriptDrop}, drop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := pgmotest.New(t)
			other := f.Database("appdb")
			other.On("WITH RECURSIVE copies", rowsOf(constraintTypes, row(40002, "C c", "O o", "leaf", "leaf"), row(40003, "midk", "app", "mid", "")))
			other.On("WITH RECURSIVE up", rowsOf([]uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID},
				[]any{uint32(40002), "O o", "leaf", "leaf"}, []any{uint32(40004), "app", "other", "other"}))
			other.On("WHERE co.contype = 'f' AND co.conparentid = 0", rowsOf(constraintTypes))
			other.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, parent))
			other.On("WHERE co.conrelid = $1", rowsOf(constraintTypes, row(40001, "fk", "app", "kid", "")))
			other.On("FROM pg_catalog.pg_index i", rowsOf(indexTypes))
			got, err := pgmo.NewScripter(f.Server().DatabaseRef("appdb"), tc.o).ScriptConstraint(t.Context(), "app", "kid", "fk")
			if err != nil || got != tc.want {
				t.Errorf("err %v, script\n%s\nwant\n%s", err, got, tc.want)
			}
		})
	}
}

// ScriptConstraint restates what the definition of a key does not say of the
// key's index, and nothing of the table's other indexes.
func TestScriptConstraintIndex(t *testing.T) {
	index := func(oid int, name, constraint string, exclusion bool) []any {
		return []any{uint32(oid), name, "DEF", "btree", true, false, exclusion, false, true, true,
			[]string{"id", "lower(b)"}, []string{}, "", constraint, "fast", nil, name + "'s", "", "", []int32{2}, []int32{7}, true, "", ""}
	}
	const (
		drop  = "ALTER TABLE ONLY kid DROP CONSTRAINT \"C c\";\n"
		marks = "\nALTER TABLE kid CLUSTER ON \"C c\";\n\nALTER TABLE ONLY kid REPLICA IDENTITY USING INDEX \"C c\";\n"
		space = "\nALTER INDEX \"C c\" SET TABLESPACE fast;\n"
		stats = "\nALTER INDEX \"C c\" ALTER COLUMN 2 SET STATISTICS 7;\n"
		notes = "\nCOMMENT ON INDEX \"C c\" IS 'C c''s';\n\nCOMMENT ON CONSTRAINT \"C c\" ON kid IS 'own';\n"
	)
	unique := "ALTER TABLE ONLY kid ADD CONSTRAINT \"C c\" DEF USING INDEX TABLESPACE fast;\n"
	exclude := "ALTER TABLE ONLY kid ADD CONSTRAINT \"C c\" DEF;\n"
	for _, tc := range []struct {
		name, kind string
		o          pgmo.ScriptOptions
		want       string
	}{
		{"unique", "u", pgmo.ScriptOptions{IncludeComments: true}, unique + marks + stats + notes},
		{"exclusion", "x", pgmo.ScriptOptions{IncludeComments: true}, exclude + marks + space + stats + notes},
		{"drop and create", "u", pgmo.ScriptOptions{Verb: pgmo.ScriptDropAndCreate, IncludeComments: true}, drop + "\n" + unique + marks + stats + notes},
		{"no comments", "u", pgmo.ScriptOptions{}, unique + marks + stats},
		{"drop", "u", pgmo.ScriptOptions{Verb: pgmo.ScriptDrop, IncludeComments: true}, drop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := pgmotest.New(t)
			other := f.Database("appdb")
			other.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, rowTable))
			other.On("WHERE co.conrelid = $1", rowsOf(constraintTypes, []any{uint32(40001), "C c", tc.kind, "app", "kid", "DEF", []string{"id"},
				false, false, true, true, true, int32(0), true, "", "", "", []string{}, "", "", "", "own"}))
			other.On("FROM pg_catalog.pg_index i", rowsOf(indexTypes, index(50001, "A a", "", false),
				index(50002, "B b", "other", false), index(50003, "C c", "C c", tc.kind == "x")))
			got, err := pgmo.NewScripter(f.Server().DatabaseRef("appdb"), tc.o).ScriptConstraint(t.Context(), "app", "kid", "C c")
			if err != nil || got != tc.want {
				t.Errorf("err %v, script\n%s\nwant\n%s", err, got, tc.want)
			}
		})
	}
}

// Under DROP and CREATE, ScriptConstraint gives the keys partitions have of
// their own like a partitioned table's foreign key another deferrability before
// the DROP and theirs again after the ADD, and leaves out those not like it.
// The read is not sent for another verb, table or kind of constraint.
func TestScriptConstraintPartitionForeignKeys(t *testing.T) {
	const ownMatch = "pg_partition_ancestors"
	row := func(oid int, schema, table, name, kind, onDelete string, deferrable, deferred, enforced bool) []any {
		return []any{uint32(oid), name, kind, schema, table, "DEF", []string{"id"},
			deferrable, deferred, true, enforced, true, int32(0), true, "", "app", "r", []string{"id"}, "a", onDelete, "s", ""}
	}
	const drop, add = "ALTER TABLE kid DROP CONSTRAINT fk;\n", "\nALTER TABLE kid ADD CONSTRAINT fk DEF;\n"
	alter := func(what string) string {
		return "ALTER TABLE \"O o\".a ALTER CONSTRAINT \"Z z\" " + what + ";\n\nALTER TABLE z ALTER CONSTRAINT own " + what + ";\n"
	}
	for _, tc := range []struct {
		name                 string
		table, kind          string
		verb                 pgmo.ScriptVerb
		deferrable, deferred bool
		want                 string
		read                 bool
	}{
		{"not deferrable", "p", "f", pgmo.ScriptDropAndCreate, false, false,
			alter("DEFERRABLE") + "\n" + drop + add + "\n" + alter("NOT DEFERRABLE"), true},
		{"deferrable", "p", "f", pgmo.ScriptDropAndCreate, true, false,
			alter("NOT DEFERRABLE") + "\n" + drop + add + "\n" + alter("DEFERRABLE"), true},
		{"deferred", "p", "f", pgmo.ScriptDropAndCreate, true, true,
			alter("NOT DEFERRABLE") + "\n" + drop + add + "\n" + alter("DEFERRABLE INITIALLY DEFERRED"), true},
		{"create", "p", "f", pgmo.ScriptCreate, false, false, add[1:], false},
		{"drop", "p", "f", pgmo.ScriptDrop, false, false, drop, false},
		{"check", "p", "c", pgmo.ScriptDropAndCreate, false, false, drop + add, false},
		{"ordinary table", "r", "f", pgmo.ScriptDropAndCreate, false, false,
			strings.ReplaceAll(drop+add, "TABLE kid", "TABLE ONLY kid"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := pgmotest.New(t)
			other := f.Database("appdb")
			table := slices.Clone(rowTable)
			table[6] = tc.table
			other.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, table))
			other.On("WHERE co.conrelid = $1", rowsOf(constraintTypes, row(40001, "app", "kid", "fk", tc.kind, "a", tc.deferrable, tc.deferred, true)))
			other.On("WITH RECURSIVE copies", rowsOf(constraintTypes))
			other.On(ownMatch, rowsOf(constraintTypes,
				row(40002, "O o", "a", "Z z", "f", "a", tc.deferrable, tc.deferred, true),
				row(40003, "app", "b", "cascade", "f", "c", tc.deferrable, tc.deferred, true),
				row(40004, "app", "c", "deferrable", "f", "a", !tc.deferrable, false, true),
				row(40005, "app", "d", "unenforced", "f", "a", tc.deferrable, tc.deferred, false),
				row(40006, "app", "z", "own", "f", "a", tc.deferrable, tc.deferred, true)))
			other.On("FROM pg_catalog.pg_index i", rowsOf(indexTypes))
			got, err := pgmo.NewScripter(f.Server().DatabaseRef("appdb"), pgmo.ScriptOptions{Verb: tc.verb}).ScriptConstraint(t.Context(), "app", "kid", "fk")
			if err != nil || got != tc.want {
				t.Errorf("err %v, script\n%s\nwant\n%s", err, got, tc.want)
			}
			read := slices.ContainsFunc(other.Queries(), func(q pgmotest.Query) bool { return strings.Contains(q.Text, ownMatch) })
			if read != tc.read {
				t.Errorf("partitions' keys read: %v, want %v", read, tc.read)
			}
		})
	}
}
