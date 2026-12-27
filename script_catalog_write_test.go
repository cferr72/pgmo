package pgmo_test

import (
	"context"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// The statements of P4.13.5's families — foreign data, collations,
// languages, casts, operators, text search — whole, through quote-hostile
// names, each captured as run in the object's own database.
func TestScriptCatalogWrites(t *testing.T) {
	f := pgmotest.New(t)
	f.Version = pgmo.PostgreSQL19
	d := f.Server().DatabaseRef(hostileDB)
	on := func(schema, name string) pgmo.ObjectName { return pgmo.ObjectName{Schema: schema, Name: name} }
	set := func(kv ...string) []pgmo.ParameterSetting {
		var out []pgmo.ParameterSetting
		for i := 0; i < len(kv); i += 2 {
			out = append(out, pgmo.ParameterSetting{Name: kv[i], Value: kv[i+1]})
		}
		return out
	}
	hostile := on(`My "S"`, "user")
	none := &pgmo.ObjectName{}
	w, sv := d.ForeignDataWrapperRef(`W"r`), d.ForeignServerRef(`S"v`)
	um, ft := d.UserMappingRef(`S"v`, "user"), d.ForeignTableRef(`My "S"`, "user")
	co, la := d.CollationRef(`My "S"`, "user"), d.LanguageRef(`L"g`)
	ca, op := d.CastRef("app.m", "integer"), d.OperatorRef(`My "S"`, "===", "integer", "app.m")
	tp, tt := d.TextSearchParserRef(`My "S"`, "user"), d.TextSearchTemplateRef(`My "S"`, "user")
	td, tc := d.TextSearchDictionaryRef(`My "S"`, "user"), d.TextSearchConfigurationRef(`My "S"`, "user")
	drop, cascade := pgmo.DropOptions{}, pgmo.DropOptions{Cascade: true}
	const name = `"My ""S"""."user"`

	type call = func(ctx context.Context) error
	wrapper := func(req pgmo.CreateForeignDataWrapperRequest) call {
		return func(ctx context.Context) error { _, err := d.CreateForeignDataWrapper(ctx, req); return err }
	}
	server := func(req pgmo.CreateForeignServerRequest) call {
		return func(ctx context.Context) error { _, err := d.CreateForeignServer(ctx, req); return err }
	}
	mapping := func(req pgmo.CreateUserMappingRequest) call {
		return func(ctx context.Context) error { _, err := d.CreateUserMapping(ctx, req); return err }
	}
	table := func(req pgmo.CreateForeignTableRequest) call {
		return func(ctx context.Context) error { _, err := d.CreateForeignTable(ctx, req); return err }
	}
	collation := func(req pgmo.CreateCollationRequest) call {
		return func(ctx context.Context) error { _, err := d.CreateCollation(ctx, req); return err }
	}
	language := func(req pgmo.CreateLanguageRequest) call {
		return func(ctx context.Context) error { _, err := d.CreateLanguage(ctx, req); return err }
	}
	cast := func(req pgmo.CreateCastRequest) call {
		return func(ctx context.Context) error { _, err := d.CreateCast(ctx, req); return err }
	}
	operator := func(req pgmo.CreateOperatorRequest) call {
		return func(ctx context.Context) error { _, err := d.CreateOperator(ctx, req); return err }
	}
	changes := pgmo.OptionChanges{Add: set("a b", "o'b"), Set: set("user", "x"), Drop: []string{`d"r`}}
	const changed = ` OPTIONS (DROP "d""r", SET "user" 'x', ADD "a b" 'o''b')`

	runScriptCasesIn(t, f, hostileDB, []scriptCase{
		{"wrapper create", wrapper(pgmo.CreateForeignDataWrapperRequest{Name: `W"r`}), `CREATE FOREIGN DATA WRAPPER "W""r"`},
		{"wrapper create, every option", wrapper(pgmo.CreateForeignDataWrapperRequest{Name: "w", Handler: hostile, Validator: on("app", "v"),
			Connection: on("app", "c"), Options: set("a b", "o'b")}),
			`CREATE FOREIGN DATA WRAPPER w HANDLER ` + name + ` VALIDATOR app.v CONNECTION app.c OPTIONS ("a b" 'o''b')`},
		{"wrapper alter", func(ctx context.Context) error {
			return w.Alter(ctx, pgmo.ForeignDataWrapperChanges{Handler: none, Validator: &hostile, Connection: none, Options: changes})
		}, `ALTER FOREIGN DATA WRAPPER "W""r" NO HANDLER VALIDATOR ` + name + ` NO CONNECTION` + changed},
		{"wrapper owner", func(ctx context.Context) error { return w.SetOwner(ctx, "user") }, `ALTER FOREIGN DATA WRAPPER "W""r" OWNER TO "user"`},
		{"wrapper comment", func(ctx context.Context) error { return w.SetComment(ctx, "o'b") }, `COMMENT ON FOREIGN DATA WRAPPER "W""r" IS 'o''b'`},

		{"server create", server(pgmo.CreateForeignServerRequest{Name: `S"v`, Wrapper: `W"r`}), `CREATE SERVER "S""v" FOREIGN DATA WRAPPER "W""r"`},
		{"server create, every option", server(pgmo.CreateForeignServerRequest{Name: "sv", Wrapper: "w", Type: "o'b", Version: "1'", Options: set("host", "h", "port", "1")}),
			`CREATE SERVER sv TYPE 'o''b' VERSION '1''' FOREIGN DATA WRAPPER w OPTIONS (host 'h', port '1')`},
		{"server alter", func(ctx context.Context) error {
			return sv.Alter(ctx, pgmo.ForeignServerChanges{Version: new("2'"), Options: changes})
		}, `ALTER SERVER "S""v" VERSION '2'''` + changed},
		{"server alter, no version", func(ctx context.Context) error { return sv.Alter(ctx, pgmo.ForeignServerChanges{Version: new("")}) },
			`ALTER SERVER "S""v" VERSION NULL`},
		{"server owner", func(ctx context.Context) error { return sv.SetOwner(ctx, "user") }, `ALTER SERVER "S""v" OWNER TO "user"`},
		{"server comment", func(ctx context.Context) error { return sv.SetComment(ctx, "") }, `COMMENT ON SERVER "S""v" IS NULL`},
		{"import schema", func(ctx context.Context) error {
			return sv.ImportSchema(ctx, pgmo.ImportForeignSchemaRequest{RemoteSchema: `R"s`, Schema: `My "S"`})
		}, `IMPORT FOREIGN SCHEMA "R""s" FROM SERVER "S""v" INTO "My ""S"""`},
		{"import schema, limit to", func(ctx context.Context) error {
			return sv.ImportSchema(ctx, pgmo.ImportForeignSchemaRequest{RemoteSchema: "r", Schema: "app", LimitTo: []string{"a", "B"}, Options: set("import_default", "true")})
		}, `IMPORT FOREIGN SCHEMA r LIMIT TO (a, "B") FROM SERVER "S""v" INTO app OPTIONS (import_default 'true')`},
		{"import schema, except", func(ctx context.Context) error {
			return sv.ImportSchema(ctx, pgmo.ImportForeignSchemaRequest{RemoteSchema: "r", Schema: "app", Except: []string{"user"}})
		}, `IMPORT FOREIGN SCHEMA r EXCEPT ("user") FROM SERVER "S""v" INTO app`},

		{"mapping create, PUBLIC", mapping(pgmo.CreateUserMappingRequest{Server: "sv"}), `CREATE USER MAPPING FOR PUBLIC SERVER sv`},
		{"mapping create, options", mapping(pgmo.CreateUserMappingRequest{Server: `S"v`, User: "user", Options: set("user", "o'b", "password_required", "false")}),
			`CREATE USER MAPPING FOR "user" SERVER "S""v" OPTIONS ("user" 'o''b', password_required 'false')`},
		{"mapping alter", func(ctx context.Context) error { return um.AlterOptions(ctx, changes) }, `ALTER USER MAPPING FOR "user" SERVER "S""v"` + changed},

		{"foreign table create", table(pgmo.CreateForeignTableRequest{Schema: `My "S"`, Name: "user", Server: `S"v`,
			Columns:     []pgmo.ColumnSpec{{Name: "a", Type: "text", Collation: on("pg_catalog", "C"), FDWOptions: set("column_name", "o'b"), NotNull: true}, {Name: "b", Type: "integer"}},
			Constraints: []pgmo.ConstraintSpec{{Name: "c", Kind: pgmo.ConstraintCheck, Check: "b > 0"}},
			Inherits:    []pgmo.ObjectName{on("app", "p")}, Options: set("table_name", "t")}),
			`CREATE FOREIGN TABLE ` + name + ` (a text OPTIONS (column_name 'o''b') COLLATE pg_catalog."C" NOT NULL, b integer, CONSTRAINT c CHECK (b > 0))` +
				` INHERITS (app.p) SERVER "S""v" OPTIONS (table_name 't')`},
		{"foreign table create, partition", table(pgmo.CreateForeignTableRequest{Schema: "app", Name: "ft", Server: "sv",
			PartitionOf: on("app", "p"), PartitionBound: "DEFAULT"}), `CREATE FOREIGN TABLE app.ft PARTITION OF app.p DEFAULT SERVER sv`},
		{"foreign table options", func(ctx context.Context) error { return ft.AlterOptions(ctx, changes) }, `ALTER FOREIGN TABLE ` + name + changed},
		{"foreign table column options", func(ctx context.Context) error { return ft.AlterColumnOptions(ctx, "user", changes) },
			`ALTER FOREIGN TABLE ` + name + ` ALTER COLUMN "user"` + changed},
		{"foreign table owner", func(ctx context.Context) error { return ft.SetOwner(ctx, "user") }, `ALTER FOREIGN TABLE ` + name + ` OWNER TO "user"`},
		{"foreign table comment", func(ctx context.Context) error { return ft.SetComment(ctx, "c") }, `COMMENT ON FOREIGN TABLE ` + name + ` IS 'c'`},

		{"collation create, libc", collation(pgmo.CreateCollationRequest{Schema: `My "S"`, Name: "user", Locale: "o'b"}),
			`CREATE COLLATION ` + name + ` (provider = libc, locale = 'o''b')`},
		{"collation create, two locales", collation(pgmo.CreateCollationRequest{Schema: "app", Name: "c", Collate: "C", CType: "en_US"}),
			`CREATE COLLATION app.c (provider = libc, lc_collate = 'C', lc_ctype = 'en_US')`},
		{"collation create, icu", collation(pgmo.CreateCollationRequest{Schema: "app", Name: "c", Provider: pgmo.LocaleProviderICU, Locale: "und", Nondeterministic: true, ICURules: "&a < 'b'"}),
			`CREATE COLLATION app.c (provider = icu, locale = 'und', deterministic = false, rules = '&a < ''b''')`},
		{"collation create, builtin", collation(pgmo.CreateCollationRequest{Schema: "app", Name: "c", Provider: pgmo.LocaleProviderBuiltin, Locale: "C.UTF-8"}),
			`CREATE COLLATION app.c (provider = builtin, locale = 'C.UTF-8')`},
		{"collation copy", collation(pgmo.CreateCollationRequest{Schema: "app", Name: "c", From: hostile}), `CREATE COLLATION app.c FROM ` + name},
		{"collation refresh", co.RefreshVersion, `ALTER COLLATION ` + name + ` REFRESH VERSION`},
		{"collation drop", func(ctx context.Context) error { return co.Drop(ctx, cascade) }, `DROP COLLATION ` + name + ` CASCADE`},
		{"collation rename", func(ctx context.Context) error { return co.Rename(ctx, "user") }, `ALTER COLLATION ` + name + ` RENAME TO "user"`},
		{"collation schema", func(ctx context.Context) error { return co.SetSchema(ctx, "user") }, `ALTER COLLATION ` + name + ` SET SCHEMA "user"`},
		{"collation owner", func(ctx context.Context) error { return co.SetOwner(ctx, "user") }, `ALTER COLLATION ` + name + ` OWNER TO "user"`},
		{"collation comment", func(ctx context.Context) error { return co.SetComment(ctx, "c") }, `COMMENT ON COLLATION ` + name + ` IS 'c'`},

		{"language create", language(pgmo.CreateLanguageRequest{Name: `L"g`, Handler: hostile}), `CREATE LANGUAGE "L""g" HANDLER ` + name},
		{"language create, every option", language(pgmo.CreateLanguageRequest{Name: "l", OrReplace: true, Trusted: true, Handler: on("a", "h"), Inline: on("a", "i"), Validator: on("a", "v")}),
			`CREATE OR REPLACE TRUSTED LANGUAGE l HANDLER a.h INLINE a.i VALIDATOR a.v`},
		{"language drop", func(ctx context.Context) error { return la.Drop(ctx, drop) }, `DROP LANGUAGE "L""g"`},
		{"language rename", func(ctx context.Context) error { return la.Rename(ctx, "user") }, `ALTER LANGUAGE "L""g" RENAME TO "user"`},
		{"language owner", func(ctx context.Context) error { return la.SetOwner(ctx, "user") }, `ALTER LANGUAGE "L""g" OWNER TO "user"`},
		{"language comment", func(ctx context.Context) error { return la.SetComment(ctx, "c") }, `COMMENT ON LANGUAGE "L""g" IS 'c'`},

		{"cast create, function", cast(pgmo.CreateCastRequest{Source: "app.m", Target: "integer", Method: pgmo.CastByFunction, Function: hostile,
			FunctionArguments: []string{"app.m", "integer"}, Context: pgmo.CastAssignment}),
			`CREATE CAST (app.m AS integer) WITH FUNCTION ` + name + `(app.m, integer) AS ASSIGNMENT`},
		{"cast create, inout", cast(pgmo.CreateCastRequest{Source: "app.m", Target: "integer", Method: pgmo.CastByInOut, Context: pgmo.CastImplicit}),
			`CREATE CAST (app.m AS integer) WITH INOUT AS IMPLICIT`},
		{"cast create, binary", cast(pgmo.CreateCastRequest{Source: "app.m", Target: "integer", Method: pgmo.CastBinary}),
			`CREATE CAST (app.m AS integer) WITHOUT FUNCTION`},
		{"cast drop", func(ctx context.Context) error { return ca.Drop(ctx, cascade) }, `DROP CAST (app.m AS integer) CASCADE`},
		{"cast comment", func(ctx context.Context) error { return ca.SetComment(ctx, "c") }, `COMMENT ON CAST (app.m AS integer) IS 'c'`},

		{"operator create, prefix", operator(pgmo.CreateOperatorRequest{Schema: "app", Name: "!!", Right: "integer", Function: hostile}),
			`CREATE OPERATOR app.!! (FUNCTION = ` + name + `, RIGHTARG = integer)`},
		{"operator create, every option", operator(pgmo.CreateOperatorRequest{Schema: `My "S"`, Name: "===", Left: "integer", Right: "app.m", Function: on("a", "f"),
			Commutator: on(`My "S"`, "==="), Negator: on("a", "<>"), Restrict: on("a", "r"), Join: on("a", "j"), Hashes: true, Merges: true}),
			`CREATE OPERATOR "My ""S""".=== (FUNCTION = a.f, LEFTARG = integer, RIGHTARG = app.m, COMMUTATOR = OPERATOR("My ""S""".===),` +
				` NEGATOR = OPERATOR(a.<>), RESTRICT = a.r, JOIN = a.j, HASHES, MERGES)`},
		{"operator alter", func(ctx context.Context) error {
			return op.Alter(ctx, pgmo.OperatorChanges{Restrict: none, Join: &hostile})
		},
			`ALTER OPERATOR "My ""S""".=== (integer, app.m) SET (RESTRICT = NONE, JOIN = ` + name + `)`},
		{"operator drop", func(ctx context.Context) error { return op.Drop(ctx, drop) }, `DROP OPERATOR "My ""S""".=== (integer, app.m)`},
		{"operator schema", func(ctx context.Context) error { return op.SetSchema(ctx, "user") }, `ALTER OPERATOR "My ""S""".=== (integer, app.m) SET SCHEMA "user"`},
		{"operator owner", func(ctx context.Context) error { return op.SetOwner(ctx, "user") }, `ALTER OPERATOR "My ""S""".=== (integer, app.m) OWNER TO "user"`},
		{"operator comment", func(ctx context.Context) error { return op.SetComment(ctx, "c") }, `COMMENT ON OPERATOR "My ""S""".=== (integer, app.m) IS 'c'`},

		{"parser create", func(ctx context.Context) error {
			_, err := d.CreateTextSearchParser(ctx, pgmo.CreateTextSearchParserRequest{Schema: `My "S"`, Name: "user", Start: hostile,
				Token: on("a", "t"), End: on("a", "e"), LexTypes: on("a", "l"), Headline: on("a", "h")})
			return err
		}, `CREATE TEXT SEARCH PARSER ` + name + ` (START = ` + name + `, GETTOKEN = a.t, END = a.e, LEXTYPES = a.l, HEADLINE = a.h)`},
		{"parser drop", func(ctx context.Context) error { return tp.Drop(ctx, drop) }, `DROP TEXT SEARCH PARSER ` + name},
		{"parser rename", func(ctx context.Context) error { return tp.Rename(ctx, "user") }, `ALTER TEXT SEARCH PARSER ` + name + ` RENAME TO "user"`},
		{"parser schema", func(ctx context.Context) error { return tp.SetSchema(ctx, "user") }, `ALTER TEXT SEARCH PARSER ` + name + ` SET SCHEMA "user"`},
		{"parser comment", func(ctx context.Context) error { return tp.SetComment(ctx, "c") }, `COMMENT ON TEXT SEARCH PARSER ` + name + ` IS 'c'`},
		{"template create", func(ctx context.Context) error {
			_, err := d.CreateTextSearchTemplate(ctx, pgmo.CreateTextSearchTemplateRequest{Schema: "app", Name: "t", Init: on("a", "i"), Lexize: hostile})
			return err
		}, `CREATE TEXT SEARCH TEMPLATE app.t (INIT = a.i, LEXIZE = ` + name + `)`},
		{"template drop", func(ctx context.Context) error { return tt.Drop(ctx, cascade) }, `DROP TEXT SEARCH TEMPLATE ` + name + ` CASCADE`},
		{"template rename", func(ctx context.Context) error { return tt.Rename(ctx, "user") }, `ALTER TEXT SEARCH TEMPLATE ` + name + ` RENAME TO "user"`},
		{"template schema", func(ctx context.Context) error { return tt.SetSchema(ctx, "user") }, `ALTER TEXT SEARCH TEMPLATE ` + name + ` SET SCHEMA "user"`},
		{"template comment", func(ctx context.Context) error { return tt.SetComment(ctx, "c") }, `COMMENT ON TEXT SEARCH TEMPLATE ` + name + ` IS 'c'`},
		{"dictionary create", func(ctx context.Context) error {
			_, err := d.CreateTextSearchDictionary(ctx, pgmo.CreateTextSearchDictionaryRequest{Schema: "app", Name: "d", Template: hostile, Options: set("stopwords", "o'b")})
			return err
		}, `CREATE TEXT SEARCH DICTIONARY app.d (TEMPLATE = ` + name + `, stopwords = 'o''b')`},
		{"dictionary alter", func(ctx context.Context) error { return td.AlterOptions(ctx, set("a b", "o'b"), "user") },
			`ALTER TEXT SEARCH DICTIONARY ` + name + ` ("a b" = 'o''b', "user")`},
		{"dictionary drop", func(ctx context.Context) error { return td.Drop(ctx, drop) }, `DROP TEXT SEARCH DICTIONARY ` + name},
		{"dictionary rename", func(ctx context.Context) error { return td.Rename(ctx, "user") }, `ALTER TEXT SEARCH DICTIONARY ` + name + ` RENAME TO "user"`},
		{"dictionary schema", func(ctx context.Context) error { return td.SetSchema(ctx, "user") }, `ALTER TEXT SEARCH DICTIONARY ` + name + ` SET SCHEMA "user"`},
		{"dictionary owner", func(ctx context.Context) error { return td.SetOwner(ctx, "user") }, `ALTER TEXT SEARCH DICTIONARY ` + name + ` OWNER TO "user"`},
		{"dictionary comment", func(ctx context.Context) error { return td.SetComment(ctx, "c") }, `COMMENT ON TEXT SEARCH DICTIONARY ` + name + ` IS 'c'`},
		{"configuration create", func(ctx context.Context) error {
			_, err := d.CreateTextSearchConfiguration(ctx, pgmo.CreateTextSearchConfigurationRequest{Schema: "app", Name: "c", Parser: hostile})
			return err
		}, `CREATE TEXT SEARCH CONFIGURATION app.c (PARSER = ` + name + `)`},
		{"configuration copy", func(ctx context.Context) error {
			_, err := d.CreateTextSearchConfiguration(ctx, pgmo.CreateTextSearchConfigurationRequest{Schema: "app", Name: "c", Copy: hostile})
			return err
		}, `CREATE TEXT SEARCH CONFIGURATION app.c (COPY = ` + name + `)`},
		{"mapping add", func(ctx context.Context) error {
			return tc.AddMapping(ctx, []string{"word", "user"}, hostile, on("a", "d"))
		},
			`ALTER TEXT SEARCH CONFIGURATION ` + name + ` ADD MAPPING FOR word, "user" WITH ` + name + `, a.d`},
		{"mapping alter", func(ctx context.Context) error { return tc.AlterMapping(ctx, []string{"word"}, on("a", "d")) },
			`ALTER TEXT SEARCH CONFIGURATION ` + name + ` ALTER MAPPING FOR word WITH a.d`},
		{"mapping replace", func(ctx context.Context) error { return tc.ReplaceDictionary(ctx, on("a", "d"), hostile) },
			`ALTER TEXT SEARCH CONFIGURATION ` + name + ` ALTER MAPPING REPLACE a.d WITH ` + name},
		{"mapping drop", func(ctx context.Context) error { return tc.DropMapping(ctx, "word") },
			`ALTER TEXT SEARCH CONFIGURATION ` + name + ` DROP MAPPING FOR word`},
		{"configuration drop", func(ctx context.Context) error { return tc.Drop(ctx, drop) }, `DROP TEXT SEARCH CONFIGURATION ` + name},
		{"configuration rename", func(ctx context.Context) error { return tc.Rename(ctx, "user") }, `ALTER TEXT SEARCH CONFIGURATION ` + name + ` RENAME TO "user"`},
		{"configuration schema", func(ctx context.Context) error { return tc.SetSchema(ctx, "user") }, `ALTER TEXT SEARCH CONFIGURATION ` + name + ` SET SCHEMA "user"`},
		{"configuration owner", func(ctx context.Context) error { return tc.SetOwner(ctx, "user") }, `ALTER TEXT SEARCH CONFIGURATION ` + name + ` OWNER TO "user"`},
		{"configuration comment", func(ctx context.Context) error { return tc.SetComment(ctx, "c") }, `COMMENT ON TEXT SEARCH CONFIGURATION ` + name + ` IS 'c'`},
	})
}
