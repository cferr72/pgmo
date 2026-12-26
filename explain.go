package pgmo

// explain.go is EXPLAIN: a statement's plan as the server chooses it, and
// with ANALYZE as it ran — PostgreSQL's counterpart of SQL Server's
// estimated and actual execution plans (gosmo's EstimatedPlan, ActualPlan).
// P6.5. The plan comes back as FORMAT JSON, parsed by ParseExplainJSON
// (explain_plan.go).
//
// The statement is the caller's text, sent as written: EXPLAIN takes no
// bound parameters, and a generic plan (GENERIC_PLAN, 16+) is the plan of
// text that still holds its $1, $2 … — a bound value would be folded into
// the plan as a constant (probed on the lab: oid = $1 bound to NULL plans as
// a one-time-false Result). So it goes over the simple protocol, which pgx
// can send unparameterised only through the session itself (sendText,
// statement.go), and never into pgx's statement cache.
//
// The simple protocol runs every statement in the text, so the text must be
// one statement: oneStatement refuses a second one before anything is sent.
// Otherwise "SELECT 1; COMMIT; DELETE FROM t" would EXPLAIN the SELECT, end
// the transaction meant to undo it and run the DELETE.
//
// Every EXPLAIN runs in a transaction of its own — a savepoint inside
// InTransaction — that is rolled back: ANALYZE executes the statement, and
// rolling back is what makes "show me the actual plan" of an UPDATE safe.
// It is rolled back for a SELECT too, which may call a function that writes.
// ExplainOptions.KeepEffects commits instead.

import (
	"context"
	"fmt"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ExplainSerialize is EXPLAIN's SERIALIZE option (17+): with ANALYZE, also
// convert the result rows to wire format, as sending them would, and report
// the time and volume.
type ExplainSerialize string

const (
	ExplainSerializeNone   ExplainSerialize = ""       // not asked for
	ExplainSerializeText   ExplainSerialize = "text"   // text format, as the simple protocol sends rows
	ExplainSerializeBinary ExplainSerialize = "binary" // binary format
)

// ExplainOptions are EXPLAIN's options; FORMAT is always JSON. Every
// boolean but an Analyze that is off is sent explicitly, true or false, so
// the server's defaults — which change across releases (BUFFERS is on with
// ANALYZE from 18) — do not: the zero value is a plain estimated plan on
// every release, and one that takes hypopg's hypothetical indexes into
// account, which "ANALYZE false" would leave out.
type ExplainOptions struct {
	// Analyze runs the statement and reports what each node actually did:
	// rows, loops and, with Timing, time. The statement's effects are rolled
	// back unless KeepEffects.
	Analyze bool

	// Buffers reports shared, local and temporary buffer use per node, and
	// in planning. Verbose adds each node's output columns, schema-qualified
	// names and, with compute_query_id on, the query identifier. Settings
	// reports the planner settings that differ from their defaults.
	Buffers, Verbose, Settings bool

	// WAL reports the WAL each node generated, Timing the time each node
	// took, both needing Analyze. Summary reports planning time, and with
	// Analyze execution time and trigger times.
	WAL, Timing, Summary bool

	// GenericPlan plans the statement for any parameter values: the text
	// may hold $1, $2 … unbound, as pg_stat_statements shows a query.
	// PostgreSQL 16 or later; not with Analyze.
	GenericPlan bool

	// Memory reports the planner's memory use. Serialize, with Analyze,
	// reports converting the result to wire format. PostgreSQL 17 or later.
	Memory    bool
	Serialize ExplainSerialize

	// IO, with Analyze, reports the prefetching and the I/O requests of the
	// nodes that read a relation as a stream. PostgreSQL 19 or later.
	IO bool

	// KeepEffects commits what the statement did under Analyze, instead of
	// rolling it back. Without Analyze nothing is executed and it changes
	// nothing.
	KeepEffects bool
}

// statement is EXPLAIN with o's options, ready for the statement's text, or
// the refusal of options the server at num cannot take or that cannot go
// together. op names the operation in the error.
func (o ExplainOptions) statement(num int, op string) (string, error) {
	needsAnalyze := func(name string, set bool) error {
		if set && !o.Analyze {
			return invalidf("pgmo: %s: %s needs Analyze", op, name)
		}
		return nil
	}
	for _, check := range []error{
		needsAnalyze("WAL", o.WAL),
		needsAnalyze("Timing", o.Timing),
		needsAnalyze("Serialize", o.Serialize != ExplainSerializeNone),
		needsAnalyze("IO", o.IO),
	} {
		if check != nil {
			return "", check
		}
	}
	if o.GenericPlan && o.Analyze {
		return "", invalidf("pgmo: %s: GenericPlan cannot go with Analyze: a generic plan has no parameter values to run with", op)
	}
	switch o.Serialize {
	case ExplainSerializeNone, ExplainSerializeText, ExplainSerializeBinary:
	default:
		return "", invalidf("pgmo: %s: unknown Serialize %q", op, string(o.Serialize))
	}
	if o.GenericPlan && before(num, PostgreSQL16) {
		return "", refusalf(ErrUnsupportedVersion, "pgmo: %s: GenericPlan needs %s or later; the server is %s", op, PostgreSQL16, ServerVersion(num))
	}
	if (o.Memory || o.Serialize != ExplainSerializeNone) && before(num, PostgreSQL17) {
		return "", refusalf(ErrUnsupportedVersion, "pgmo: %s: Memory and Serialize need %s or later; the server is %s", op, PostgreSQL17, ServerVersion(num))
	}
	if o.IO && before(num, PostgreSQL19) {
		return "", refusalf(ErrUnsupportedVersion, "pgmo: %s: IO needs %s or later; the server is %s", op, PostgreSQL19, ServerVersion(num))
	}

	var b strings.Builder
	b.WriteString("EXPLAIN (FORMAT JSON")
	flag := func(name string, on bool) {
		fmt.Fprintf(&b, ", %s %t", name, on)
	}
	// Never "ANALYZE false": the hypopg extension takes the word alone for an
	// EXPLAIN ANALYZE and leaves its hypothetical indexes out of the plan.
	if o.Analyze {
		flag("ANALYZE", true)
	}
	flag("VERBOSE", o.Verbose)
	flag("BUFFERS", o.Buffers)
	flag("SETTINGS", o.Settings)
	flag("WAL", o.WAL)
	flag("TIMING", o.Timing)
	flag("SUMMARY", o.Summary)
	// The gated options go only when asked for: an older server does not
	// know their names even to turn them off.
	if o.GenericPlan {
		b.WriteString(", GENERIC_PLAN true")
	}
	if o.Memory {
		b.WriteString(", MEMORY true")
	}
	if o.Serialize != ExplainSerializeNone {
		b.WriteString(", SERIALIZE ")
		b.WriteString(string(o.Serialize))
	}
	if o.IO {
		b.WriteString(", IO true")
	}
	b.WriteString(")\n")
	return b.String(), nil
}

// Prefix is the EXPLAIN that o makes, for a server of version v, with the
// statement's text to follow it: "EXPLAIN (FORMAT JSON, …)\n". It is for a
// caller that runs EXPLAIN on a session of its own — a query window's, whose
// temporary tables, settings and open transaction Explain's pool cannot
// see — and so owns what Explain does around it: one statement, and the
// transaction that undoes an Analyze. Options v cannot take, or that cannot
// go together, are refused as Explain refuses them; KeepEffects is the
// caller's to honour. A zero v is taken as new enough for every option.
func (o ExplainOptions) Prefix(v ServerVersion) (string, error) {
	return o.statement(int(v), "explain")
}

// oneStatement checks that sql is one statement, which is all verb (EXPLAIN,
// COPY) takes and all the simple protocol may be handed here (see the file
// comment): after the first top-level semicolon only white space, comments
// and more semicolons may follow. params reports a $N parameter outside any
// literal, which only the session itself can send unbound (sendText). It
// does not parse: what verb cannot take, the server refuses. op names the
// operation in the error.
func oneStatement(sql, op, verb string) (params bool, err error) {
	seen, ended := false, false
	for sp := range pgsql.Spans(sql) {
		switch {
		case sp.IsComment():
			continue
		case sp.Kind == pgsql.SpanCode:
			for _, c := range sql[sp.Start:sp.End] {
				switch {
				case c == ';' && !seen:
					return false, invalidf("pgmo: %s: the text starts with an empty statement", op)
				case c == ';':
					ended = true
				case strings.ContainsRune(" \t\r\n\f\v", c):
				case ended:
					return false, invalidf("pgmo: %s: the text holds more than one statement; %s takes one", op, verb)
				default:
					seen = true
				}
			}
			continue
		case ended:
			return false, invalidf("pgmo: %s: the text holds more than one statement; %s takes one", op, verb)
		case sp.Kind == pgsql.SpanParam:
			params = true
		}
		seen = true
	}
	if !seen {
		return false, invalidf("pgmo: %s: no statement", op)
	}
	return params, nil
}

// Explain plans sql — one statement EXPLAIN can take: SELECT, INSERT,
// UPDATE, DELETE, MERGE, VALUES, EXECUTE, DECLARE, CREATE TABLE AS or
// CREATE MATERIALIZED VIEW AS — in this database, and returns the plan the
// server reported, parsed. The text is sent as written, after
// "EXPLAIN (FORMAT JSON, …)"; a text holding a second statement is refused
// with ErrInvalidRequest before anything is sent.
//
// Without Analyze nothing is executed, and a transient failure is retried
// as any read. With Analyze the statement runs, once, in a transaction of
// its own that is then rolled back (a savepoint inside InTransaction) —
// unless opts.KeepEffects, which commits it. What a rollback cannot undo is
// not undone: sequences advanced by nextval, work done through dblink or
// another session. Under WithScript, Analyze is refused with
// ErrInvalidRequest: a script cannot capture a plan.
//
// Options the server is too old for are refused with ErrUnsupportedVersion,
// and options that cannot go together with ErrInvalidRequest, before
// anything is sent. Any role may explain what it may run.
func (d *Database) Explain(ctx context.Context, sql string, opts ExplainOptions) (*ExplainResult, error) {
	op := fmt.Sprintf("explain in database %q", d.Name)
	params, err := oneStatement(sql, "explain", "EXPLAIN")
	if err != nil {
		return nil, err
	}
	head, err := opts.statement(int(d.server.version), op)
	if err != nil {
		return nil, err
	}
	if opts.Analyze && Scripting(ctx) {
		return nil, invalidf("pgmo: %s: Analyze runs the statement, which a script cannot capture; explain outside WithScript", op)
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	ctx, release := d.server.bound(ctx)
	defer release()

	stmt := head + sql
	commit := opts.Analyze && opts.KeepEffects
	run := func() (string, error) { return sendText(ctx, q, stmt, params, commit) }
	var text string
	if opts.Analyze {
		text, err = run() // it executed: never again
	} else {
		text, err = retryRead(ctx, q, run)
	}
	if err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, cancelCause(ctx, err))
	}
	plans, err := parseExplain([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return &ExplainResult{
		JSON:       []byte(text),
		Plans:      plans,
		RolledBack: opts.Analyze && !opts.KeepEffects,
	}, nil
}
