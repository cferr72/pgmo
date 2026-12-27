package pgmo

// copy_value.go is COPY's value converters: how a Go value becomes the text
// a column takes in COPY's text format, checked before it is sent (P6.7).
//
// Database.CopyFrom sends rows as COPY text, not pgx's binary COPY: the
// binary format needs a pgx codec for every column's type, which an enum, a
// domain over one, citext, hstore or any other type pgx has not been told
// of lacks — and a management tool loads into whatever table it is shown.
// Text is what the server parses for every type, as psql's \copy sends it.
// So each value is turned into the server's text form here: pgx's own text
// encoders for the types it knows (arrays, json, uuid, timestamps, …), plain
// formatting otherwise, and a string as it is, for the server to parse.
//
// The server checks what it parses and names the row and column of a value
// it refuses (CONTEXT "COPY t, line 3, column a: …"), so the converters do
// not repeat its checks. They refuse what would be stored wrong or cannot be
// sent at all: a fraction bound for an integer column (pgx would truncate
// 3.5 to 3), a NUL byte or invalid UTF-8 (PostgreSQL text holds neither),
// and a Go type with no text form.

import (
	"database/sql/driver"
	"encoding/hex"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgsql"
)

// moneyOID is money's OID, which pgtype does not name.
const moneyOID = 790

// CopyColumn is a column COPY loads, as Database.CopyColumns reads it and
// its Text converts values for it.
type CopyColumn struct {
	// Name is the column's name.
	Name string

	// Type is the column's declared type as format_type renders it
	// ("character varying(20)", "app.mood", "integer[]").
	Type string

	// BaseTypeOID is the OID of the column's type with every domain
	// unwrapped: a domain's values are written as its base type's. The
	// converter picks the text form by it.
	BaseTypeOID OID

	// Generated is a generated column, which COPY FROM cannot write: it is
	// left out when the columns are not named, and refused by the server
	// when they are.
	Generated bool

	// NotNull is the column's NOT NULL.
	NotNull bool
}

// CopyValueError is a value Database.CopyFrom, or CopyColumn.Text, refused
// before it reached the server. It wraps ErrInvalidRequest.
type CopyValueError struct {
	// Row is the 1-based row of the load; 0 when the value was converted
	// outside one.
	Row int64

	// Column is the column's name; empty when the CopyColumn had none.
	Column string

	// Reason says what is wrong with the value: "3.5 has a fraction, which
	// an integer column cannot hold".
	Reason string
}

func (e *CopyValueError) Error() string {
	var b strings.Builder
	if e.Row > 0 {
		fmt.Fprintf(&b, "row %d, ", e.Row)
	}
	if e.Column != "" {
		b.WriteString("column ")
		b.WriteString(pgsql.QuoteIdent(e.Column))
		b.WriteString(": ")
	}
	b.WriteString(e.Reason)
	return b.String()
}

func (e *CopyValueError) Unwrap() error { return ErrInvalidRequest }

// copyMaps hands out pgx type maps for the text encoders: a Map memoises
// its encode plans and is not safe for concurrent use, and building one
// registers every built-in type, too slow to do per value.
var copyMaps = sync.Pool{New: func() any {
	m := pgtype.NewMap()
	for _, oid := range []uint32{pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.OIDOID} {
		if t, ok := m.TypeForOID(oid); ok {
			m.RegisterType(&pgtype.Type{Name: t.Name, OID: oid, Codec: wholeCodec{t.Codec}})
		}
	}
	for _, oid := range []uint32{pgtype.TextOID, pgtype.VarcharOID, pgtype.BPCharOID, pgtype.NameOID} {
		if t, ok := m.TypeForOID(oid); ok {
			m.RegisterType(&pgtype.Type{Name: t.Name, OID: oid, Codec: timeTextCodec{t.Codec}})
		}
	}
	return m
}}

// timeTextCodec is a string type's codec writing a time.Time as plainText
// does, where pgx takes its String: a form for debugging, which ends in the
// monotonic clock ("m=+0.002") for a time from time.Now. pgx reaches it for
// a time behind a pointer or a driver.Valuer and for an array's elements.
type timeTextCodec struct{ pgtype.Codec }

func (c timeTextCodec) PlanEncode(m *pgtype.Map, oid uint32, format int16, value any) pgtype.EncodePlan {
	switch value.(type) {
	case time.Time, *time.Time:
		return timeTextPlan{}
	}
	return c.Codec.PlanEncode(m, oid, format, value)
}

type timeTextPlan struct{}

func (timeTextPlan) Encode(value any, buf []byte) ([]byte, error) {
	t, ok := plainText(value)
	if !ok { // a nil *time.Time
		return nil, nil
	}
	return append(buf, t...), nil
}

// wholeCodec is an integer type's codec refusing a float that is not a whole
// number in int64's range, which pgx's own converts with int64(f): 3.7 to 3,
// NaN to whatever the CPU makes of it. pgx reaches it for a float behind a
// pointer, a named type or a driver.Valuer, and for the elements of an array
// and the bounds of a range, which floatText never sees.
type wholeCodec struct{ pgtype.Codec }

func (c wholeCodec) PlanEncode(m *pgtype.Map, oid uint32, format int16, value any) pgtype.EncodePlan {
	plan := c.Codec.PlanEncode(m, oid, format, value)
	if _, _, isFloat := floatValue(value); plan == nil || !isFloat {
		return plan
	}
	return wholePlan{plan}
}

type wholePlan struct{ pgtype.EncodePlan }

func (p wholePlan) Encode(value any, buf []byte) ([]byte, error) {
	if f, bits, ok := floatValue(value); ok {
		switch {
		case math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f):
			return nil, invalidf("%s has a fraction or is not finite, which an integer column cannot hold",
				strconv.FormatFloat(f, 'g', -1, bits))
		case f < -1<<63 || f >= 1<<63:
			return nil, invalidf("%s is out of range for an integer column", strconv.FormatFloat(f, 'g', -1, bits))
		}
	}
	return p.EncodePlan.Encode(value, buf)
}

// floatValue is the float in v as pgx hands it to an integer codec — its own
// wrapper of a Go float, a pgtype.Float8 or Float4, or a pointer to one — and
// its size in bits. ok is false for any other type. An invalid Float8 or a
// nil pointer, which pgx writes as NULL, is 0.
func floatValue(v any) (f float64, bits int, ok bool) {
	switch x := v.(type) {
	case pgtype.Float8:
		return validFloat(x.Float64, x.Valid), 64, true
	case *pgtype.Float8:
		if x == nil {
			return 0, 64, true
		}
		return validFloat(x.Float64, x.Valid), 64, true
	case pgtype.Float4:
		return validFloat(float64(x.Float32), x.Valid), 32, true
	case *pgtype.Float4:
		if x == nil {
			return 0, 32, true
		}
		return validFloat(float64(x.Float32), x.Valid), 32, true
	}
	if rv := reflect.ValueOf(v); rv.CanFloat() {
		return rv.Float(), rv.Type().Bits(), true
	}
	return 0, 0, false
}

func validFloat(f float64, valid bool) float64 {
	if !valid {
		return 0
	}
	return f
}

// Text returns v as COPY's text format takes it for c, unescaped — the text
// the server parses as c's type — or null for SQL NULL. A nil v, a nil
// pointer, slice or map, and a driver.Valuer whose Value is nil, is NULL.
// Otherwise, in this order:
//
//   - a string is sent as it is, and so is a []byte, except to a bytea
//     column, where it is the bytes (sent as \x hex);
//   - a float bound for an integer column must be whole and finite (pgx
//     would truncate 3.5 to 3), also behind a pointer, a named type or a
//     driver.Valuer and in an array or a range; for numeric, its shortest decimal form, NaN
//     and ±Infinity included; for money the same, but NaN and ±Infinity are
//     refused, as money has neither; for any other column its shortest form
//     ('g');
//   - to a string column (text, varchar, char, name), a bool, an integer or
//     a time.Time as below, the time also behind a pointer or a
//     driver.Valuer and in an array;
//   - for a column whose type pgx knows, pgx's own text encoding: arrays from slices, json and jsonb from any value
//     (marshalled), uuid from [16]byte, date, time, timestamp and
//     timestamptz from time.Time (BC years and the zone as the type wants
//     them), interval from time.Duration, integers range-checked for int2
//     and int4, and the rest pgx encodes;
//   - otherwise — an enum, a domain over a type pgx does not know, an
//     extension's type — an integer or a bool as its decimal
//     or true/false text, a time.Time or a pointer to one as RFC 3339, a
//     driver.Valuer's Value, a fmt.Stringer's String.
//
// A value none of these takes, or one pgx refuses, is a *CopyValueError, and
// so is text holding a NUL byte or invalid UTF-8, which PostgreSQL text
// cannot hold. The server parses what is sent and refuses, naming the row
// and column, what its type does not accept.
//
// The server reads money text by the session's lc_monetary: where that has a
// decimal comma, 12.5 is misread, whatever its form. A caller sending floats
// to a money column sets lc_monetary to C for the load (Setting.SetLocal).
func (c CopyColumn) Text(v any) (text string, null bool, err error) {
	refuse := func(format string, args ...any) (string, bool, error) {
		return "", false, &CopyValueError{Column: c.Name, Reason: fmt.Sprintf(format, args...)}
	}
	text, null, reason := c.text(v, 0)
	switch {
	case reason != "":
		return refuse("%s", reason)
	case null:
		return "", true, nil
	case strings.IndexByte(text, 0) >= 0:
		return refuse("the value holds a NUL byte, which PostgreSQL text cannot hold")
	case !utf8.ValidString(text):
		return refuse("the value is not valid UTF-8")
	}
	return text, false, nil
}

// text is Text before the text is checked: the text, NULL, or why v cannot
// be converted. depth bounds the driver.Valuer unwrapping.
func (c CopyColumn) text(v any, depth int) (string, bool, string) {
	oid := uint32(c.BaseTypeOID)
	switch x := v.(type) {
	case nil:
		return "", true, ""
	case string:
		return x, false, ""
	case []byte:
		if x == nil {
			return "", true, ""
		}
		if oid == pgtype.ByteaOID {
			return `\x` + hex.EncodeToString(x), false, ""
		}
		return string(x), false, ""
	case float64:
		return c.floatText(x, 64)
	case float32:
		return c.floatText(float64(x), 32)
	}

	// A string column takes the plain text of a number, a bool or a time,
	// which pgx would refuse it; a pointer or a Valuer still goes to pgx.
	if copyStringType(oid) {
		if t, ok := plainText(v); ok {
			return t, false, ""
		}
	}
	m := copyMaps.Get().(*pgtype.Map)
	_, known := m.TypeForOID(oid)
	var buf []byte
	var err error
	if known {
		buf, err = m.Encode(oid, pgtype.TextFormatCode, v, nil)
	}
	copyMaps.Put(m)
	switch {
	case known && err == nil && buf == nil:
		return "", true, "" // pgx encodes a nil pointer, a Valid: false, as NULL
	case known && err == nil:
		return string(buf), false, ""
	case known:
		return "", false, fmt.Sprintf("a %T cannot be written to a %s column: %v", v, c.typeName(), err)
	}

	// A type pgx does not know: an enum, a domain over one, an extension's.
	if nilIsNull(v) {
		return "", true, ""
	}
	if t, ok := plainText(v); ok {
		return t, false, ""
	}
	switch x := v.(type) {
	case driver.Valuer:
		if depth > 0 {
			break
		}
		dv, err := x.Value()
		if err != nil {
			return "", false, fmt.Sprintf("a %T's Value failed: %v", v, err)
		}
		return c.text(dv, depth+1)
	case fmt.Stringer:
		return x.String(), false, ""
	}
	return "", false, fmt.Sprintf("a %T has no text form for a %s column", v, c.typeName())
}

var valuerType = reflect.TypeFor[driver.Valuer]()

// nilIsNull reports whether v is a nil pointer, slice or map to write as
// NULL, as pgx does for the types it knows. Only a Value method that takes
// the nil itself is still asked, as database/sql and pgx do: one declared on
// what a pointer points to, like its String method, would panic, on pgconn's
// goroutine where no caller can recover it.
func nilIsNull(v any) bool {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map:
		if !rv.IsNil() {
			return false
		}
	default:
		return false
	}
	t := rv.Type()
	return !t.Implements(valuerType) || t.Kind() == reflect.Pointer && t.Elem().Implements(valuerType)
}

// plainText is v's text when it is a bool, an integer, or a time.Time or a
// non-nil pointer to one: true or false, its decimal digits, RFC 3339.
func plainText(v any) (string, bool) {
	switch x := v.(type) {
	case bool:
		return strconv.FormatBool(x), true
	case int:
		return strconv.FormatInt(int64(x), 10), true
	case int8:
		return strconv.FormatInt(int64(x), 10), true
	case int16:
		return strconv.FormatInt(int64(x), 10), true
	case int32:
		return strconv.FormatInt(int64(x), 10), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case uint:
		return strconv.FormatUint(uint64(x), 10), true
	case uint8:
		return strconv.FormatUint(uint64(x), 10), true
	case uint16:
		return strconv.FormatUint(uint64(x), 10), true
	case uint32:
		return strconv.FormatUint(uint64(x), 10), true
	case uint64:
		return strconv.FormatUint(x, 10), true
	case time.Time:
		return x.Format(time.RFC3339Nano), true
	case *time.Time:
		if x != nil {
			return x.Format(time.RFC3339Nano), true
		}
	}
	return "", false
}

// floatText is f for c: whole and finite for an integer column, its
// shortest decimal for numeric and money (which takes no exponent, and has
// no NaN or infinity), its shortest form otherwise.
func (c CopyColumn) floatText(f float64, bits int) (string, bool, string) {
	switch oid := uint32(c.BaseTypeOID); oid {
	case pgtype.Int2OID, pgtype.Int4OID, pgtype.Int8OID, pgtype.OIDOID:
		if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
			return "", false, fmt.Sprintf("%s has a fraction or is not finite, which an integer column cannot hold",
				strconv.FormatFloat(f, 'g', -1, bits))
		}
		return strconv.FormatFloat(f, 'f', 0, bits), false, ""
	case pgtype.NumericOID:
		if t, ok := specialFloat(f); ok {
			return t, false, ""
		}
		return strconv.FormatFloat(f, 'f', -1, bits), false, ""
	case moneyOID:
		if t, ok := specialFloat(f); ok {
			return "", false, t + " is not finite, which a money column cannot hold"
		}
		return strconv.FormatFloat(f, 'f', -1, bits), false, ""
	}
	if t, ok := specialFloat(f); ok {
		return t, false, ""
	}
	return strconv.FormatFloat(f, 'g', -1, bits), false, ""
}

// specialFloat is f's text when it is NaN or infinite, as the server writes
// them for float and numeric.
func specialFloat(f float64) (string, bool) {
	switch {
	case math.IsNaN(f):
		return "NaN", true
	case math.IsInf(f, 1):
		return "Infinity", true
	case math.IsInf(f, -1):
		return "-Infinity", true
	}
	return "", false
}

// typeName is c's type for a message: its declared type, or its base
// type's OID when it was built without one.
func (c CopyColumn) typeName() string {
	if c.Type != "" {
		return c.Type
	}
	return fmt.Sprintf("type %d", c.BaseTypeOID)
}

// copyStringType reports a string type pgx's encoders know but would refuse
// a number or a bool for (text, varchar, char(n), name, "char"): those take
// the plain formatting first.
func copyStringType(oid uint32) bool {
	switch oid {
	case pgtype.TextOID, pgtype.VarcharOID, pgtype.BPCharOID, pgtype.NameOID, pgtype.QCharOID:
		return true
	}
	return false
}

// copyTextField appends text to b escaped for COPY's text format (tab as the
// delimiter): a backslash, and the newline, carriage return and tab that
// would end the field or the row, as backslash sequences.
func copyTextField(b []byte, text string) []byte {
	for i := 0; i < len(text); i++ {
		switch ch := text[i]; ch {
		case '\\':
			b = append(b, '\\', '\\')
		case '\n':
			b = append(b, '\\', 'n')
		case '\r':
			b = append(b, '\\', 'r')
		case '\t':
			b = append(b, '\\', 't')
		default:
			b = append(b, ch)
		}
	}
	return b
}
