package pgmo

import (
	"database/sql"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// TestCopyTimeToText: a time is RFC 3339 in a string column, a string array
// and a type pgx does not know, however it is wrapped: never its String,
// which holds the monotonic clock for a time from time.Now.
func TestCopyTimeToText(t *testing.T) {
	at := time.Now() // not .In or .UTC, which drop the monotonic clock
	want := at.Format(time.RFC3339Nano)
	pat := &at
	scalars := map[string]any{
		"time.Time":           at,
		"*time.Time":          &at,
		"sql.NullTime":        sql.NullTime{Time: at, Valid: true},
		"*sql.NullTime":       &sql.NullTime{Time: at, Valid: true},
		"sql.Null[time.Time]": sql.Null[time.Time]{V: at, Valid: true},
		"pgtype.Timestamptz":  pgtype.Timestamptz{Time: at, Valid: true},
	}
	strs := map[string]uint32{"text": pgtype.TextOID, "varchar": pgtype.VarcharOID, "char(40)": pgtype.BPCharOID, "name": pgtype.NameOID}
	check := func(typ string, oid uint32, form string, v any, want string) {
		t.Helper()
		if text, null, err := (CopyColumn{Name: "c", Type: typ, BaseTypeOID: OID(oid)}).Text(v); text != want || null || err != nil {
			t.Errorf("%s ← %s: %q, null %t, %v; want %q", typ, form, text, null, err, want)
		}
	}
	for form, v := range scalars {
		for typ, oid := range strs {
			check(typ, oid, form, v, want)
		}
		check("app.stamp", 999999, form, v, want)
	}
	for typ, oid := range strs {
		check(typ, oid, "**time.Time", &pat, want)
	}

	array := "{" + want + "}"
	for form, v := range map[string]any{
		"[]time.Time":    []time.Time{at},
		"[]*time.Time":   []*time.Time{&at},
		"[]any":          []any{at},
		"[]sql.NullTime": []sql.NullTime{{Time: at, Valid: true}},
	} {
		check("text[]", pgtype.TextArrayOID, form, v, array)
		check("varchar[]", pgtype.VarcharArrayOID, form, v, array)
	}
	check("text[]", pgtype.TextArrayOID, "a nil *time.Time", []*time.Time{&at, nil}, "{"+want+",NULL}")

	for _, v := range []any{(*time.Time)(nil), sql.NullTime{}, pgtype.Timestamptz{}} {
		for _, oid := range []uint32{pgtype.TextOID, 999999} {
			if text, null, err := (CopyColumn{Name: "c", BaseTypeOID: OID(oid)}).Text(v); !null || err != nil {
				t.Errorf("%d ← nil %T: %q, null %t, %v; want NULL", oid, v, text, null, err)
			}
		}
	}
}
