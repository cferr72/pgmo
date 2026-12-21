package pgmo_test

import (
	"github.com/radix29/pgmo"
	"math"
	"testing"
)

func TestCopyIntegerPrecision(t *testing.T) {
	for _, tc := range []struct {
		oid   pgmo.OID
		value any
		want  string
	}{
		{20, float64(9223372036854774784), "9223372036854774784"},
		{23, float32(2147483520), "2147483520"},
		{20, float64(-9223372036854775808), "-9223372036854775808"},
		{20, float64(-9223372036854774784), "-9223372036854774784"},
		{23, float32(-2147483520), "-2147483520"},
		{21, float64(-32768), "-32768"}, {21, float64(32767), "32767"},
		{23, float64(2147483647), "2147483647"}, {23, float64(-2147483648), "-2147483648"},
		{26, float64(4294967295), "4294967295"}, {26, float64(4294967296), "4294967296"},
		{20, float64(9223372036854775808), "9223372036854775808"},
		{1700, float32(2147483520), "2147483500"}, {701, float32(2147483520), "2.1474835e+09"}, {25, float32(2147483520), "2.1474835e+09"},
	} {
		got, null, err := (pgmo.CopyColumn{BaseTypeOID: tc.oid}).Text(tc.value)
		if err != nil || null || got != tc.want {
			t.Errorf("%T %v: got %q null=%v err=%v; want %q", tc.value, tc.value, got, null, err, tc.want)
		}
	}
}

func TestCopyIntegerNonIntegral(t *testing.T) {
	for _, oid := range []pgmo.OID{20, 21, 23, 26} {
		for _, v := range []any{float32(1.5), float32(-1.5), 1.5, -1.5, math.NaN(), math.Inf(1), math.Inf(-1), float32(math.Inf(1))} {
			if _, _, err := (pgmo.CopyColumn{BaseTypeOID: oid}).Text(v); err == nil {
				t.Errorf("oid %d accepted %v", oid, v)
			}
		}
	}
}
