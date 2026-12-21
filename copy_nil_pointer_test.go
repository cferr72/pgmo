package pgmo

import (
	"database/sql"
	"database/sql/driver"
	"net"
	"net/url"
	"testing"
	"time"
)

// nilValuer's Value is declared on the pointer and has an answer for nil.
type nilValuer struct{}

func (v *nilValuer) Value() (driver.Value, error) {
	if v == nil {
		return "from nil", nil
	}
	return "set", nil
}

// nilIntValuer's Value is a nil pointer.
type nilIntValuer struct{}

func (nilIntValuer) Value() (driver.Value, error) { return (*int)(nil), nil }

// TestCopyNilPointerToUnknownType: a nil pointer or slice is NULL for a type pgx does
// not know as for one it does, whatever methods it has, and never panics:
// CopyFrom converts on pgconn's goroutine, so a panic there ends the process.
func TestCopyNilPointerToUnknownType(t *testing.T) {
	enum := CopyColumn{Name: "c", Type: "app.mood", BaseTypeOID: 999999}
	for _, v := range []any{
		(*time.Time)(nil), (*url.URL)(nil), (*sql.NullString)(nil), (*int)(nil), (*string)(nil), net.IP(nil), nilIntValuer{},
	} {
		if text, null, err := enum.Text(v); !null || err != nil {
			t.Errorf("nil %T: %q, null %t, %v; want NULL", v, text, null, err)
		}
	}
	for want, v := range map[string]any{"from nil": (*nilValuer)(nil), "set": &nilValuer{}, "/a": &url.URL{Path: "/a"}} {
		if text, null, err := enum.Text(v); text != want || null || err != nil {
			t.Errorf("%T: %q, null %t, %v; want %q", v, text, null, err, want)
		}
	}
}
