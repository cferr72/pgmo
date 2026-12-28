package pgmo_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// Catalog reads in its own database, zips each row's column arrays, and
// leaves out the TOAST and temporary schemas in every read.
func TestCatalog(t *testing.T) {
	f := pgmotest.New(t)
	other := f.Database("appdb")
	other.On("current_schemas", rowsOf([]uint32{pgtype.TextArrayOID}, []any{[]string{"pg_catalog", "public"}}))
	other.On("FROM pg_catalog.pg_namespace n\nWHERE", rowsOf([]uint32{pgtype.TextOID}, []any{"app"}, []any{"public"}))
	other.On("WHERE c.relkind = 'S'", rowsOf([]uint32{pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID},
		[]any{"app", "orders_id_seq", true}, []any{"app", "tickets", false}))
	other.On("FROM pg_catalog.pg_class c", rowsOf(
		[]uint32{pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.BoolArrayOID,
			pgtype.TextArrayOID, pgtype.TextArrayOID},
		[]any{"app", "orders", "table", "", "", []string{"id", "note"}, []string{"integer", "text"}, []bool{true, false}, []string{"a", ""}, []string{"", "s"}},
		[]any{"app", "orders_1", "table", "app", "orders", []string{}, []string{}, []bool{}, []string{}, []string{}},
		[]any{"app", "v", "view", "", "", []string{}, []string{}, []bool{}, []string{}, []string{}}))
	other.On("FROM pg_catalog.pg_proc p", rowsOf(
		[]uint32{pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TextArrayOID, pgtype.TextArrayOID,
			pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.Int4OID},
		[]any{uint32(42), "app", "f", "function", "SETOF record", true, []string{"a"}, []string{"integer"},
			[]string{"x", "", "a", "z"}, []string{"text", "date", "integer", "text[]"}, []string{"i", "b", "o", "v"}, int32(2)}))
	other.On("FROM pg_catalog.pg_type t", rowsOf([]uint32{pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID},
		[]any{"app", "mood", false}, []any{"app", "pos", true}))
	other.On("FROM pg_catalog.pg_constraint co", rowsOf(
		[]uint32{pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextArrayOID, pgtype.TextArrayOID, pgtype.BoolOID},
		[]any{"items_fk", "app", "items", "public", "orders", []string{"b", "a"}, []string{"id", "note"}, true}))
	readsOnlyIn(t, f, "FROM pg_catalog.pg_type t")
	got, err := f.Server().DatabaseRef("appdb").Catalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := &pgmo.Catalog{
		SearchPath: []string{"pg_catalog", "public"},
		Schemas:    []string{"app", "public"},
		Relations: []pgmo.CatalogRelation{
			{Schema: "app", Name: "orders", Kind: "table", Columns: []pgmo.CatalogColumn{
				{Name: "id", Type: "integer", NotNull: true, Identity: pgmo.IdentityAlways}, {Name: "note", Type: "text", Generated: pgmo.GeneratedStored}}},
			{Schema: "app", Name: "orders_1", Kind: "table", PartitionOf: pgmo.ObjectName{Schema: "app", Name: "orders"}},
			{Schema: "app", Name: "v", Kind: "view"},
		},
		Sequences:         []pgmo.ObjectName{{Schema: "app", Name: "orders_id_seq"}, {Schema: "app", Name: "tickets"}},
		IdentitySequences: []pgmo.ObjectName{{Schema: "app", Name: "orders_id_seq"}},
		Routines: []pgmo.CatalogRoutine{{OID: 42, Schema: "app", Name: "f", Kind: "function", Returns: "SETOF record", ReturnsSet: true,
			Arguments: []pgmo.CatalogArgument{{Name: "x", Type: "text", Mode: pgmo.ArgumentIn},
				{Type: "date", Mode: pgmo.ArgumentInOut, HasDefault: true},
				{Name: "a", Type: "integer", Mode: pgmo.ArgumentOut},
				{Name: "z", Type: "text[]", Mode: pgmo.ArgumentVariadic, HasDefault: true}},
			Columns: []pgmo.CatalogColumn{{Name: "a", Type: "integer"}}}},
		Types: []pgmo.CatalogType{{Schema: "app", Name: "mood"}, {Schema: "app", Name: "pos", Domain: true}},
		ForeignKeys: []pgmo.CatalogForeignKey{{Name: "items_fk", Table: pgmo.ObjectName{Schema: "app", Name: "items"},
			Referenced: pgmo.ObjectName{Schema: "public", Name: "orders"},
			Columns:    []string{"b", "a"}, ReferencedColumns: []string{"id", "note"}, Period: true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Catalog = %+v\nwant %+v", got, want)
	}
	for _, q := range other.Queries() {
		if strings.Contains(q.Text, "current_schemas") {
			continue
		}
		if !strings.Contains(q.Text, `!~ '^pg_(toast|temp_|toast_temp_)'`) {
			t.Errorf("no TOAST/temp schema exclusion in\n%s", q.Text)
		}
	}

	f = pgmotest.New(t)
	f.Database("appdb").On("current_schemas", pgmotest.Fail(&pgconn.PgError{Code: "42501", Message: "permission denied"}))
	_, err = f.Server().DatabaseRef("appdb").Catalog(t.Context())
	if !pgmo.IsPermissionDenied(err) || !strings.HasPrefix(err.Error(), `pgmo: read the catalog of database "appdb": `) {
		t.Errorf("refused: err = %v, want the server's 42501 wrapped once naming the read", err)
	}
}

// A refused foreign-key read is reported beside the snapshot, not instead of
// it.
func TestCatalogForeignKeysRefused(t *testing.T) {
	f := pgmotest.New(t)
	db := f.Database("appdb")
	db.On("current_schemas", rowsOf([]uint32{pgtype.TextArrayOID}, []any{[]string{"public"}}))
	db.On("FROM pg_catalog.pg_namespace n\nWHERE", rowsOf([]uint32{pgtype.TextOID}, []any{"public"}))
	db.On("FROM pg_catalog.pg_class c", rowsOf([]uint32{pgtype.TextOID}))
	db.On("FROM pg_catalog.pg_proc p", rowsOf([]uint32{pgtype.TextOID}))
	db.On("FROM pg_catalog.pg_type t", rowsOf([]uint32{pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID}, []any{"public", "mood", false}))
	db.On("FROM pg_catalog.pg_constraint co", pgmotest.Fail(&pgconn.PgError{Code: "42501", Message: "permission denied"}))
	cat, err := f.Server().DatabaseRef("appdb").Catalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(cat.Schemas) != 1 || len(cat.Types) != 1 || cat.ForeignKeys != nil {
		t.Errorf("Catalog = %+v, want the rest of the snapshot and no keys", cat)
	}
	if !pgmo.IsPermissionDenied(cat.ForeignKeysErr) || !strings.HasPrefix(cat.ForeignKeysErr.Error(), `pgmo: read the foreign keys of database "appdb": `) {
		t.Errorf("ForeignKeysErr = %v", cat.ForeignKeysErr)
	}
}
