package pgmotest_test

import (
	"context"
	"slices"
	"testing"

	"github.com/radix29/pgmo/pgmotest"
)

// TestRuleForms: OnRegexp and OnFunc answer as On does, in the order added,
// and every form returns the Fake so rules chain.
func TestRuleForms(t *testing.T) {
	f := pgmotest.New(t)
	got := f.On("FROM a", pgmotest.Rows([]any{"on"})).
		OnRegexp(`FROM\s+b\b`, pgmotest.Rows([]any{"regexp"})).
		OnFunc(func(q pgmotest.Query) bool { return q.Arg(0) == "c" }, pgmotest.Rows([]any{"func"})).
		OnExec("UPDATE", pgmotest.Tag("UPDATE 2"))
	if got != f {
		t.Fatal("the rule methods do not return the Fake")
	}
	ctx := context.Background()
	for _, c := range []struct {
		sql  string
		args []any
		want string
	}{
		{"SELECT x FROM a", nil, "on"},
		{"SELECT x FROM\n  b", nil, "regexp"},
		{"SELECT x FROM bb WHERE y = $1", []any{"c"}, "func"},
		{"SELECT x FROM a WHERE y = $1", []any{"c"}, "on"}, // the earlier rule wins
	} {
		var s string
		if err := f.QueryRow(ctx, c.sql, c.args...).Scan(&s); err != nil || s != c.want {
			t.Errorf("%q answered %q, %v; want %q", c.sql, s, err, c.want)
		}
	}
	if tag, err := f.Exec(ctx, "UPDATE t SET x = 1"); err != nil || tag.String() != "UPDATE 2" {
		t.Errorf("OnExec: tag %q, %v", tag, err)
	}
}

// TestOnFuncMayReadTheFake: rules are matched outside the Fake's lock, so a
// rule reading Queries does not deadlock.
func TestOnFuncMayReadTheFake(t *testing.T) {
	f := pgmotest.New(t)
	f.OnFunc(func(pgmotest.Query) bool { return len(f.Queries()) > 0 }, pgmotest.Rows([]any{int64(1)}))
	var n int64
	if err := f.QueryRow(context.Background(), "SELECT 1").Scan(&n); err != nil || n != 1 {
		t.Errorf("answered %d, %v", n, err)
	}
}

func TestQueryBound(t *testing.T) {
	for _, c := range []struct {
		text string
		args []any
		want string
	}{
		{"SELECT 1", nil, "SELECT 1"},
		{"WHERE a = $1 AND b = $2", []any{"O'Brien", int64(7)}, "WHERE a = 'O''Brien' AND b = 7"},
		{"WHERE a = $1", []any{`c:\x`}, `WHERE a = E'c:\\x'`},
		{"WHERE a = $1 OR b = $2 OR c = $3", []any{nil, true, 1.5}, "WHERE a = NULL OR b = true OR c = 1.5"},
		{"VALUES ($10, $1)", []any{"x"}, "VALUES ($10, 'x')"},                                  // no 10th argument
		{"VALUES ($1)", []any{[]byte("x")}, "VALUES ($1)"},                                     // no literal for the type
		{"SELECT '$1', $$ $1 $$, $1 -- $1", []any{int32(3)}, "SELECT '$1', $$ $1 $$, 3 -- $1"}, // as the lexer finds them
	} {
		if got := (pgmotest.Query{Text: c.text, Args: c.args}).Bound(); got != c.want {
			t.Errorf("Bound(%q, %v) = %q, want %q", c.text, c.args, got, c.want)
		}
	}
}

func TestQueryString(t *testing.T) {
	if got := (pgmotest.Query{Text: "\n SELECT $1\n"}).String(); got != "SELECT $1" {
		t.Errorf("no args: %q", got)
	}
	if got := (pgmotest.Query{Text: "SELECT $1, $2", Args: []any{"a", 2}}).String(); got != "SELECT $1, $2 [a 2]" {
		t.Errorf("args: %q", got)
	}
}

// TestTxLog lists what pgx sent to begin and end transactions and
// savepoints, not the caller's own Exec of the same text.
func TestTxLog(t *testing.T) {
	f := pgmotest.New(t)
	ctx := context.Background()
	tx, err := f.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := sp.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	sp, err = tx.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := sp.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "commit"); err != nil { // the caller's, not pgx's
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	tx, err = f.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"begin", "savepoint sp_1", "rollback to savepoint sp_1", "savepoint sp_2", "release savepoint sp_2", "commit",
		"begin", "rollback",
	}
	if got := f.TxLog(); !slices.Equal(got, want) {
		t.Errorf("TxLog() = %q\nwant      %q", got, want)
	}
}
