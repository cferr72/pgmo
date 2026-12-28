package pgmo_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// IndexNames and TriggerNames read in their own database and fill every field
// from its own column.
func TestDatabaseIndexAndTriggerNames(t *testing.T) {
	const indexes, triggers = "FROM pg_catalog.pg_index i", "FROM pg_catalog.pg_trigger t"
	text, boolean := uint32(pgtype.TextOID), uint32(pgtype.BoolOID)
	f := pgmotest.New(t)
	db := f.Database("appdb")
	db.On(indexes, rowsOf([]uint32{text, text, text, text, boolean, boolean, boolean, boolean, boolean, boolean, boolean},
		[]any{"app", "t", "t_part", "btree", true, false, false, true, false, false, false},
		[]any{"app", "t", "t_pk", "btree", false, true, false, false, true, false, false},
		[]any{"app", "t1", "t1_a", "gin", false, false, true, false, false, true, false},
		[]any{"app", "t1", "t1_b", "btree", false, false, false, false, false, false, true}))
	db.On(triggers, rowsOf([]uint32{text, text, text, boolean},
		[]any{"app", "t", "tg", false}, []any{"app", "t1", "tg", true}))
	readsOnlyIn(t, f, indexes)
	readsOnlyIn(t, f, triggers)
	d := f.Server().DatabaseRef("appdb")
	table, part := pgmo.ObjectName{Schema: "app", Name: "t"}, pgmo.ObjectName{Schema: "app", Name: "t1"}

	gotIndexes, err := d.IndexNames(t.Context())
	if want := []pgmo.CatalogIndex{
		{Table: table, Name: "t_part", Method: "btree", Partitioned: true, Clusterable: true},
		{Table: table, Name: "t_pk", Method: "btree", Constraint: true, Identity: true},
		{Table: part, Name: "t1_a", Method: "gin", Attached: true, Constrainable: true},
		{Table: part, Name: "t1_b", Method: "btree", NullsNotDistinct: true},
	}; err != nil || !slices.Equal(gotIndexes, want) {
		t.Errorf("IndexNames = %+v, %v\nwant %+v", gotIndexes, err, want)
	}
	gotTriggers, err := d.TriggerNames(t.Context())
	if want := []pgmo.CatalogTrigger{{Table: table, Name: "tg"}, {Table: part, Name: "tg", Cloned: true}}; err != nil || !slices.Equal(gotTriggers, want) {
		t.Errorf("TriggerNames = %+v, %v\nwant %+v", gotTriggers, err, want)
	}

	f = pgmotest.New(t)
	refused := pgmotest.Fail(&pgconn.PgError{Code: "42501", Message: "permission denied"})
	f.Database("appdb").On(indexes, refused)
	f.Database("appdb").On(triggers, refused)
	d = f.Server().DatabaseRef("appdb")
	_, err = d.IndexNames(t.Context())
	if !pgmo.IsPermissionDenied(err) || !strings.HasPrefix(err.Error(), `pgmo: list index names of database "appdb": `) {
		t.Errorf("IndexNames refused: %v", err)
	}
	_, err = d.TriggerNames(t.Context())
	if !pgmo.IsPermissionDenied(err) || !strings.HasPrefix(err.Error(), `pgmo: list trigger names of database "appdb": `) {
		t.Errorf("TriggerNames refused: %v", err)
	}
}
