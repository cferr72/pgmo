package pgmo

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"math"
	"math/big"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

type namedFloat float64

type floatValuer struct{ f float64 }

func (v floatValuer) Value() (driver.Value, error) { return v.f, nil }

// TestCopyIndirectFloatToInteger: a float that is not a whole number in range
// is refused for an integer column however it is wrapped, not truncated as
// pgx would; a whole one is written.
func TestCopyIndirectFloatToInteger(t *testing.T) {
	scalars := map[string]func(float64) any{
		"*float64":          func(f float64) any { return &f },
		"**float64":         func(f float64) any { p := &f; return &p },
		"*float32":          func(f float64) any { g := float32(f); return &g },
		"named":             func(f float64) any { return namedFloat(f) },
		"sql.NullFloat64":   func(f float64) any { return sql.NullFloat64{Float64: f, Valid: true} },
		"sql.Null[float64]": func(f float64) any { return sql.Null[float64]{V: f, Valid: true} },
		"driver.Valuer":     func(f float64) any { return floatValuer{f} },
		"pgtype.Float8":     func(f float64) any { return pgtype.Float8{Float64: f, Valid: true} },
		"*pgtype.Float8":    func(f float64) any { return &pgtype.Float8{Float64: f, Valid: true} },
		"pgtype.Float4":     func(f float64) any { return pgtype.Float4{Float32: float32(f), Valid: true} },
		"*pgtype.Float4":    func(f float64) any { return &pgtype.Float4{Float32: float32(f), Valid: true} },
	}
	arrays := map[string]func(float64) any{
		"[]float64":       func(f float64) any { return []float64{f} },
		"[]float32":       func(f float64) any { return []float32{float32(f)} },
		"[]*float64":      func(f float64) any { return []*float64{&f} },
		"[]any":           func(f float64) any { return []any{f} },
		"[]named":         func(f float64) any { return []namedFloat{namedFloat(f)} },
		"[]pgtype.Float8": func(f float64) any { return []pgtype.Float8{{Float64: f, Valid: true}} },
		"pgtype.Array": func(f float64) any {
			return pgtype.Array[float64]{Elements: []float64{f}, Dims: []pgtype.ArrayDimension{{Length: 1, LowerBound: 1}}, Valid: true}
		},
	}
	floatRange := func(f float64) pgtype.Range[float64] {
		return pgtype.Range[float64]{Lower: f, LowerType: pgtype.Inclusive, UpperType: pgtype.Unbounded, Valid: true}
	}
	ranges := map[string]func(float64) any{"pgtype.Range": func(f float64) any { return floatRange(f) }}
	multiranges := map[string]func(float64) any{
		"pgtype.Multirange": func(f float64) any { return pgtype.Multirange[pgtype.Range[float64]]{floatRange(f)} },
	}

	for _, c := range []struct {
		typ   string
		oid   uint32
		forms map[string]func(float64) any
		three string
	}{
		{"smallint", pgtype.Int2OID, scalars, "3"},
		{"integer", pgtype.Int4OID, scalars, "3"},
		{"bigint", pgtype.Int8OID, scalars, "3"},
		{"oid", pgtype.OIDOID, scalars, "3"},
		{"smallint[]", pgtype.Int2ArrayOID, arrays, "{3}"},
		{"integer[]", pgtype.Int4ArrayOID, arrays, "{3}"},
		{"bigint[]", pgtype.Int8ArrayOID, arrays, "{3}"},
		{"int4range", pgtype.Int4rangeOID, ranges, "[3,)"},
		{"int8range", pgtype.Int8rangeOID, ranges, "[3,)"},
		{"int4multirange", pgtype.Int4multirangeOID, multiranges, "{[3,)}"},
		{"int8multirange", pgtype.Int8multirangeOID, multiranges, "{[3,)}"},
	} {
		col := CopyColumn{Name: "c", Type: c.typ, BaseTypeOID: OID(c.oid)}
		for form, of := range c.forms {
			for _, f := range []float64{3.75, -0.5, math.NaN(), math.Inf(1), math.Inf(-1), 1e30, -1e30, 1 << 63} {
				text, null, err := col.Text(of(f))
				if ve := (*CopyValueError)(nil); !errors.As(err, &ve) {
					t.Errorf("%s ← %s %v: %q, null %t, %v; want a CopyValueError", c.typ, form, f, text, null, err)
				}
			}
			if text, null, err := col.Text(of(3)); text != c.three || null || err != nil {
				t.Errorf("%s ← %s 3: %q, null %t, %v; want %q", c.typ, form, text, null, err, c.three)
			}
		}
	}
}

// TestCopyIntegersStayExact: what is not a float keeps pgx's conversion, past
// the 53 bits a float64 holds, and the NULLs stay NULL.
func TestCopyIntegersStayExact(t *testing.T) {
	bigint := CopyColumn{Name: "c", Type: "bigint", BaseTypeOID: pgtype.Int8OID}
	low := float64(math.MinInt64)
	for _, c := range []struct {
		v    any
		want string
	}{
		{int64(math.MaxInt64), "9223372036854775807"},
		{pgtype.Int8{Int64: math.MaxInt64, Valid: true}, "9223372036854775807"},
		{pgtype.Numeric{Int: big.NewInt(1<<53 + 1), Valid: true}, "9007199254740993"},
		{&low, "-9223372036854775808"},
	} {
		if text, null, err := bigint.Text(c.v); text != c.want || null || err != nil {
			t.Errorf("%T: %q, null %t, %v; want %q", c.v, text, null, err, c.want)
		}
	}
	for _, v := range []any{(*float64)(nil), sql.NullFloat64{}, pgtype.Float8{}, (*pgtype.Float8)(nil), pgtype.Float4{}, (*pgtype.Float4)(nil)} {
		if text, null, err := bigint.Text(v); !null || err != nil {
			t.Errorf("%T: %q, null %t, %v; want NULL", v, text, null, err)
		}
	}
	array := CopyColumn{Name: "c", Type: "bigint[]", BaseTypeOID: pgtype.Int8ArrayOID}
	three := 3.0
	if text, _, err := array.Text([]*float64{&three, nil}); text != "{3,NULL}" || err != nil {
		t.Errorf("an array with a nil: %q, %v; want {3,NULL}", text, err)
	}
}
