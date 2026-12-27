package pgmo_test

import (
	"database/sql/driver"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// valuer is a driver.Valuer, as a caller's own type may be.
type valuer struct{ v driver.Value }

func (v valuer) Value() (driver.Value, error) { return v.v, nil }

// stringer is a fmt.Stringer.
type stringer string

func (s stringer) String() string { return string(s) }

// CopyColumn.Text: each Go value's text for each kind of column, and the
// values it refuses.
func TestCopyColumnText(t *testing.T) {
	col := func(oid uint32, typ string) pgmo.CopyColumn {
		return pgmo.CopyColumn{Name: "c", Type: typ, BaseTypeOID: pgmo.OID(oid)}
	}
	var (
		integer  = col(pgtype.Int4OID, "integer")
		smallint = col(pgtype.Int2OID, "smallint")
		numeric  = col(pgtype.NumericOID, "numeric")
		money    = col(790, "money")
		float8   = col(pgtype.Float8OID, "double precision")
		text     = col(pgtype.TextOID, "text")
		varchar  = col(pgtype.VarcharOID, "character varying(5)")
		bytea    = col(pgtype.ByteaOID, "bytea")
		date     = col(pgtype.DateOID, "date")
		tstz     = col(pgtype.TimestamptzOID, "timestamp with time zone")
		ts       = col(pgtype.TimestampOID, "timestamp without time zone")
		interval = col(pgtype.IntervalOID, "interval")
		textArr  = col(pgtype.TextArrayOID, "text[]")
		jsonb    = col(pgtype.JSONBOID, "jsonb")
		uuid     = col(pgtype.UUIDOID, "uuid")
		boolean  = col(pgtype.BoolOID, "boolean")
		enum     = col(90001, "app.mood") // no type pgx knows
	)
	at := time.Date(2026, 12, 2, 10, 11, 12, 345678000, time.FixedZone("", 3600))
	str := "s"
	for _, c := range []struct {
		col  pgmo.CopyColumn
		v    any
		want string
	}{
		{integer, 42, "42"},
		{integer, "42", "42"},
		{integer, 3.0, "3"},
		{integer, uint8(7), "7"},
		{numeric, 1.25, "1.25"},
		{numeric, 1e21, "1000000000000000000000"},
		{numeric, math.NaN(), "NaN"},
		{numeric, math.Inf(-1), "-Infinity"},
		{money, 1000000.0, "1000000"},
		{money, float32(2500000), "2500000"},
		{money, 0.00001, "0.00001"},
		{money, -1234.5, "-1234.5"},
		{money, valuer{1000000.0}, "1000000"},
		{float8, 1e300, "1e+300"},
		{float8, math.Inf(1), "Infinity"},
		{float8, float32(0.1), "0.1"},
		{text, 5, "5"},
		{text, true, "true"},
		{text, &str, "s"},
		{text, at, "2026-12-02T10:11:12.345678+01:00"},
		{text, []byte("raw"), "raw"},
		{varchar, stringer("abc"), "abc"},
		{bytea, []byte{0, 1, 0xff}, `\x0001ff`},
		{bytea, "\\x00", "\\x00"},
		{date, at, "2026-12-02"},
		{date, time.Date(-5, 2, 3, 0, 0, 0, 0, time.UTC), "0006-02-03 BC"},
		{tstz, at, "2026-12-02 09:11:12.345678Z"},
		{ts, at, "2026-12-02 10:11:12.345678"},
		{interval, 90 * time.Minute, "01:30:00"},
		{textArr, []string{"a", "b c", `"`}, `{a,"b c","\""}`},
		{jsonb, map[string]any{"k": 1}, `{"k":1}`},
		{jsonb, `{"raw": true}`, `{"raw": true}`},
		{uuid, [16]byte{1}, "01000000-0000-0000-0000-000000000000"},
		{boolean, true, "t"},
		{enum, "happy", "happy"},
		{enum, stringer("sad"), "sad"},
		{enum, valuer{"ok"}, "ok"},
		{enum, 3, "3"},
	} {
		got, null, err := c.col.Text(c.v)
		if err != nil || null || got != c.want {
			t.Errorf("%s ← %T %v: got %q, null %t, %v; want %q", c.col.Type, c.v, c.v, got, null, err, c.want)
		}
	}

	for _, v := range []any{nil, valuer{nil}, (*string)(nil), []byte(nil), pgtype.Int4{}} {
		if _, null, err := integer.Text(v); !null || err != nil {
			t.Errorf("%T %v: null %t, %v; want NULL", v, v, null, err)
		}
	}

	for _, c := range []struct {
		col  pgmo.CopyColumn
		v    any
		want string
	}{
		{integer, 3.5, "3.5 has a fraction"},
		{integer, math.NaN(), "NaN has a fraction or is not finite"},
		{money, math.NaN(), "NaN is not finite"},
		{money, math.Inf(1), "Infinity is not finite"},
		{money, float32(math.Inf(-1)), "-Infinity is not finite"},
		{smallint, 70000, "greater than maximum value for int2"},
		{text, "a\x00b", "NUL byte"},
		{text, "a\xffb", "not valid UTF-8"},
		{enum, struct{}{}, "has no text form for a app.mood column"},
		{integer, struct{}{}, "cannot be written to a integer column"},
	} {
		_, _, err := c.col.Text(c.v)
		var ve *pgmo.CopyValueError
		if !errors.As(err, &ve) || !errors.Is(err, pgmo.ErrInvalidRequest) || !strings.Contains(err.Error(), c.want) ||
			ve.Column != "c" || ve.Row != 0 {
			t.Errorf("%s ← %T %v: got %v, want a CopyValueError with %q", c.col.Type, c.v, c.v, err, c.want)
		}
	}
	if got := (&pgmo.CopyValueError{Row: 3, Column: "A b", Reason: "why"}).Error(); got != `row 3, column "A b": why` {
		t.Errorf("Error() = %q", got)
	}
}

// What each COPY method refuses before sending anything, and that pgmotest's
// fake, which has no pgx session, is refused the COPY itself.
func TestCopyRefusals(t *testing.T) {
	f := pgmotest.New(t)
	db := f.Server().DatabaseRef(f.CurrentDatabase)
	tgt := pgmo.CopyTarget{Schema: "app", Table: "t"}
	ctx := t.Context()
	sctx, _ := pgmo.WithScript(ctx)
	rows := pgmo.SliceRows([][]any{{1}})
	sent := len(f.Queries())

	for _, c := range []struct {
		name string
		err  error
		want error
		text string
	}{
		{"no schema", func() error { _, err := db.CopyColumns(ctx, pgmo.CopyTarget{Table: "t"}); return err }(),
			pgmo.ErrInvalidRequest, "needs a schema and a table"},
		{"empty column", func() error {
			_, err := db.CopyFrom(ctx, pgmo.CopyTarget{Schema: "app", Table: "t", Columns: []string{""}}, rows)
			return err
		}(), pgmo.ErrInvalidRequest, "an empty column name"},
		{"nil rows", func() error { _, err := db.CopyFrom(ctx, tgt, nil); return err }(), pgmo.ErrInvalidRequest, "rows is nil"},
		{"nil reader", func() error { _, err := db.CopyFromReader(ctx, tgt, nil, pgmo.CopyOptions{}); return err }(),
			pgmo.ErrInvalidRequest, "the reader is nil"},
		{"nil writer", func() error { _, err := db.CopyTo(ctx, nil, tgt, pgmo.CopyOptions{}); return err }(),
			pgmo.ErrInvalidRequest, "the writer is nil"},
		{"bad options", func() error {
			_, err := db.CopyFromReader(ctx, tgt, strings.NewReader(""), pgmo.CopyOptions{Format: "xml"})
			return err
		}(), pgmo.ErrInvalidRequest, "unknown Format"},
		{"two statements", func() error {
			_, err := db.CopyQueryTo(ctx, io.Discard, "SELECT 1; DELETE FROM t", pgmo.CopyOptions{})
			return err
		}(), pgmo.ErrInvalidRequest, "more than one statement; COPY takes one"},
		{"a parameter", func() error { _, err := db.CopyQueryTo(ctx, io.Discard, "SELECT $1", pgmo.CopyOptions{}); return err }(),
			pgmo.ErrInvalidRequest, "COPY cannot bind"},
		{"scripted load", func() error { _, err := db.CopyFrom(sctx, tgt, rows); return err }(),
			pgmo.ErrUnsupported, "not SQL a script can hold"},
		{"scripted reader load", func() error {
			_, err := db.CopyFromReader(sctx, tgt, strings.NewReader(""), pgmo.CopyOptions{})
			return err
		}(), pgmo.ErrUnsupported, "not SQL a script can hold"},
		{"scripted query export", func() error { _, err := db.CopyQueryTo(sctx, io.Discard, "SELECT 1", pgmo.CopyOptions{}); return err }(),
			pgmo.ErrInvalidRequest, "a script cannot capture"},
	} {
		if !errors.Is(c.err, c.want) || !strings.Contains(c.err.Error(), c.text) {
			t.Errorf("%s: got %v, want %v with %q", c.name, c.err, c.want, c.text)
		}
	}
	if n := len(f.Queries()); n != sent {
		t.Errorf("the refusals sent %d statements", n-sent)
	}

	// The fake answers the column read; the COPY needs a session it lacks.
	f.On("WITH RECURSIVE col", pgmotest.Rows(
		[]any{"a", "integer", uint32(23), false, false},
		[]any{"g", "integer", uint32(23), true, false},
	))
	cols, err := db.CopyColumns(ctx, tgt)
	if err != nil || len(cols) != 1 || cols[0].Name != "a" {
		t.Errorf("CopyColumns: %+v, %v; want a alone (g is generated)", cols, err)
	}
	if _, err := db.CopyColumns(ctx, pgmo.CopyTarget{Schema: "app", Table: "t", Columns: []string{"A"}}); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("a column in another case: %v, want ErrNotFound", err)
	}
	if _, err := db.CopyFrom(ctx, tgt, rows); !errors.Is(err, pgmo.ErrUnsupported) || !strings.Contains(err.Error(), "needs a pgx session") {
		t.Errorf("CopyFrom on the fake: %v, want ErrUnsupported", err)
	}
	if _, err := db.CopyTo(ctx, io.Discard, tgt, pgmo.CopyOptions{}); !errors.Is(err, pgmo.ErrUnsupported) {
		t.Errorf("CopyTo on the fake: %v, want ErrUnsupported", err)
	}
}
