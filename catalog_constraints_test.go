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

// TableConstraints reads in its own database and fills every field from its own
// column.
func TestDatabaseTableConstraints(t *testing.T) {
	const from = "FROM pg_catalog.pg_constraint co"
	f := pgmotest.New(t)
	f.Database("appdb").On(from, rowsOf(
		[]uint32{pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.BoolOID},
		[]any{"app", "t", "t_ck", "c", true, false},
		[]any{"app", "t", "t_fk", "f", false, true},
		[]any{"app", "t", "t_nn", "n", false, false},
		[]any{"app", "t", "t_pk", "p", false, false},
		[]any{"app", "t", "t_uq", "u", false, true},
		[]any{"app", "t", "t_x", "x", false, false}))
	readsOnlyIn(t, f, from)
	got, err := f.Server().DatabaseRef("appdb").TableConstraints(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	table := pgmo.ObjectName{Schema: "app", Name: "t"}
	want := []pgmo.CatalogConstraint{
		{Table: table, Name: "t_ck", Kind: pgmo.ConstraintCheck, Inherited: true},
		{Table: table, Name: "t_fk", Kind: pgmo.ConstraintForeignKey, Deferrable: true},
		{Table: table, Name: "t_nn", Kind: pgmo.ConstraintNotNull},
		{Table: table, Name: "t_pk", Kind: pgmo.ConstraintPrimaryKey},
		{Table: table, Name: "t_uq", Kind: pgmo.ConstraintUnique, Deferrable: true},
		{Table: table, Name: "t_x", Kind: pgmo.ConstraintExclusion},
	}
	if !slices.Equal(got, want) {
		t.Errorf("TableConstraints = %+v\nwant %+v", got, want)
	}

	f = pgmotest.New(t)
	f.Database("appdb").On(from, pgmotest.Fail(&pgconn.PgError{Code: "42501", Message: "permission denied"}))
	_, err = f.Server().DatabaseRef("appdb").TableConstraints(t.Context())
	if !pgmo.IsPermissionDenied(err) || !strings.HasPrefix(err.Error(), `pgmo: list table constraints of database "appdb": `) {
		t.Errorf("refused: err = %v, want the server's 42501 wrapped once naming the read", err)
	}
}
