//go:build livedb

package pgmo

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// TestLiveScriptDatabaseSelection: a selection of objects takes their parts
// along, warns of what they need that was left out, and replays.
func TestLiveScriptDatabaseSelection(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE SCHEMA s`,
		`CREATE TYPE s.mood AS ENUM ('a', 'b')`,
		`CREATE TABLE s.p (id integer PRIMARY KEY)`,
		`CREATE TABLE s.c (id serial PRIMARY KEY, p integer REFERENCES s.p, m s.mood, n integer CHECK (n > 0))`,
		`CREATE INDEX ci ON s.c (p)`,
		`CREATE STATISTICS s.cs ON p, n FROM s.c`,
		`CREATE VIEW s.v AS SELECT id FROM s.c`,
		`CREATE VIEW s.other AS SELECT id FROM s.p`,
		`CREATE FUNCTION s.f(integer) RETURNS integer LANGUAGE sql AS 'SELECT 1'`,
		`CREATE FUNCTION s.f(text) RETURNS integer LANGUAGE sql AS 'SELECT 2'`)

	list, err := NewScripter(l.s.DatabaseRef(l.db), DefaultScriptOptions()).ListDatabaseObjects(context.Background(), ObjectScriptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, o := range list {
		if o.SQL != "" {
			t.Errorf("%s listed with SQL", o.Label)
		}
		labels = append(labels, o.Label)
	}
	want := []string{"schema s", "type s.mood", "function s.f(integer)", "function s.f(text)",
		"sequence s.c_id_seq", "table s.c", "table s.p", "view s.other", "view s.v"}
	if !slices.Equal(labels, want) {
		t.Errorf("listed %q, want %q", labels, want)
	}

	pick := func(names ...string) ObjectScriptOptions {
		return ObjectScriptOptions{Select: func(o ScriptedObject) bool {
			if o.Table != "" {
				t.Errorf("asked about a part: %s", o.Label)
			}
			return slices.Contains(names, o.Label)
		}}
	}
	r := l.scriptDatabase(DefaultScriptOptions(), pick("schema s", "table s.c", "sequence s.c_id_seq", "view s.v", "function s.f(text)"))
	text := r.String()
	for _, s := range []string{"CREATE TABLE s.c", "CREATE INDEX ci", "CREATE STATISTICS s.cs", "REFERENCES s.p", "OWNED BY", "VIEW s.v", "f(text)"} {
		if !strings.Contains(text, s) {
			t.Errorf("no %q in\n%s", s, text)
		}
	}
	for _, s := range []string{"CREATE TABLE s.p", "CREATE TYPE", "s.other", "f(integer)"} {
		if strings.Contains(text, s) {
			t.Errorf("%q scripted, not selected", s)
		}
	}
	warnings := strings.Join(r.Warnings, "\n")
	for _, s := range []string{"table s.c needs type s.mood, which is not selected", "needs table s.p, which is not selected"} {
		if !strings.Contains(warnings, s) {
			t.Errorf("no warning %q in %q", s, r.Warnings)
		}
	}

	// A selection with all it needs warns of nothing and replays.
	r = l.scriptDatabase(DefaultScriptOptions(), pick("schema s", "type s.mood", "table s.c", "table s.p", "sequence s.c_id_seq", "view s.v"))
	if len(r.Warnings) > 0 {
		t.Errorf("warnings %q", r.Warnings)
	}
	l.recreate()
	l.exec(l.conn, r.String())
}
