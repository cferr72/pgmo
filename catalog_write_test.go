package pgmo_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// Every refusal of P4.13.5 is decided before anything is sent.
func TestCatalogWriteRefusals(t *testing.T) {
	f := pgmotest.New(t)
	f.Version = pgmo.PostgreSQL15
	d := f.Server().DatabaseRef("app")
	inv, sch, ver := pgmo.ErrInvalidRequest, pgmo.ErrSchemaRequired, pgmo.ErrUnsupportedVersion
	fn, bare := pgmo.ObjectName{Schema: "a", Name: "f"}, pgmo.ObjectName{Name: "f"}
	opt := func(names ...string) []pgmo.ParameterSetting {
		var out []pgmo.ParameterSetting
		for _, n := range names {
			out = append(out, pgmo.ParameterSetting{Name: n, Value: "x"})
		}
		return out
	}
	sv, um := d.ForeignServerRef("sv"), d.UserMappingRef("sv", "u")
	type cw = pgmo.CreateForeignDataWrapperRequest
	wrapper := func(r cw) func(context.Context) error {
		return func(ctx context.Context) error { _, err := d.CreateForeignDataWrapper(ctx, r); return err }
	}
	type cc = pgmo.CreateCollationRequest
	coll := func(r cc) func(context.Context) error {
		r.Schema, r.Name = "app", "c"
		return func(ctx context.Context) error { _, err := d.CreateCollation(ctx, r); return err }
	}
	type cca = pgmo.CreateCastRequest
	cast := func(r cca) func(context.Context) error {
		return func(ctx context.Context) error { _, err := d.CreateCast(ctx, r); return err }
	}
	type cop = pgmo.CreateOperatorRequest
	oper := func(r cop) func(context.Context) error {
		return func(ctx context.Context) error { _, err := d.CreateOperator(ctx, r); return err }
	}
	type cft = pgmo.CreateForeignTableRequest
	table := func(r cft) func(context.Context) error {
		return func(ctx context.Context) error { _, err := d.CreateForeignTable(ctx, r); return err }
	}
	alter := func(c pgmo.OptionChanges) func(context.Context) error {
		return func(ctx context.Context) error { return um.AlterOptions(ctx, c) }
	}
	imp := func(r pgmo.ImportForeignSchemaRequest) func(context.Context) error {
		return func(ctx context.Context) error { return sv.ImportSchema(ctx, r) }
	}
	conf := func(p, c pgmo.ObjectName) func(context.Context) error {
		return func(ctx context.Context) error {
			_, err := d.CreateTextSearchConfiguration(ctx, pgmo.CreateTextSearchConfigurationRequest{Schema: "app", Name: "c", Parser: p, Copy: c})
			return err
		}
	}
	dict := func(options []pgmo.ParameterSetting) func(context.Context) error {
		return func(ctx context.Context) error {
			_, err := d.CreateTextSearchDictionary(ctx, pgmo.CreateTextSearchDictionaryRequest{Schema: "app", Name: "d", Template: fn, Options: options})
			return err
		}
	}
	tc := d.TextSearchConfigurationRef("app", "c")
	runRefusals(t, f, []refusalCase{
		{"wrapper, no name", wrapper(cw{}), inv},
		{"wrapper, handler with no schema", wrapper(cw{Name: "w", Handler: bare}), sch},
		{"wrapper, connection before 19", wrapper(cw{Name: "w", Connection: fn}), ver},
		{"wrapper alter, connection before 19", func(ctx context.Context) error {
			return d.ForeignDataWrapperRef("w").Alter(ctx, pgmo.ForeignDataWrapperChanges{Connection: &pgmo.ObjectName{}})
		}, ver},
		{"wrapper, option twice", wrapper(cw{Name: "w", Options: opt("a", "a")}), inv},
		{"wrapper, option with =", wrapper(cw{Name: "w", Options: opt("a=b")}), inv},
		{"server, no name", func(ctx context.Context) error {
			_, err := d.CreateForeignServer(ctx, pgmo.CreateForeignServerRequest{Wrapper: "w"})
			return err
		}, inv},
		{"server, no wrapper", func(ctx context.Context) error {
			_, err := d.CreateForeignServer(ctx, pgmo.CreateForeignServerRequest{Name: "s"})
			return err
		}, inv},
		{"mapping, no server", func(ctx context.Context) error {
			_, err := d.CreateUserMapping(ctx, pgmo.CreateUserMappingRequest{User: "u"})
			return err
		}, inv},
		{"mapping, option with no name", func(ctx context.Context) error {
			_, err := d.CreateUserMapping(ctx, pgmo.CreateUserMappingRequest{Server: "s", Options: opt("")})
			return err
		}, inv},
		{"mapping alter, set and drop", alter(pgmo.OptionChanges{Set: opt("a"), Drop: []string{"a"}}), inv},
		{"mapping alter, add and set", alter(pgmo.OptionChanges{Set: opt("a"), Add: opt("a")}), inv},
		{"foreign table, no schema", table(cft{Name: "t", Server: "s"}), sch},
		{"foreign table, no server", table(cft{Schema: "app", Name: "t"}), inv},
		{"foreign table, column option twice", table(cft{Schema: "app", Name: "t", Server: "s",
			Columns: []pgmo.ColumnSpec{{Name: "a", Type: "int", FDWOptions: opt("x", "x")}}}), inv},
		{"foreign table column options, no column", func(ctx context.Context) error {
			return d.ForeignTableRef("app", "t").AlterColumnOptions(ctx, "", pgmo.OptionChanges{Add: opt("x")})
		}, inv},
		{"import, no remote schema", imp(pgmo.ImportForeignSchemaRequest{Schema: "app"}), inv},
		{"import, no local schema", imp(pgmo.ImportForeignSchemaRequest{RemoteSchema: "r"}), sch},
		{"import, limit to and except", imp(pgmo.ImportForeignSchemaRequest{RemoteSchema: "r", Schema: "app", LimitTo: []string{"a"}, Except: []string{"b"}}), inv},
		{"collation, no locale", coll(cc{}), inv},
		{"collation, one of two locales", coll(cc{Collate: "C"}), inv},
		{"collation, locale and collate", coll(cc{Locale: "C", Collate: "C", CType: "C"}), inv},
		{"collation, icu collate", coll(cc{Provider: pgmo.LocaleProviderICU, Locale: "und", Collate: "C"}), inv},
		{"collation, icu no locale", coll(cc{Provider: pgmo.LocaleProviderICU}), inv},
		{"collation, libc nondeterministic", coll(cc{Locale: "C", Nondeterministic: true}), inv},
		{"collation, default provider", coll(cc{Provider: pgmo.LocaleProviderDefault, Locale: "x"}), inv},
		{"collation, copy with an option", coll(cc{From: fn, Locale: "C"}), inv},
		{"collation, copy with no schema", coll(cc{From: bare}), sch},
		{"collation, builtin before 17", coll(cc{Provider: pgmo.LocaleProviderBuiltin, Locale: "C"}), ver},
		{"collation, rules before 16", coll(cc{Provider: pgmo.LocaleProviderICU, Locale: "und", ICURules: "x"}), ver},
		{"language, no handler", func(ctx context.Context) error {
			_, err := d.CreateLanguage(ctx, pgmo.CreateLanguageRequest{Name: "l"})
			return err
		}, inv},
		{"cast, no target", cast(cca{Source: "integer", Method: pgmo.CastByInOut}), inv},
		{"cast, no method", cast(cca{Source: "a", Target: "b"}), inv},
		{"cast, no function", cast(cca{Source: "a", Target: "b", Method: pgmo.CastByFunction}), inv},
		{"cast, a function with INOUT", cast(cca{Source: "a", Target: "b", Method: pgmo.CastByInOut, Function: fn}), inv},
		{"cast, unknown context", cast(cca{Source: "a", Target: "b", Method: pgmo.CastByInOut, Context: "x"}), inv},
		{"operator, not one", oper(cop{Schema: "app", Name: "=); DROP", Right: "int", Function: fn}), inv},
		{"operator, a comment", oper(cop{Schema: "app", Name: "--", Right: "int", Function: fn}), inv},
		{"operator, no schema", oper(cop{Name: "=", Right: "int", Function: fn}), sch},
		{"operator, no right operand", oper(cop{Schema: "app", Name: "=", Function: fn}), inv},
		{"operator, commutator not one", oper(cop{Schema: "app", Name: "=", Right: "int", Function: fn, Commutator: fn}), inv},
		{"configuration, neither", conf(pgmo.ObjectName{}, pgmo.ObjectName{}), inv},
		{"configuration, both", conf(fn, fn), inv},
		{"dictionary, a template option", dict(opt("template")), inv},
		{"dictionary alter, reset template", func(ctx context.Context) error {
			return d.TextSearchDictionaryRef("app", "d").AlterOptions(ctx, nil, "template")
		}, inv},
		{"mapping, no token type", func(ctx context.Context) error { return tc.AddMapping(ctx, nil, fn) }, inv},
		{"mapping, no dictionary", func(ctx context.Context) error { return tc.AlterMapping(ctx, []string{"word"}) }, inv},
		{"mapping, dictionary with no schema", func(ctx context.Context) error { return tc.ReplaceDictionary(ctx, fn, bare) }, sch},
	})
}

// A change of nothing sends nothing.
func TestCatalogAlterNothingSendsNothing(t *testing.T) {
	f := pgmotest.New(t)
	d := f.Server().DatabaseRef("app")
	ctx := t.Context()
	if err := errors.Join(
		d.ForeignDataWrapperRef("w").Alter(ctx, pgmo.ForeignDataWrapperChanges{}),
		d.ForeignServerRef("s").Alter(ctx, pgmo.ForeignServerChanges{}),
		d.UserMappingRef("s", "").AlterOptions(ctx, pgmo.OptionChanges{}),
		d.ForeignTableRef("app", "t").AlterOptions(ctx, pgmo.OptionChanges{}),
		d.ForeignTableRef("app", "t").AlterColumnOptions(ctx, "a", pgmo.OptionChanges{}),
		d.OperatorRef("app", "=", "", "int").Alter(ctx, pgmo.OperatorChanges{}),
		d.TextSearchDictionaryRef("app", "d").AlterOptions(ctx, nil),
	); err != nil {
		t.Fatal(err)
	}
	if q := f.Database("app").Queries(); len(q) != 0 {
		t.Errorf("sent %v", q)
	}
}

// A server's version and an operator's estimators mirror, only when applied.
func TestCatalogWritesMirrorOnlyWhenApplied(t *testing.T) {
	f := pgmotest.New(t)
	d := f.Server().DatabaseRef("app")
	for _, scripting := range []bool{true, false} {
		ctx := t.Context()
		if scripting {
			ctx, _ = pgmo.WithScript(ctx)
		}
		fn := pgmo.ObjectName{Schema: "a", Name: "f"}
		sv, op, co := d.ForeignServerRef("s"), d.OperatorRef("app", "=", "", "int"), d.CollationRef("app", "c")
		if err := errors.Join(sv.Alter(ctx, pgmo.ForeignServerChanges{Version: new("2")}), sv.SetOwner(ctx, "o"),
			op.Alter(ctx, pgmo.OperatorChanges{Restrict: &fn, Join: &fn}), co.SetSchema(ctx, "s2"), co.Rename(ctx, "c2")); err != nil {
			t.Fatal(err)
		}
		for what, mirrored := range map[string]bool{
			"server version": sv.Version == "2", "server owner": sv.Owner == "o",
			"restrict": op.Restrict == fn, "join": op.Join == fn,
			"collation schema": co.Schema == "s2", "collation name": co.Name == "c2",
		} {
			if mirrored == scripting {
				t.Errorf("scripting %v: %s mirrored %v", scripting, what, mirrored)
			}
		}
	}
}

// A user mapping's password is sent in the clear, as the wrapper needs it,
// and nowhere else: a capture and an observer see the bare placeholder,
// WithScriptSecrets captures it, and a failure's error does not hold it.
func TestUserMappingSecrets(t *testing.T) {
	secret := []pgmo.ParameterSetting{{Name: "user", Value: "u"}, {Name: "password", Value: "s3cr3t'"}, {Name: "sslpassword", Value: "s3cr3t2"}}
	for _, w := range []struct {
		name, shown, sent string
		write             func(context.Context, *pgmo.Database) error
	}{
		{"create", `CREATE USER MAPPING FOR u SERVER sv OPTIONS ("user" 'u', password <insert password here>, sslpassword <insert password here>)`,
			`CREATE USER MAPPING FOR u SERVER sv OPTIONS ("user" 'u', password 's3cr3t''', sslpassword 's3cr3t2')`,
			func(ctx context.Context, d *pgmo.Database) error {
				_, err := d.CreateUserMapping(ctx, pgmo.CreateUserMappingRequest{Server: "sv", User: "u", Options: secret})
				return err
			}},
		{"alter", `ALTER USER MAPPING FOR u SERVER sv OPTIONS (SET password <insert password here>, ADD "user" 'u', ADD sslpassword <insert password here>)`,
			`ALTER USER MAPPING FOR u SERVER sv OPTIONS (SET password 's3cr3t''', ADD "user" 'u', ADD sslpassword 's3cr3t2')`,
			func(ctx context.Context, d *pgmo.Database) error {
				return d.UserMappingRef("sv", "u").AlterOptions(ctx, pgmo.OptionChanges{
					Set: secret[1:2], Add: []pgmo.ParameterSetting{secret[0], secret[2]}})
			}},
	} {
		t.Run(w.name, func(t *testing.T) {
			f := pgmotest.New(t)
			app := f.Database("app")
			app.On("FROM pg_catalog.pg_user_mappings um", pgmotest.Rows())
			d := f.Server().DatabaseRef("app")
			for _, c := range []struct {
				ctx  context.Context
				want string
			}{{t.Context(), w.shown}, {pgmo.WithScriptSecrets(t.Context()), w.sent}} {
				ctx, script := pgmo.WithScript(c.ctx)
				if err := w.write(ctx, d); err != nil {
					t.Fatal(err)
				}
				if e := script.Entries(); len(e) != 1 || e[0].SQL != c.want || e[0].Database != "app" {
					t.Errorf("captured %+v, want %s", e, c.want)
				}
			}
			if q := app.Queries(); len(q) != 0 {
				t.Errorf("scripting sent %v", q)
			}
			var seen []string
			ctx := pgmo.WithStatementObserver(t.Context(), func(e pgmo.ScriptEntry) { seen = append(seen, e.SQL) })
			if err := w.write(ctx, d); err != nil {
				t.Fatal(err)
			}
			if len(seen) != 1 || seen[0] != w.shown {
				t.Errorf("observed %q, want %s", seen, w.shown)
			}
			if q := app.Queries(); len(q) == 0 || q[0].Text != w.sent {
				t.Errorf("sent %v, want %s", q, w.sent)
			}
			app.OnExec("USER MAPPING", pgmotest.Fail(&pgconn.PgError{Code: "42501", Message: "must be owner"}))
			err := w.write(t.Context(), d)
			if !pgmo.IsPermissionDenied(err) || strings.Contains(err.Error(), "s3cr3t") {
				t.Errorf("refused: %v", err)
			}
		})
	}
}
