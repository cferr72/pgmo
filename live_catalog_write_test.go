//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo/pgsql"
)

// TestLiveCatalogWrites drives every P4.13.5 write — foreign data,
// collations, languages, casts, operators, text search — against a
// throwaway database, each read back after it.
func TestLiveCatalogWrites(t *testing.T) {
	l := newLiveObjectWrites(t)
	l.exec(`CREATE SCHEMA app`)
	l.exec(`CREATE SCHEMA other`)
	l.exec(`CREATE EXTENSION postgres_fdw SCHEMA public`)
	l.exec(`CREATE TYPE app.m AS ENUM ('1', '2')`)
	l.foreignData()
	l.importSchema()
	l.collations()
	l.languages()
	l.castsAndOperators()
	l.textSearch()
}

func settingsMap(ps []ParameterSetting) map[string]string {
	out := map[string]string{}
	for _, p := range ps {
		out[p.Name] = p.Value
	}
	return out
}

// wantOptions compares options as read with name, value pairs.
func (l *liveObjectWrites) wantOptions(what string, got []ParameterSetting, want ...string) {
	l.t.Helper()
	m := settingsMap(got)
	if len(m) != len(want)/2 {
		l.t.Errorf("%s: options %v, want %q", what, m, want)
		return
	}
	for i := 0; i < len(want); i += 2 {
		if v, ok := m[want[i]]; !ok || v != want[i+1] {
			l.t.Errorf("%s: options %v, want %q", what, m, want)
		}
	}
}

func (l *liveObjectWrites) foreignData() {
	d, ctx, t := l.d, l.ctx, l.t
	pub := func(n string) ObjectName { return ObjectName{Schema: "public", Name: n} }
	w, err := d.CreateForeignDataWrapper(ctx, CreateForeignDataWrapperRequest{Name: `W "r"`, Options: []ParameterSetting{{Name: "a b", Value: "o'b"}, {Name: "x", Value: "1"}}})
	l.ok("create wrapper", err)
	l.wantOptions("wrapper", w.Options, "a b", "o'b", "x", "1")
	change := OptionChanges{Add: []ParameterSetting{{Name: "n", Value: `a\b`}}, Set: []ParameterSetting{{Name: "a b", Value: "2"}}, Drop: []string{"x"}}
	l.ok("alter wrapper options", w.Alter(ctx, ForeignDataWrapperChanges{Options: change}))
	w, err = d.ForeignDataWrapperByName(ctx, w.Name)
	l.ok("read wrapper", err)
	l.wantOptions("altered wrapper", w.Options, "a b", "2", "n", `a\b`)
	handler, validator := pub("postgres_fdw_handler"), pub("postgres_fdw_validator")
	l.ok("drop wrapper options", w.Alter(ctx, ForeignDataWrapperChanges{Options: OptionChanges{Drop: []string{"a b", "n"}}}))
	l.ok("give wrapper functions", w.Alter(ctx, ForeignDataWrapperChanges{Handler: &handler, Validator: &validator}))
	if w, err = d.ForeignDataWrapperByName(ctx, w.Name); err != nil || w.Handler != handler || w.Validator != validator || w.Options != nil {
		t.Errorf("wrapper with functions: %v, %+v", err, w)
	}
	l.ok("take wrapper functions", w.Alter(ctx, ForeignDataWrapperChanges{Handler: new(ObjectName{}), Validator: new(ObjectName{})}))
	l.ok("wrapper comment", w.SetComment(ctx, "o'c"))
	l.wantCode("wrapper owner, no superuser", w.SetOwner(ctx, l.own), "42501")
	if w, err = d.ForeignDataWrapperByName(ctx, w.Name); err != nil || w.Handler.Name != "" || w.Validator.Name != "" || w.Comment != "o'c" {
		t.Errorf("wrapper without functions: %v, %+v", err, w)
	}
	if l.num >= int(PostgreSQL19) {
		conn := pub("postgres_fdw_connection")
		l.ok("wrapper connection", w.Alter(ctx, ForeignDataWrapperChanges{Connection: &conn}))
		if w, err = d.ForeignDataWrapperByName(ctx, w.Name); err != nil || w.Connection != conn {
			t.Errorf("wrapper connection: %v, %+v", err, w)
		}
		l.ok("no wrapper connection", w.Alter(ctx, ForeignDataWrapperChanges{Connection: new(ObjectName{})}))
	}

	sv, err := d.CreateForeignServer(ctx, CreateForeignServerRequest{Name: `S "v"`, Wrapper: w.Name, Type: "t'y", Version: "1",
		Options: []ParameterSetting{{Name: "a b", Value: "o'b"}, {Name: "x", Value: "1"}}})
	l.ok("create server", err)
	if sv.Wrapper != w.Name || sv.Type != "t'y" || sv.Version != "1" {
		t.Errorf("created server: %+v", sv)
	}
	l.ok("alter server", sv.Alter(ctx, ForeignServerChanges{Version: new("2'"), Options: change}))
	l.wantCode("add an option there is", sv.Alter(ctx, ForeignServerChanges{Options: OptionChanges{Add: change.Add}}), "42710")
	l.wantCode("set an option there is not", sv.Alter(ctx, ForeignServerChanges{Options: OptionChanges{Set: []ParameterSetting{{Name: "no"}}}}), "42704")
	l.exec(`GRANT USAGE ON FOREIGN DATA WRAPPER "W ""r""" TO ` + pgsql.QuoteIdent(l.own2))
	l.ok("server owner", sv.SetOwner(ctx, l.own2))
	l.ok("server comment", sv.SetComment(ctx, "sc"))
	got, err := d.ForeignServerByName(ctx, sv.Name)
	l.ok("read server", err)
	if got.Version != sv.Version || got.Version != "2'" || got.Owner != l.own2 || got.Comment != "sc" {
		t.Errorf("altered server %+v, mirrored %+v", got, sv)
	}
	l.wantOptions("altered server", got.Options, "a b", "2", "n", `a\b`)
	l.ok("server version off", sv.Alter(ctx, ForeignServerChanges{Version: new("")}))
	if got, err = d.ForeignServerByName(ctx, sv.Name); err != nil || got.Version != "" {
		t.Errorf("server version off: %v, %+v", err, got)
	}

	for _, user := range []string{"", l.own2} {
		m, err := d.CreateUserMapping(ctx, CreateUserMappingRequest{Server: sv.Name, User: user,
			Options: []ParameterSetting{{Name: "user", Value: "u"}, {Name: "password", Value: "p'=w"}}})
		l.ok("create mapping", err)
		l.wantOptions("mapping", m.Options, "user", "u", "password", "p'=w")
		l.ok("alter mapping", m.AlterOptions(ctx, OptionChanges{Set: []ParameterSetting{{Name: "password", Value: "q"}}, Drop: []string{"user"},
			Add: []ParameterSetting{{Name: "sslpassword", Value: "r"}}}))
		m, err = d.UserMappingByName(ctx, sv.Name, user)
		l.ok("read mapping", err)
		l.wantOptions("altered mapping", m.Options, "password", "q", "sslpassword", "r")
	}

	l.exec(`CREATE TABLE app.part (a integer, b text) PARTITION BY LIST (a)`)
	ft, err := d.CreateForeignTable(ctx, CreateForeignTableRequest{Schema: "app", Name: `F "t"`, Server: sv.Name,
		Columns: []ColumnSpec{{Name: "a", Type: "integer", FDWOptions: []ParameterSetting{{Name: "column_name", Value: "o'b"}}, NotNull: true},
			{Name: "b", Type: "text", Collation: ObjectName{Schema: "pg_catalog", Name: "C"}, Default: "'x'"}},
		Constraints: []ConstraintSpec{{Name: "chk", Kind: ConstraintCheck, Check: "a > 0"}},
		Options:     []ParameterSetting{{Name: "a b", Value: "1"}, {Name: "x", Value: "2"}}})
	l.ok("create foreign table", err)
	l.ok("foreign table options", ft.AlterOptions(ctx, change))
	l.ok("column options", ft.AlterColumnOptions(ctx, "a", OptionChanges{Set: []ParameterSetting{{Name: "column_name", Value: "z"}}}))
	l.ok("column options, new", ft.AlterColumnOptions(ctx, "b", OptionChanges{Add: []ParameterSetting{{Name: "k", Value: "v"}}}))
	l.ok("foreign table owner", ft.SetOwner(ctx, l.own))
	l.ok("foreign table comment", ft.SetComment(ctx, "fc"))
	ft, err = d.ForeignTableByName(ctx, "app", `F "t"`)
	l.ok("read foreign table", err)
	l.wantOptions("foreign table", ft.Options, "a b", "2", "n", `a\b`)
	cols, err := ft.Columns(ctx)
	l.ok("read foreign columns", err)
	if len(cols) != 2 || ft.Owner != l.own || ft.Comment != "fc" || ft.Server != sv.Name || !cols[0].NotNull {
		t.Fatalf("foreign table %+v, columns %+v", ft, cols)
	}
	l.wantOptions("column a", cols[0].FDWOptions, "column_name", "z")
	l.wantOptions("column b", cols[1].FDWOptions, "k", "v")
	l.ok("add a foreign column", d.TableRef("app", ft.Name).AddColumn(ctx, ColumnSpec{Name: "c", Type: "integer", FDWOptions: []ParameterSetting{{Name: "k", Value: "v"}}}))
	p, err := d.CreateForeignTable(ctx, CreateForeignTableRequest{Schema: "app", Name: "fp", Server: sv.Name,
		PartitionOf: ObjectName{Schema: "app", Name: "part"}, PartitionBound: "FOR VALUES IN (1) -- one"})
	l.ok("create foreign partition", err)
	if !p.IsPartition {
		t.Errorf("foreign partition: %+v", p)
	}
	l.wantCode("a foreign primary key", func() error {
		_, err := d.CreateForeignTable(ctx, CreateForeignTableRequest{Schema: "app", Name: "fk", Server: sv.Name,
			Columns: []ColumnSpec{{Name: "a", Type: "integer"}}, Constraints: []ConstraintSpec{{Kind: ConstraintPrimaryKey, Columns: []string{"a"}}}})
		return err
	}(), "0A000")
	l.wantCode("import with no handler", sv.ImportSchema(ctx, ImportForeignSchemaRequest{RemoteSchema: "app", Schema: "other"}), "55000")
}

// importSchema imports from the throwaway database itself, over the host's
// local socket and peer or trust authentication where the cluster has it;
// where the server cannot connect to itself the statement still parses and
// reaches the wrapper (08001).
func (l *liveObjectWrites) importSchema() {
	d, ctx := l.d, l.ctx
	l.exec(`CREATE TABLE app.imp1 (a integer)`)
	l.exec(`CREATE TABLE app.imp2 (a integer)`)
	sv, err := d.CreateForeignServer(ctx, CreateForeignServerRequest{Name: "loop", Wrapper: "postgres_fdw",
		Options: []ParameterSetting{{Name: "dbname", Value: l.db}, {Name: "port", Value: l.scalar(`SELECT current_setting('port')`)}}})
	l.ok("create postgres_fdw server", err)
	_, err = d.CreateForeignServer(ctx, CreateForeignServerRequest{Name: "bad", Wrapper: "postgres_fdw", Options: []ParameterSetting{{Name: "nope", Value: "1"}}})
	l.wantCode("an option the validator refuses", err, "HV00D")
	_, err = d.CreateUserMapping(ctx, CreateUserMappingRequest{Server: "loop", User: l.scalar(`SELECT current_user::text`)})
	l.ok("create mapping", err)
	err = sv.ImportSchema(ctx, ImportForeignSchemaRequest{RemoteSchema: "app", Schema: "other", LimitTo: []string{"imp1"},
		Options: []ParameterSetting{{Name: "import_default", Value: "true"}}})
	if pe, ok := AsPgError(err); ok && pe.Code == "08001" {
		l.t.Logf("import not driven: the server cannot connect to itself: %v", err)
		return
	}
	l.ok("import schema", err)
	names := func() string {
		fts, err := d.ForeignTables(ctx, ObjectFilter{Schema: []TextCriterion{{Op: TextEquals, Value: "other"}}})
		l.ok("list imported", err)
		var out []string
		for _, f := range fts {
			out = append(out, f.Name)
		}
		return strings.Join(out, ",")
	}
	if got := names(); got != "imp1" {
		l.t.Errorf("imported %q, want imp1", got)
	}
	l.ok("import except", sv.ImportSchema(ctx, ImportForeignSchemaRequest{RemoteSchema: "app", Schema: "other",
		Except: []string{"imp1", "part", "fp", `F "t"`}}))
	if got := names(); got != "imp1,imp2" {
		l.t.Errorf("imported %q, want imp1,imp2", got)
	}
}

func (l *liveObjectWrites) collations() {
	d, ctx, t := l.d, l.ctx, l.t
	c, err := d.CreateCollation(ctx, CreateCollationRequest{Schema: "app", Name: `C "i"`, Provider: LocaleProviderICU, Locale: "und", Nondeterministic: true})
	l.ok("create icu collation", err)
	if c.Provider != LocaleProviderICU || c.Deterministic {
		t.Errorf("icu collation: %+v", c)
	}
	cp, err := d.CreateCollation(ctx, CreateCollationRequest{Schema: "app", Name: "cp", From: ObjectName{Schema: "app", Name: c.Name}})
	l.ok("copy collation", err)
	if cp.Provider != c.Provider || cp.Locale != c.Locale || cp.Deterministic {
		t.Errorf("copied collation: %+v", cp)
	}
	lc, err := d.CreateCollation(ctx, CreateCollationRequest{Schema: "app", Name: "lc", Collate: "C", CType: "POSIX"})
	l.ok("create libc collation", err)
	if lc.Collate != "C" || lc.CType != "POSIX" {
		t.Errorf("libc collation: %+v", lc)
	}
	if l.num >= int(PostgreSQL16) {
		r, err := d.CreateCollation(ctx, CreateCollationRequest{Schema: "app", Name: "ru", Provider: LocaleProviderICU, Locale: "und", ICURules: "&a < b"})
		l.ok("create collation with rules", err)
		if r.ICURules != "&a < b" {
			t.Errorf("collation rules: %+v", r)
		}
	}
	if l.num >= int(PostgreSQL17) {
		_, err := d.CreateCollation(ctx, CreateCollationRequest{Schema: "app", Name: "bu", Provider: LocaleProviderBuiltin, Locale: "C.UTF-8"})
		l.ok("create builtin collation", err)
	}
	l.exec(`CREATE COLLATION app.old (provider = icu, locale = 'und', version = '1')`)
	old := d.CollationRef("app", "old")
	l.ok("refresh collation version", old.RefreshVersion(ctx))
	if got, err := d.CollationByName(ctx, "app", "old"); err != nil || got.Version == "1" || got.Version == "" {
		t.Errorf("refreshed collation: %v, %+v", err, got)
	}
	l.ok("rename collation", cp.Rename(ctx, "cp2"))
	l.ok("move collation", cp.SetSchema(ctx, "other"))
	l.ok("own collation", cp.SetOwner(ctx, l.own))
	l.ok("comment collation", cp.SetComment(ctx, "cc"))
	if got, err := d.CollationByName(ctx, "other", "cp2"); err != nil || got.Owner != l.own || got.Comment != "cc" {
		t.Errorf("altered collation: %v, %+v", err, got)
	}
	l.ok("drop collation", cp.Drop(ctx, DropOptions{}))
}

func (l *liveObjectWrites) languages() {
	d, ctx := l.d, l.ctx
	cat := func(n string) ObjectName { return ObjectName{Schema: "pg_catalog", Name: n} }
	req := CreateLanguageRequest{Name: `Pl "x"`, Trusted: true, Handler: cat("plpgsql_call_handler"), Inline: cat("plpgsql_inline_handler"), Validator: cat("plpgsql_validator")}
	la, err := d.CreateLanguage(ctx, req)
	l.ok("create language", err)
	if !la.Trusted || la.Handler != req.Handler || la.Inline != req.Inline || la.Validator != req.Validator {
		l.t.Errorf("created language: %+v", la)
	}
	req.OrReplace, req.Trusted, req.Inline = true, false, ObjectName{}
	la, err = d.CreateLanguage(ctx, req)
	l.ok("replace language", err)
	if la.Trusted || la.Inline.Name != "" {
		l.t.Errorf("replaced language: %+v", la)
	}
	l.ok("rename language", la.Rename(ctx, "plx"))
	l.ok("own language", la.SetOwner(ctx, l.own))
	l.ok("comment language", la.SetComment(ctx, "lc"))
	if got, err := d.LanguageByName(ctx, "plx"); err != nil || got.Owner != l.own || got.Comment != "lc" {
		l.t.Errorf("altered language: %v, %+v", err, got)
	}
	l.ok("drop language", la.Drop(ctx, DropOptions{}))
}

func (l *liveObjectWrites) castsAndOperators() {
	d, ctx, t := l.d, l.ctx, l.t
	l.exec(`CREATE FUNCTION app.m2i(app.m) RETURNS integer LANGUAGE sql IMMUTABLE AS 'SELECT 1'`)
	l.exec(`CREATE FUNCTION app.meq(app.m, app.m) RETURNS boolean LANGUAGE sql IMMUTABLE AS 'SELECT true'`)
	l.exec(`CREATE FUNCTION app.mnot(app.m) RETURNS boolean LANGUAGE sql IMMUTABLE AS 'SELECT true'`)
	read := func(target string) *Cast {
		t.Helper()
		cs, err := d.Casts(ctx, ObjectFilter{System: new(false)})
		l.ok("list casts", err)
		i := slices.IndexFunc(cs, func(c *Cast) bool { return c.Source == "app.m" && c.Target == target })
		if i < 0 {
			return nil
		}
		return cs[i]
	}
	c, err := d.CreateCast(ctx, CreateCastRequest{Source: "app.m", Target: "integer", Method: CastByFunction,
		Function: ObjectName{Schema: "app", Name: "m2i"}, FunctionArguments: []string{"app.m"}, Context: CastAssignment})
	l.ok("create cast", err)
	l.ok("comment cast", c.SetComment(ctx, "ca"))
	if got := read("integer"); got == nil || got.Method != CastByFunction || got.Context != CastAssignment || got.Comment != "ca" {
		t.Errorf("created cast: %+v", got)
	}
	_, err = d.CreateCast(ctx, CreateCastRequest{Source: "app.m", Target: "bigint", Method: CastByInOut, Context: CastImplicit})
	l.ok("create inout cast", err)
	if got := read("bigint"); got == nil || got.Method != CastByInOut || got.Context != CastImplicit {
		t.Errorf("inout cast: %+v", got)
	}
	l.ok("drop cast", c.Drop(ctx, DropOptions{}))
	if got := read("integer"); got != nil {
		t.Errorf("dropped cast is there: %+v", got)
	}

	oper := func(schema, name string) *Operator {
		t.Helper()
		ops, err := d.Operators(ctx, ObjectFilter{Schema: []TextCriterion{{Op: TextEquals, Value: schema}}})
		l.ok("list operators", err)
		i := slices.IndexFunc(ops, func(o *Operator) bool { return o.Name == name })
		if i < 0 {
			return nil
		}
		return ops[i]
	}
	cat := func(n string) ObjectName { return ObjectName{Schema: "pg_catalog", Name: n} }
	o, err := d.CreateOperator(ctx, CreateOperatorRequest{Schema: "app", Name: "===", Left: "app.m", Right: "app.m", Function: ObjectName{Schema: "app", Name: "meq"},
		Commutator: ObjectName{Schema: "app", Name: "==="}, Negator: ObjectName{Schema: "app", Name: "!=="}, Restrict: cat("eqsel"), Join: cat("eqjoinsel"), Hashes: true, Merges: true})
	l.ok("create operator", err)
	if got := oper("app", "==="); got == nil || !got.Hashes || !got.Merges || got.Restrict != cat("eqsel") || got.Negator.Name != "!==" {
		t.Errorf("created operator: %+v", got)
	}
	_, err = d.CreateOperator(ctx, CreateOperatorRequest{Schema: "app", Name: "!!!", Right: "app.m", Function: ObjectName{Schema: "app", Name: "mnot"}})
	l.ok("create prefix operator", err)
	l.ok("alter operator", o.Alter(ctx, OperatorChanges{Restrict: new(ObjectName{}), Join: new(cat("neqjoinsel"))}))
	l.ok("own operator", o.SetOwner(ctx, l.own))
	l.ok("comment operator", o.SetComment(ctx, "oc"))
	l.ok("move operator", o.SetSchema(ctx, "other"))
	if got := oper("other", "==="); got == nil || got.Restrict != o.Restrict || got.Join != o.Join || got.Owner != l.own || got.Comment != "oc" {
		t.Errorf("altered operator %+v, mirrored %+v", got, o)
	}
	l.ok("drop operator", o.Drop(ctx, DropOptions{}))
	l.ok("drop prefix operator", d.OperatorRef("app", "!!!", "", "app.m").Drop(ctx, DropOptions{}))
}

func (l *liveObjectWrites) textSearch() {
	d, ctx, t := l.d, l.ctx, l.t
	cat := func(n string) ObjectName { return ObjectName{Schema: "pg_catalog", Name: n} }
	p, err := d.CreateTextSearchParser(ctx, CreateTextSearchParserRequest{Schema: "app", Name: "p", Start: cat("prsd_start"), Token: cat("prsd_nexttoken"),
		End: cat("prsd_end"), LexTypes: cat("prsd_lextype"), Headline: cat("prsd_headline")})
	l.ok("create parser", err)
	tm, err := d.CreateTextSearchTemplate(ctx, CreateTextSearchTemplateRequest{Schema: "app", Name: "t", Init: cat("dsimple_init"), Lexize: cat("dsimple_lexize")})
	l.ok("create template", err)
	for _, o := range []struct {
		what string
		err  error
	}{{"rename parser", p.Rename(ctx, `P "2"`)}, {"move parser", p.SetSchema(ctx, "other")}, {"comment parser", p.SetComment(ctx, "pc")},
		{"rename template", tm.Rename(ctx, `T "2"`)}, {"move template", tm.SetSchema(ctx, "other")}, {"comment template", tm.SetComment(ctx, "tc")}} {
		l.ok(o.what, o.err)
	}
	if got, err := d.TextSearchParserByName(ctx, "other", `P "2"`); err != nil || got.Headline != cat("prsd_headline") || got.Comment != "pc" {
		t.Errorf("parser: %v, %+v", err, got)
	}
	if got, err := d.TextSearchTemplateByName(ctx, "other", `T "2"`); err != nil || got.Init != cat("dsimple_init") || got.Comment != "tc" {
		t.Errorf("template: %v, %+v", err, got)
	}
	dc, err := d.CreateTextSearchDictionary(ctx, CreateTextSearchDictionaryRequest{Schema: "app", Name: "d", Template: ObjectName{Schema: "other", Name: `T "2"`},
		Options: []ParameterSetting{{Name: "stopwords", Value: "english"}, {Name: "accept", Value: "false"}}})
	l.ok("create dictionary", err)
	l.ok("alter dictionary", dc.AlterOptions(ctx, []ParameterSetting{{Name: "accept", Value: "true"}}, "stopwords"))
	if got, err := d.TextSearchDictionaryByName(ctx, "app", "d"); err != nil || got.Options != "accept = 'true'" {
		t.Errorf("dictionary: %v, %+v", err, got)
	}
	l.ok("own dictionary", dc.SetOwner(ctx, l.own))
	l.ok("comment dictionary", dc.SetComment(ctx, "dc"))
	c, err := d.CreateTextSearchConfiguration(ctx, CreateTextSearchConfigurationRequest{Schema: "app", Name: "c", Parser: cat("default")})
	l.ok("create configuration", err)
	mine, simple := ObjectName{Schema: "app", Name: "d"}, cat("simple")
	mapped := func(what string, want map[string][]ObjectName) {
		t.Helper()
		got, err := d.TextSearchConfigurationByName(ctx, "app", "c")
		l.ok("read configuration", err)
		if len(got.Mappings) != len(want) {
			t.Errorf("%s: mappings %+v, want %v", what, got.Mappings, want)
		}
		for _, m := range got.Mappings {
			if !slices.Equal(m.Dictionaries, want[m.TokenType]) {
				t.Errorf("%s: %s maps to %v, want %v", what, m.TokenType, m.Dictionaries, want[m.TokenType])
			}
		}
	}
	l.ok("add mapping", c.AddMapping(ctx, []string{"word", "asciiword"}, mine, simple))
	mapped("add", map[string][]ObjectName{"word": {mine, simple}, "asciiword": {mine, simple}})
	l.ok("alter mapping", c.AlterMapping(ctx, []string{"word"}, simple))
	l.ok("drop mapping", c.DropMapping(ctx, "asciiword"))
	mapped("alter and drop", map[string][]ObjectName{"word": {simple}})
	l.ok("replace dictionary", c.ReplaceDictionary(ctx, simple, mine))
	mapped("replace", map[string][]ObjectName{"word": {mine}})
	cp, err := d.CreateTextSearchConfiguration(ctx, CreateTextSearchConfigurationRequest{Schema: "app", Name: "e", Copy: cat("english")})
	l.ok("copy configuration", err)
	if len(cp.Mappings) == 0 {
		t.Errorf("copied configuration maps nothing: %+v", cp)
	}
	l.wantCode("drop a mapped dictionary", dc.Drop(ctx, DropOptions{}), "2BP01")
	for _, o := range []struct {
		what string
		err  error
	}{{"rename configuration", cp.Rename(ctx, "e2")}, {"move configuration", cp.SetSchema(ctx, "other")}, {"own configuration", cp.SetOwner(ctx, l.own)},
		{"comment configuration", cp.SetComment(ctx, "cc")}, {"drop configuration", cp.Drop(ctx, DropOptions{})}, {"drop configuration c", c.Drop(ctx, DropOptions{})},
		{"rename dictionary", dc.Rename(ctx, "d2")}, {"move dictionary", dc.SetSchema(ctx, "other")}, {"drop template cascade", tm.Drop(ctx, DropOptions{Cascade: true})},
		{"drop parser", p.Drop(ctx, DropOptions{})}} {
		l.ok(o.what, o.err)
	}
	if _, err := d.TextSearchDictionaryByName(context.WithoutCancel(ctx), "other", "d2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("CASCADE left the template's dictionary: %v", err)
	}
}
