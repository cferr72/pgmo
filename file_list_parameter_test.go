package pgmo_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// An empty name, alone or in a list, in a parameter whose elements
// the server opens is refused before anything is sent: the server stores it,
// and then does not start or refuses every new session. The values are what
// ParameterSetting.Values makes of a typed one, as pgMS writes it.
func TestFileListParameters(t *testing.T) {
	s := pgmotest.New(t).Server()
	writes := []struct {
		name string
		set  func(ctx context.Context, name string, values ...string) error
	}{
		{"alter system", func(ctx context.Context, name string, values ...string) error {
			return s.SettingRef(name).AlterSystemSet(ctx, values...)
		}},
		{"database", s.DatabaseRef("app").SetParameter},
		{"role", s.RoleRef("r").SetParameter},
		{"role in database", func(ctx context.Context, name string, values ...string) error {
			return s.RoleRef("r").SetDatabaseParameter(ctx, "app", name, values...)
		}},
	}
	cases := []struct {
		name, value string
		refused     bool
		want        string // the assignment written
	}{
		{"shared_preload_libraries", "", true, ""},
		{"shared_preload_libraries", "  ", true, ""},
		{"shared_preload_libraries", `""`, true, ""},
		{"shared_preload_libraries", `a, ""`, true, ""},
		{"shared_preload_libraries", "auto_explain,", true, ""},
		{"shared_preload_libraries", "a,,b", true, ""},
		{"shared_preload_libraries", ", a", true, ""},
		{"session_preload_libraries", "", true, ""},
		{"Session_Preload_Libraries", "", true, ""},
		{"local_preload_libraries", "", true, ""},
		{"unix_socket_directories", "", true, ""},
		{"shared_preload_libraries", "a, b", false, `shared_preload_libraries = 'a', 'b'`},
		{"shared_preload_libraries", `"/my dir/lib"`, false, `shared_preload_libraries = '/my dir/lib'`},
		// Paths holding a comma, which do not split a second time.
		{"shared_preload_libraries", `"/my dir,x/lib"`, false, `shared_preload_libraries = '/my dir,x/lib'`},
		{"unix_socket_directories", `"/run/a, b", /tmp`, false, `unix_socket_directories = '/run/a, b', '/tmp'`},
		// Empty is a value of these.
		{"search_path", "", false, `search_path = ''`},
		{"temp_tablespaces", "", false, `temp_tablespaces = ''`},
		{"log_line_prefix", "", false, `log_line_prefix = ''`},
	}
	heads := []string{"ALTER SYSTEM SET ", `ALTER DATABASE app SET `, "ALTER ROLE r SET ", "ALTER ROLE r IN DATABASE app SET "}
	for i, w := range writes {
		for _, c := range cases {
			ctx, script := pgmo.WithScript(t.Context())
			err := w.set(ctx, c.name, pgmo.ParameterSetting{Name: c.name, Value: c.value}.Values()...)
			var got []string
			for _, e := range script.Entries() {
				got = append(got, e.SQL)
			}
			if c.refused {
				if !errors.Is(err, pgmo.ErrInvalidRequest) || len(got) != 0 {
					t.Errorf("%s: %s = %q: error %v, statements %q; want ErrInvalidRequest and none", w.name, c.name, c.value, err, got)
				}
				continue
			}
			if want := []string{heads[i] + c.want}; err != nil || !slices.Equal(got, want) {
				t.Errorf("%s: %s = %q: error %v, statements %q, want %q", w.name, c.name, c.value, err, got, want)
			}
		}
	}
}
