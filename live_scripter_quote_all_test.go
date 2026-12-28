//go:build livedb

package pgmo

import "testing"

// TestLiveScriptQuoteAllIdentifiers: a script is the same in a session with
// quote_all_identifiers on, whose server-rendered text quotes every name.
func TestLiveScriptQuoteAllIdentifiers(t *testing.T) {
	l := newLiveScripter(t)
	l.fixture()
	// Lower-case names, which the server quotes only under the setting.
	l.exec(l.conn, `CREATE SCHEMA app`, `CREATE TABLE app.t (a integer, b integer)`,
		`CREATE INDEX t_a ON app.t (a) WITH (deduplicate_items = off)`,
		`CREATE STATISTICS app.st ON a, b FROM app.t`,
		`CREATE FUNCTION app.f(x integer) RETURNS integer LANGUAGE sql AS 'SELECT x'`,
		`CREATE PROCEDURE app.p(x integer) LANGUAGE sql AS 'SELECT x'`)
	quoting, err := Connect(l.ctx, ConnectionOptions{ConnString: *liveConnString,
		Params: map[string]string{"quote_all_identifiers": "on"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(quoting.Close)
	objs := append(l.objects(),
		scripted{"function app.f", func(sc *Scripter) (string, error) { return sc.ScriptFunction(l.ctx, "app", "f", []OID{23}) }},
		scripted{"procedure app.p", func(sc *Scripter) (string, error) { return sc.ScriptProcedure(l.ctx, "app", "p", []OID{23}) }},
		scripted{"table app.t", func(sc *Scripter) (string, error) { return sc.ScriptTable(l.ctx, "app", "t") }})
	plain := l.s
	for _, bare := range []bool{false, true} {
		opts := DefaultScriptOptions()
		opts.IfNotExists = true
		opts.SchemaQualify = !bare
		l.s = plain
		want := l.scriptAll(objs, opts)
		l.s = quoting
		got := l.scriptAll(objs, opts)
		l.s = plain
		for i, o := range objs {
			if got[i] != want[i] {
				t.Errorf("SchemaQualify %t: %s =\n%s\nwant\n%s", opts.SchemaQualify, o.what, got[i], want[i])
			}
		}
	}
}
