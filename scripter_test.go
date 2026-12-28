package pgmo_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// statements are the texts f was sent, in order.
func statements(f *pgmotest.Fake) []string {
	var out []string
	for _, q := range f.Queries() {
		out = append(out, q.Text)
	}
	return out
}

// A script reads its object in a transaction of its own on the object's
// database: BEGIN, the settings pinned (search_path bound as $1, never
// written into the text), the read inside the transaction, ROLLBACK. The
// schema's script restates its owner, comment, ACL from the kind's default
// and the default privileges set in it.
func TestScriptSchemaReadsUnderFixedSettings(t *testing.T) {
	f := pgmotest.New(t)
	other := f.Database("appdb")
	other.On("FROM pg_catalog.pg_namespace n", schemaRows(rowSchemaApp))
	sc := pgmo.NewScripter(f.Server().DatabaseRef("appdb"), pgmo.DefaultScriptOptions())

	got, err := sc.ScriptSchema(t.Context(), "app")
	if err != nil {
		t.Fatal(err)
	}
	want := `CREATE SCHEMA app;

ALTER SCHEMA app OWNER TO app;

COMMENT ON SCHEMA app IS 'the app';

GRANT USAGE ON SCHEMA app TO "B b" WITH GRANT OPTION;

GRANT CREATE ON SCHEMA app TO PUBLIC;

ALTER DEFAULT PRIVILEGES FOR ROLE "B b" IN SCHEMA app GRANT USAGE ON TYPES TO app WITH GRANT OPTION;

ALTER DEFAULT PRIVILEGES FOR ROLE app IN SCHEMA app GRANT USAGE ON TYPES TO "B b";

ALTER DEFAULT PRIVILEGES FOR ROLE app IN SCHEMA app GRANT SELECT ON TABLES TO "B b";

ALTER DEFAULT PRIVILEGES FOR ROLE app IN SCHEMA app GRANT SELECT ON TABLES TO PUBLIC;
`
	if got != want {
		t.Errorf("script =\n%s\nwant\n%s", got, want)
	}
	qs := other.Queries()
	if len(qs) != 4 || qs[0].Text != "begin" || qs[3].Text != "rollback" {
		t.Fatalf("sent %q", statements(other))
	}
	set, read := qs[1], qs[2]
	if set.Kind != pgmotest.KindExec || set.Tx != qs[0].Tx || set.Arg(0) != "pg_catalog, pg_temp" {
		t.Errorf("settings = %+v", set)
	}
	for _, w := range []string{"pg_catalog.set_config('search_path', $1, true)", "'standard_conforming_strings', 'on'",
		"'DateStyle', 'ISO'", "'IntervalStyle', 'postgres'", "'extra_float_digits', '3'", "'quote_all_identifiers', 'off'"} {
		if !strings.Contains(set.Text, w) {
			t.Errorf("no %q in %s", w, set.Text)
		}
	}
	if read.Tx != qs[0].Tx || read.Tx == 0 {
		t.Errorf("the read ran in tx %d, the script's is %d", read.Tx, qs[0].Tx)
	}
	if len(f.Queries()) != 1 { // the version read only: nothing on the Server's own database
		t.Errorf("sent on the Server's database: %q", statements(f))
	}

	// DROP alone reads the object too (the verb's statement names it as
	// read), and writes the DROP with its modifiers.
	drop := pgmo.NewScripter(f.Server().DatabaseRef("appdb"), pgmo.ScriptOptions{Verb: pgmo.ScriptDrop, IfExists: true, Cascade: true})
	if got, err := drop.ScriptSchema(t.Context(), "app"); err != nil || got != "DROP SCHEMA IF EXISTS app CASCADE;\n" {
		t.Errorf("DROP = %q, %v", got, err)
	}
}

// A failed read ends the script's transaction and returns the read's
// error, unwrapped once more by nobody: the read named the operation.
func TestScriptReadFailureRollsBack(t *testing.T) {
	f := pgmotest.New(t)
	other := f.Database("appdb")
	other.On("FROM pg_catalog.pg_namespace n", schemaRows())
	sc := pgmo.NewScripter(f.Server().DatabaseRef("appdb"), pgmo.DefaultScriptOptions())
	if _, err := sc.ScriptSchema(t.Context(), "gone"); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if s := statements(other); len(s) != 4 || s[3] != "rollback" {
		t.Errorf("sent %q", s)
	}
}

// Inside the caller's InTransaction on the database, the script's reads
// are a savepoint of it, rolled back to after; another database is
// refused, as any read of it there.
func TestScriptInsideInTransaction(t *testing.T) {
	f := pgmotest.New(t)
	f.On("FROM pg_catalog.pg_namespace n", schemaRows(rowSchemaApp))
	s := f.Server()
	sc := pgmo.NewScripter(s.DatabaseRef(pgmotest.DefaultDatabase), pgmo.DefaultScriptOptions())
	other := pgmo.NewScripter(s.DatabaseRef("appdb"), pgmo.DefaultScriptOptions())
	err := s.InTransaction(t.Context(), func(ctx context.Context) error {
		if _, err := sc.ScriptSchema(ctx, "app"); err != nil {
			return err
		}
		if _, err := other.ScriptSchema(ctx, "app"); !errors.Is(err, pgmo.ErrUnsupported) {
			t.Errorf("another database: %v, want ErrUnsupported", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got := statements(f)
	want := []string{"begin", "savepoint sp_1", got[3], got[4], "rollback to savepoint sp_1", "commit"}
	if len(got) != 7 || !slices.Equal(got[1:], want) {
		t.Errorf("sent %q", got)
	}
}

// The whole-database script reads in one REPEATABLE READ, READ ONLY
// transaction of its own (inside InTransaction a savepoint, which cannot
// change its isolation), pinned to the script's settings, and rolls it
// back; another verb than CREATE is refused before anything is sent.
func TestScriptDatabaseObjectsSnapshot(t *testing.T) {
	f := pgmotest.New(t)
	other := f.Database("appdb")
	other.On("FROM pg_catalog.", pgmotest.Rows()) // an empty database
	sc := pgmo.NewScripter(f.Server().DatabaseRef("appdb"), pgmo.DefaultScriptOptions())
	r, err := sc.ScriptDatabaseObjectList(t.Context(), pgmo.ObjectScriptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Objects) != 0 || len(r.Warnings) != 0 || !strings.HasPrefix(r.Preamble, "SET check_function_bodies = false;") {
		t.Errorf("empty database: %+v", r)
	}
	qs := statements(other)
	if len(qs) < 4 || qs[0] != "begin" || qs[1] != "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY" ||
		!strings.Contains(qs[2], "set_config('search_path', $1, true)") || qs[len(qs)-1] != "rollback" {
		t.Errorf("statements = %q", qs)
	}
	for _, q := range other.Queries() {
		if strings.Contains(q.Text, "set_config('search_path'") && (len(q.Args) != 1 || q.Args[0] != "pg_catalog, pg_temp") {
			t.Errorf("render path %v", q.Args)
		}
	}

	// Inside InTransaction: a savepoint, no SET TRANSACTION.
	g := pgmotest.New(t)
	g.On("FROM pg_catalog.", pgmotest.Rows())
	gsc := pgmo.NewScripter(g.Server().DatabaseRef(pgmotest.DefaultDatabase), pgmo.DefaultScriptOptions())
	if err := g.Server().InTransaction(t.Context(), func(ctx context.Context) error {
		_, err := gsc.ScriptDatabaseObjectList(ctx, pgmo.ObjectScriptOptions{})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, q := range statements(g) {
		if strings.HasPrefix(q, "SET TRANSACTION") {
			t.Errorf("SET TRANSACTION inside InTransaction: %q", statements(g))
		}
	}

	// A failed read ends the script and rolls back.
	h := pgmotest.New(t)
	hdb := h.Database("appdb")
	hdb.On("FROM pg_catalog.pg_depend d", pgmotest.Fail(errors.New("boom")))
	hdb.On("FROM pg_catalog.", pgmotest.Rows())
	if _, err := pgmo.NewScripter(h.Server().DatabaseRef("appdb"), pgmo.DefaultScriptOptions()).
		ScriptDatabaseObjects(t.Context(), pgmo.ObjectScriptOptions{}); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("failed read: %v", err)
	}
	if qs := statements(hdb); qs[len(qs)-1] != "rollback" {
		t.Errorf("after a failed read: %q", qs)
	}

	for _, v := range []pgmo.ScriptVerb{pgmo.ScriptDrop, pgmo.ScriptDropAndCreate, pgmo.ScriptAlter} {
		k := pgmotest.New(t)
		o := pgmo.DefaultScriptOptions()
		o.Verb = v
		_, err := pgmo.NewScripter(k.Server().DatabaseRef("appdb"), o).ScriptDatabaseObjects(t.Context(), pgmo.ObjectScriptOptions{})
		if !errors.Is(err, pgmo.ErrInvalidRequest) || len(statements(k.Database("appdb"))) != 0 {
			t.Errorf("%s: %v, sent %q", v, err, statements(k.Database("appdb")))
		}
	}
}

// An interrupted DROP DATABASE leaves -2 in place of the connection limit,
// which CREATE DATABASE takes from no one: the script makes the database
// without a limit and says that it was lost.
func TestScriptInvalidDatabase(t *testing.T) {
	const lost = "-- the database is invalid (an interrupted DROP DATABASE), which overwrote its connection limit: none is scripted\n"
	for _, tc := range []struct {
		limit   int32
		invalid bool
		option  string
	}{
		{-2, true, ""}, {-1, false, ""}, {0, false, "CONNECTION LIMIT = 0"}, {7, false, "CONNECTION LIMIT = 7"},
	} {
		row := slices.Clone(rowDBBuiltin)
		row[1], row[12] = "inv", tc.limit
		f := pgmotest.New(t)
		f.On("FROM pg_catalog.pg_database d", databaseRows(row))
		script, err := pgmo.NewScripter(f.Server().DatabaseRef("inv"), pgmo.DefaultScriptOptions()).ScriptDatabase(t.Context())
		if err != nil {
			t.Errorf("limit %d: %v", tc.limit, err)
			continue
		}
		if strings.Contains(script, lost) != tc.invalid || !strings.Contains(script, "CREATE DATABASE inv") ||
			strings.Contains(script, "CONNECTION LIMIT") != (tc.option != "") || !strings.Contains(script, tc.option) {
			t.Errorf("limit %d:\n%s", tc.limit, script)
		}
	}
}

// DROP DATABASE refuses a template, so a template's DROP is preceded by the
// statement clearing the flag — under IfExists in a block passing over a
// database that is not there, as ALTER DATABASE has no IF EXISTS. CREATE and
// a database that is no template are written without it.
func TestScriptDatabaseDrop(t *testing.T) {
	template, plain := slices.Clone(rowDBICU), slices.Clone(rowDBBuiltin)
	template[1], plain[1] = "T $$ 'x", "T $$ 'x"
	const (
		alter   = `ALTER DATABASE "T $$ 'x" IS_TEMPLATE false`
		guarded = "DO $_$\nBEGIN\n    " + alter + ";\nEXCEPTION WHEN invalid_catalog_name THEN NULL;\nEND\n$_$;\n\n"
		drop    = `DROP DATABASE "T $$ 'x";` + "\n"
		dropIf  = `DROP DATABASE IF EXISTS "T $$ 'x";` + "\n"
	)
	for _, tc := range []struct {
		name     string
		row      []any
		verb     pgmo.ScriptVerb
		ifExists bool
		want     string // what is written before the CREATE DATABASE half
	}{
		{"template", template, pgmo.ScriptDrop, false, alter + ";\n\n" + drop},
		{"template, if exists", template, pgmo.ScriptDrop, true, guarded + dropIf},
		{"template, and create", template, pgmo.ScriptDropAndCreate, false, alter + ";\n\n" + drop},
		{"template, and create, if exists", template, pgmo.ScriptDropAndCreate, true, guarded + dropIf},
		{"template, create", template, pgmo.ScriptCreate, false, ""},
		{"plain", plain, pgmo.ScriptDrop, false, drop},
		{"plain, if exists", plain, pgmo.ScriptDrop, true, dropIf},
		{"plain, and create", plain, pgmo.ScriptDropAndCreate, false, drop},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := pgmotest.New(t)
			f.On("FROM pg_catalog.pg_database d", databaseRows(tc.row))
			o := pgmo.DefaultScriptOptions()
			o.Verb, o.IfExists = tc.verb, tc.ifExists
			script, err := pgmo.NewScripter(f.Server().DatabaseRef("T $$ 'x"), o).ScriptDatabase(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			got, create, found := strings.Cut(script, "-- CREATE DATABASE cannot run")
			got = strings.TrimSuffix(got, "\n")
			if tc.verb == pgmo.ScriptDrop {
				got = script
			}
			if got != tc.want {
				t.Errorf("before the CREATE:\n%s\nwant\n%s", got, tc.want)
			}
			if found != (tc.verb != pgmo.ScriptDrop) {
				t.Errorf("CREATE half written = %v:\n%s", found, script)
			}
			if found && strings.Contains(create, "IS_TEMPLATE = true") != (tc.row[10] == true) {
				t.Errorf("CREATE half does not restate the template flag:\n%s", create)
			}
		})
	}
}
