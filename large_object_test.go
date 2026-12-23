package pgmo_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

const largeObjectMatch = "FROM pg_catalog.pg_largeobject_metadata m"

// LargeObjectByOID binds the OID, fills every field from the database's own
// pool, names itself to GRANT by its OID, and tells a missing object from a
// failed read.
func TestLargeObjectByOID(t *testing.T) {
	loTypes := append(append([]uint32{pgtype.OIDOID, pgtype.TextOID}, aclTypes...), pgtype.TextOID)
	f := pgmotest.New(t)
	other := f.Database("appdb")
	other.On(largeObjectMatch, rowsOf(loTypes, []any{uint32(4000000000), "own",
		[]string{"own", "app"}, []string{"own", "own"}, []string{"UPDATE", "SELECT"}, []bool{false, true}, "a scan"}))
	d := f.Server().DatabaseRef("appdb")
	l, err := d.LargeObjectByOID(t.Context(), 4000000000)
	if err != nil {
		t.Fatal(err)
	}
	want := []pgmo.PrivilegeGrant{{Grantee: "own", Grantor: "own", Privilege: pgmo.PrivilegeUpdate},
		{Grantee: "app", Grantor: "own", Privilege: pgmo.PrivilegeSelect, Grantable: true}}
	if l.Database() != d || l.OID != 4000000000 || l.Owner != "own" || l.Comment != "a scan" || !reflect.DeepEqual(l.Privileges, want) {
		t.Errorf("= %+v", l)
	}
	if s := l.Securable(); !reflect.DeepEqual(s, pgmo.Securable{Kind: pgmo.SecurableLargeObject, Name: "4000000000"}) {
		t.Errorf("Securable() = %+v", s)
	}
	if q := lastQuery(other); !strings.HasSuffix(q.Text, "WHERE m.oid = $1::pg_catalog.oid") || q.Arg(0) != pgmo.OID(4000000000) {
		t.Errorf("OID not bound as $1: args %v\n%s", q.Args, q.Text)
	}

	f = pgmotest.New(t)
	f.Database("appdb").On(largeObjectMatch, rowsOf(loTypes))
	d = f.Server().DatabaseRef("appdb")
	if _, err := d.LargeObjectByOID(t.Context(), 7); !errors.Is(err, pgmo.ErrNotFound) ||
		!strings.Contains(err.Error(), `large object 7 not found in database "appdb"`) {
		t.Errorf("missing: %v", err)
	}
	f = pgmotest.New(t)
	f.Database("appdb").On(largeObjectMatch, pgmotest.Fail(&pgconn.PgError{Code: "57014", Message: "canceled"}))
	d = f.Server().DatabaseRef("appdb")
	if _, err := d.LargeObjectByOID(t.Context(), 7); err == nil || errors.Is(err, pgmo.ErrNotFound) ||
		!strings.HasPrefix(err.Error(), "pgmo: read large object 7 of database ") {
		t.Errorf("server error: %v", err)
	}
}

// ParameterPrivileges reads one grant a row, the name bound, nil for none.
func TestParameterPrivileges(t *testing.T) {
	ptypes := []uint32{pgtype.TextOID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID}
	f := pgmotest.New(t)
	f.On("FROM pg_catalog.pg_parameter_acl p", rowsOf(ptypes, []any{"", "postgres", "SET", false}, []any{"app", "postgres", "ALTER SYSTEM", true}))
	s := f.Server()
	got, err := s.ParameterPrivileges(t.Context(), "Work_Mem")
	want := []pgmo.PrivilegeGrant{{Grantor: "postgres", Privilege: pgmo.PrivilegeSet},
		{Grantee: "app", Grantor: "postgres", Privilege: pgmo.PrivilegeAlterSystem, Grantable: true}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("= %+v, %v", got, err)
	}
	if q := lastQuery(f); q.Arg(0) != "Work_Mem" || !strings.Contains(q.Text, `pg_catalog.lower($1::pg_catalog.text COLLATE pg_catalog."C")`) {
		t.Errorf("name not bound and folded: args %v\n%s", q.Args, q.Text)
	}
	f = pgmotest.New(t)
	f.On("FROM pg_catalog.pg_parameter_acl p", rowsOf(ptypes))
	if got, err := f.Server().ParameterPrivileges(t.Context(), "work_mem"); err != nil || got != nil {
		t.Errorf("none granted: %+v, %v", got, err)
	}
}
