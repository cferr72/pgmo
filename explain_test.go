package pgmo_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// explainDoc is a minimal EXPLAIN (FORMAT JSON) document.
const explainDoc = `[{"Plan": {"Node Type": "Result", "Startup Cost": 0.00, "Total Cost": 0.01, "Plan Rows": 1, "Plan Width": 4}}]`

// Explain sends its options explicitly but an ANALYZE that is off (hypopg
// would take it for one that is on), the text as written over the simple
// protocol, inside a transaction it rolls back — or commits for KeepEffects
// — and parses what comes back.
func TestExplainStatement(t *testing.T) {
	for _, c := range []struct {
		name string
		opts pgmo.ExplainOptions
		sql  string
		head string
		end  string
	}{
		{"estimated", pgmo.ExplainOptions{}, "SELECT 1",
			"EXPLAIN (FORMAT JSON, VERBOSE false, BUFFERS false, SETTINGS false, WAL false, TIMING false, SUMMARY false)\n", "rollback"},
		{"analyzed", pgmo.ExplainOptions{Analyze: true, Buffers: true, Verbose: true, Settings: true, WAL: true, Timing: true, Summary: true}, "UPDATE t SET a = 1;",
			"EXPLAIN (FORMAT JSON, ANALYZE true, VERBOSE true, BUFFERS true, SETTINGS true, WAL true, TIMING true, SUMMARY true)\n", "rollback"},
		{"gated", pgmo.ExplainOptions{Analyze: true, Memory: true, Serialize: pgmo.ExplainSerializeText}, "-- note\nSELECT 1 /* x */ ; ;",
			"EXPLAIN (FORMAT JSON, ANALYZE true, VERBOSE false, BUFFERS false, SETTINGS false, WAL false, TIMING false, SUMMARY false, MEMORY true, SERIALIZE text)\n", "rollback"},
		{"kept", pgmo.ExplainOptions{Analyze: true, KeepEffects: true}, "DELETE FROM t",
			"EXPLAIN (FORMAT JSON, ANALYZE true, VERBOSE false, BUFFERS false, SETTINGS false, WAL false, TIMING false, SUMMARY false)\n", "commit"},
		{"kept, not analyzed", pgmo.ExplainOptions{KeepEffects: true}, "DELETE FROM t",
			"EXPLAIN (FORMAT JSON, VERBOSE false, BUFFERS false, SETTINGS false, WAL false, TIMING false, SUMMARY false)\n", "rollback"},
	} {
		f := pgmotest.New(t)
		f.On("EXPLAIN", pgmotest.Rows([]any{explainDoc}))
		r, err := f.Server().DatabaseRef(f.CurrentDatabase).Explain(t.Context(), c.sql, c.opts)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var sent []string
		for _, q := range f.Queries()[1:] { // after the connect read
			sent = append(sent, q.Text)
		}
		want := []string{"begin", c.head + c.sql, c.end}
		if strings.Join(sent, "|") != strings.Join(want, "|") {
			t.Errorf("%s: sent %q\nwant %q", c.name, sent, want)
		}
		if string(r.JSON) != explainDoc || len(r.Plans) != 1 || r.Plans[0].Plan.NodeType != "Result" ||
			r.RolledBack != (c.opts.Analyze && !c.opts.KeepEffects) {
			t.Errorf("%s: result %+v", c.name, r)
		}
	}
}

// Prefix is the head Explain sends, and refuses what Explain refuses.
func TestExplainPrefix(t *testing.T) {
	head, err := pgmo.ExplainOptions{Analyze: true, Buffers: true, Timing: true, Summary: true}.Prefix(pgmo.PostgreSQL15)
	if want := "EXPLAIN (FORMAT JSON, ANALYZE true, VERBOSE false, BUFFERS true, SETTINGS false, WAL false, TIMING true, SUMMARY true)\n"; err != nil || head != want {
		t.Errorf("Prefix = %q, %v; want %q", head, err, want)
	}
	if _, err := (pgmo.ExplainOptions{GenericPlan: true}).Prefix(pgmo.PostgreSQL15); !errors.Is(err, pgmo.ErrUnsupportedVersion) {
		t.Errorf("GenericPlan on 15: %v, want ErrUnsupportedVersion", err)
	}
	if _, err := (pgmo.ExplainOptions{Timing: true}).Prefix(pgmo.PostgreSQL18); !errors.Is(err, pgmo.ErrInvalidRequest) {
		t.Errorf("Timing without Analyze: %v, want ErrInvalidRequest", err)
	}
	if head, err := (pgmo.ExplainOptions{Analyze: true, IO: true}).Prefix(pgmo.PostgreSQL19); err != nil ||
		head != "EXPLAIN (FORMAT JSON, ANALYZE true, VERBOSE false, BUFFERS false, SETTINGS false, WAL false, TIMING false, SUMMARY false, IO true)\n" {
		t.Errorf("IO on 19: %q, %v", head, err)
	}
	if head, err := (pgmo.ExplainOptions{Memory: true}).Prefix(0); err != nil || !strings.Contains(head, "MEMORY true") {
		t.Errorf("unknown version: %q, %v", head, err)
	}
}

// What cannot be sent is refused before anything is: options the server is
// too old for or that do not go together, a text that is not one
// statement, ANALYZE under WithScript, and $N on a Querier with no session.
func TestExplainRefusals(t *testing.T) {
	for _, c := range []struct {
		name    string
		version pgmo.ServerVersion
		sql     string
		opts    pgmo.ExplainOptions
		is      error
		says    string
	}{
		{"generic on 15", pgmo.PostgreSQL15, "SELECT $1", pgmo.ExplainOptions{GenericPlan: true}, pgmo.ErrUnsupportedVersion, "PostgreSQL 16"},
		{"memory on 16", pgmo.PostgreSQL16, "SELECT 1", pgmo.ExplainOptions{Memory: true}, pgmo.ErrUnsupportedVersion, "PostgreSQL 17"},
		{"serialize on 16", pgmo.PostgreSQL16, "SELECT 1", pgmo.ExplainOptions{Analyze: true, Serialize: pgmo.ExplainSerializeBinary}, pgmo.ErrUnsupportedVersion, "PostgreSQL 17"},
		{"generic with analyze", pgmo.PostgreSQL18, "SELECT 1", pgmo.ExplainOptions{GenericPlan: true, Analyze: true}, pgmo.ErrInvalidRequest, "cannot go with Analyze"},
		{"wal alone", pgmo.PostgreSQL18, "SELECT 1", pgmo.ExplainOptions{WAL: true}, pgmo.ErrInvalidRequest, "WAL needs Analyze"},
		{"timing alone", pgmo.PostgreSQL18, "SELECT 1", pgmo.ExplainOptions{Timing: true}, pgmo.ErrInvalidRequest, "Timing needs Analyze"},
		{"io on 18", pgmo.PostgreSQL18, "SELECT 1", pgmo.ExplainOptions{Analyze: true, IO: true}, pgmo.ErrUnsupportedVersion, "PostgreSQL 19"},
		{"io alone", pgmo.PostgreSQL19, "SELECT 1", pgmo.ExplainOptions{IO: true}, pgmo.ErrInvalidRequest, "IO needs Analyze"},
		{"serialize alone", pgmo.PostgreSQL18, "SELECT 1", pgmo.ExplainOptions{Serialize: pgmo.ExplainSerializeText}, pgmo.ErrInvalidRequest, "Serialize needs Analyze"},
		{"unknown serialize", pgmo.PostgreSQL18, "SELECT 1", pgmo.ExplainOptions{Analyze: true, Serialize: "xml"}, pgmo.ErrInvalidRequest, `"xml"`},
		{"two statements", pgmo.PostgreSQL18, "SELECT 1; COMMIT", pgmo.ExplainOptions{}, pgmo.ErrInvalidRequest, "more than one statement"},
		{"a literal after", pgmo.PostgreSQL18, "SELECT 1;'x'", pgmo.ExplainOptions{}, pgmo.ErrInvalidRequest, "more than one statement"},
		{"empty", pgmo.PostgreSQL18, " -- only\n/* comments */ ", pgmo.ExplainOptions{}, pgmo.ErrInvalidRequest, "no statement"},
		{"empty first", pgmo.PostgreSQL18, "; SELECT 1", pgmo.ExplainOptions{}, pgmo.ErrInvalidRequest, "empty statement"},
		{"param on the fake", pgmo.PostgreSQL18, "SELECT $1", pgmo.ExplainOptions{GenericPlan: true}, pgmo.ErrUnsupported, "unbound"},
	} {
		f := pgmotest.New(t)
		f.Version = c.version
		f.On("EXPLAIN", pgmotest.Rows([]any{explainDoc}))
		_, err := f.Server().DatabaseRef(f.CurrentDatabase).Explain(t.Context(), c.sql, c.opts)
		if !errors.Is(err, c.is) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", c.name, err)
		}
		for _, q := range f.Queries() {
			if strings.HasPrefix(q.Text, "EXPLAIN") {
				t.Errorf("%s: sent %q", c.name, q.Text)
			}
		}
	}

	// Separators inside literals, identifiers, dollar quotes and comments
	// are not statement ends.
	f := pgmotest.New(t)
	f.On("EXPLAIN", pgmotest.Rows([]any{explainDoc}))
	if _, err := f.Server().DatabaseRef(f.CurrentDatabase).Explain(t.Context(),
		`SELECT ';', E'\';', $$;$$, ";" FROM t -- ; x`+"\n/* ; y */", pgmo.ExplainOptions{}); err != nil {
		t.Errorf("quoted separators: %v", err)
	}

	// ANALYZE under WithScript is refused; the estimated plan is a read and
	// runs.
	f = pgmotest.New(t)
	f.On("EXPLAIN", pgmotest.Rows([]any{explainDoc}))
	ctx, script := pgmo.WithScript(t.Context())
	db := f.Server().DatabaseRef(f.CurrentDatabase)
	if _, err := db.Explain(ctx, "SELECT 1", pgmo.ExplainOptions{Analyze: true}); !errors.Is(err, pgmo.ErrInvalidRequest) {
		t.Errorf("analyze under WithScript: %v", err)
	}
	if _, err := db.Explain(ctx, "SELECT 1", pgmo.ExplainOptions{}); err != nil {
		t.Errorf("estimated under WithScript: %v", err)
	}
	if n := len(script.Entries()); n != 0 {
		t.Errorf("captured %d statements", n)
	}
}

// A retryable failure retries the estimated plan; the analyzed one ran, so
// it is not run again.
func TestExplainRetry(t *testing.T) {
	for _, analyze := range []bool{false, true} {
		f := pgmotest.New(t)
		failed := false
		f.On("EXPLAIN", func(q pgmotest.Query) pgmotest.Result {
			if !failed {
				failed = true
				return pgmotest.Fail(&pgconn.PgError{Code: "40001"})(q)
			}
			return pgmotest.Rows([]any{explainDoc})(q)
		})
		_, err := f.Server().DatabaseRef(f.CurrentDatabase).Explain(t.Context(), "SELECT 1", pgmo.ExplainOptions{Analyze: analyze})
		if (err == nil) == analyze {
			t.Errorf("analyze %v: %v", analyze, err)
		}
	}
}

// Every plan in the corpus parses: plans from pg15 to pg18, estimated and
// analyzed, with every option each release has. testdata/explain/pgNN_*.json
// were written by psql on the lab clusters (2026-12-02), each in a
// rolled-back transaction over temporary tables, as
// EXPLAIN (FORMAT JSON, …) of the statement the file is named for;
// pgNN_auto_explain_* are auto_explain's (TestParseExplainAutoExplain).
func TestParseExplainCorpus(t *testing.T) {
	files, err := filepath.Glob("testdata/explain/*.json")
	if err != nil || len(files) < 40 {
		t.Fatalf("corpus: %d files, %v", len(files), err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		plans, err := pgmo.ParseExplainJSON(data)
		if err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		name := filepath.Base(file)
		analyzed := strings.Contains(name, "analyze") || strings.Contains(name, "memory")
		var walk func(n *pgmo.PlanNode)
		nodes, executed := 0, 0
		walk = func(n *pgmo.PlanNode) {
			nodes++
			if n.Analyzed != analyzed || n.TotalCost < n.StartupCost || n.PlanWidth < 0 || len(n.Properties) < 5 {
				t.Errorf("%s: node %+v", name, *n)
			}
			if n.ActualLoops > 0 {
				executed++
			}
			for _, c := range n.Plans {
				if c.ParentRelationship == "" {
					t.Errorf("%s: a child of %s has no parent relationship", name, n.NodeType)
				}
				walk(c)
			}
		}
		for _, p := range plans {
			walk(p.Plan)
			if analyzed && p.Plan.ActualLoops != 1 {
				t.Errorf("%s: root ran %d times", name, p.Plan.ActualLoops)
			}
		}
		if analyzed && executed == 0 {
			t.Errorf("%s: no node ran", name)
		}
	}
}

// The typed fields read what the server wrote, on the oldest release and
// the newest (whose Actual Rows have decimals).
func TestParseExplainFields(t *testing.T) {
	read := func(name string) []*pgmo.QueryPlan {
		t.Helper()
		data, err := os.ReadFile("testdata/explain/" + name)
		if err != nil {
			t.Fatal(err)
		}
		plans, err := pgmo.ParseExplainJSON(data)
		if err != nil {
			t.Fatal(err)
		}
		return plans
	}
	for _, v := range []string{"pg15", "pg18"} {
		p := read(v + "_analyze_update_trigger.json")[0]
		if len(p.Triggers) != 1 || p.Triggers[0].Name != "t_upd" || p.Triggers[0].Relation != "t" || p.Triggers[0].Calls != 19 ||
			p.Triggers[0].Time <= 0 || p.PlanningTime <= 0 || p.ExecutionTime <= 0 {
			t.Errorf("%s update: %+v", v, *p)
		}
		root := p.Plan
		if root.NodeType != "ModifyTable" || root.RelationName != "t" || !root.Analyzed || root.ActualLoops != 1 ||
			root.ActualTotalTime <= 0 || len(root.Plans) != 1 {
			t.Errorf("%s update root: %+v", v, *root)
		}
		if op, _ := root.Properties.Get("Operation"); op != "Update" {
			t.Errorf("%s update: Operation = %v", v, op)
		}
		if scan := root.Plans[0]; scan.ActualRows != 19 || scan.IndexName != "t_pkey" || scan.ParentRelationship != "Outer" {
			t.Errorf("%s update scan: %+v", v, *scan)
		}

		p = read(v + "_analyze_fk_insert.json")[0]
		if len(p.Triggers) != 1 || p.Triggers[0].ConstraintName != "c_id_fkey" || p.Triggers[0].Calls != 2 {
			t.Errorf("%s fk: %+v", v, p.Triggers)
		}

		if plans := read(v + "_rule_two_plans.json"); len(plans) != 2 || plans[0].Plan.NodeType != "ModifyTable" || plans[0].Plan.Analyzed {
			t.Errorf("%s rule: %d plans", v, len(plans))
		}

		p = read(v + "_analyze_full.json")[0]
		if p.QueryIdentifier == 0 || p.Settings["max_parallel_workers_per_gather"] != "0" || p.Plan.Buffers == (pgmo.PlanBuffers{}) {
			t.Errorf("%s full: %+v", v, *p)
		}
		if planning, ok := p.Properties.Get("Planning"); !ok || len(planning.(pgmo.PlanProperties)) < 10 {
			t.Errorf("%s full: Planning %v", v, planning)
		}

		p = read(v + "_analyze_parallel.json")[0]
		var gather *pgmo.PlanNode
		for n := p.Plan; n != nil && gather == nil; {
			if n.NodeType == "Gather" {
				gather = n
			} else if len(n.Plans) > 0 {
				n = n.Plans[0]
			} else {
				n = nil
			}
		}
		if gather == nil || gather.WorkersPlanned != 2 || gather.WorkersLaunched < 1 {
			t.Fatalf("%s parallel: %+v", v, gather)
		}
		// Gather → Partial Aggregate → Parallel Seq Scan.
		if scan := gather.Plans[0].Plans[0]; scan.RelationName != "p" || scan.Schema != "pgmo_explain_corpus" || !scan.ParallelAware {
			t.Errorf("%s parallel scan: %+v", v, *scan)
		}

		p = read(v + "_analyze_no_timing.json")[0]
		if !p.Plan.Analyzed || p.Plan.ActualTotalTime != 0 || p.Plan.ActualRows != 3 || p.PlanningTime != 0 {
			t.Errorf("%s no timing: %+v", v, *p.Plan)
		}

		p = read(v + "_analyze_subplans.json")[0]
		subplans := 0
		var walk func(n *pgmo.PlanNode)
		walk = func(n *pgmo.PlanNode) {
			if n.SubplanName != "" {
				subplans++
			}
			for _, c := range n.Plans {
				walk(c)
			}
		}
		walk(p.Plan)
		if subplans < 2 {
			t.Errorf("%s subplans: %d named", v, subplans)
		}
	}

	p := read("pg18_memory_serialize.json")[0]
	if s, ok := p.Properties.Get("Serialization"); !ok || len(s.(pgmo.PlanProperties)) == 0 {
		t.Errorf("serialization: %v", s)
	}
	if p := read("pg16_generic_plan.json")[0]; p.Plan.Analyzed || !strings.Contains(string(mustJSON(t, p.Plan.Properties)), "$1") {
		t.Errorf("generic plan: %+v", *p.Plan)
	}
}

// mustJSON renders properties for a substring check.
func mustJSON(t *testing.T, p pgmo.PlanProperties) []byte {
	t.Helper()
	var b strings.Builder
	for _, kv := range p {
		b.WriteString(kv.Key)
		b.WriteString("=")
		if s, ok := kv.Value.(string); ok {
			b.WriteString(s)
		}
		b.WriteString(";")
	}
	return []byte(b.String())
}

// A utility statement's entry is its name, with no plan: one a rule adds
// (pg15 and pg18 write it first for an UPDATE), or all there is.
func TestParseExplainUtility(t *testing.T) {
	plans, err := pgmo.ParseExplainJSON([]byte(`["Notify", {"Plan": {"Node Type": "Result"}}]`))
	if err != nil || len(plans) != 2 || plans[0].Utility != "Notify" || plans[0].Plan != nil ||
		plans[1].Utility != "" || plans[1].Plan == nil {
		t.Errorf("a rule's NOTIFY: %v %v", plans, err)
	}
	plans, err = pgmo.ParseExplainJSON([]byte(`["CREATE TABLE AS"]`))
	if err != nil || len(plans) != 1 || plans[0].Utility != "CREATE TABLE AS" || plans[0].Plan != nil {
		t.Errorf("a utility alone: %v %v", plans, err)
	}
}

// An analyzed MERGE into a partitioned table: the server writes the node's
// counts inside its "Target Tables" array (pg15 to pg18), which is not JSON.
// They are read as the node's own, and the nodes below and after are kept.
func TestParseExplainMergeTargets(t *testing.T) {
	doc := `[{"Plan": {"Node Type": "ModifyTable", "Operation": "Merge", "Alias": "a \"[],: ",
		"Target Tables": [{"Relation Name": "p1", "Alias": "p_1"}, {"Relation Name": "p2", "Alias": "p_2"},
			"Tuples Inserted": 0, "Tuples Updated": 1, "Tuples Deleted": 2, "Tuples Skipped": 0],
		"Plans": [{"Node Type": "Seq Scan", "Output": ["a", "b"]}]}, "Execution Time": 1.5}]`
	plans, err := pgmo.ParseExplainJSON([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	n := plans[0].Plan
	targets, _ := n.Properties.Get("Target Tables")
	if list, _ := targets.([]any); len(list) != 2 {
		t.Errorf("target tables %v", targets)
	}
	if got, _ := n.Properties.Get("Tuples Deleted"); fmt.Sprint(got) != "2" {
		t.Errorf("tuples deleted %v", got)
	}
	if len(n.Plans) != 1 || n.Plans[0].NodeType != "Seq Scan" || plans[0].ExecutionTime != 1500*time.Microsecond {
		t.Errorf("the rest of the plan: %+v", plans[0])
	}
	if fixed := pgmo.RepairExplainJSON([]byte(doc)); !json.Valid(fixed) || len(fixed) != len(doc) {
		t.Errorf("repaired: %s", fixed)
	}
	// Nothing else is made up for: a member in another array stays an error.
	other := strings.Replace(doc, "Target Tables", "Other Tables", 1)
	for _, bad := range []string{other, doc + "]", doc[:len(doc)-1]} {
		if _, err := pgmo.ParseExplainJSON([]byte(bad)); !errors.Is(err, pgmo.ErrInvalidRequest) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

// What is not EXPLAIN's JSON is refused, never half-parsed.
func TestParseExplainMalformed(t *testing.T) {
	for _, doc := range []string{
		``, `{}`, `[1]`, `[""]`, `"Notify"`, `[{}]`, `[{"Plan": []}]`, `[{"Plan": {}}]`,
		`[{"Plan": {"Node Type": "Result", "Plans": {}}}]`,
		`[{"Plan": {"Node Type": "Result", "Plans": [1]}}]`,
		`[{"Plan": {"Node Type": "Result", "Plans": [{}]}}]`,
		`[{"Plan": {"Node Type": "Result"}}] x`, `[{"Plan": {"Node Type": "Result"}`,
	} {
		if _, err := pgmo.ParseExplainJSON([]byte(doc)); !errors.Is(err, pgmo.ErrInvalidRequest) {
			t.Errorf("%q: %v", doc, err)
		}
	}
	plans, err := pgmo.ParseExplainJSON([]byte(`[]`))
	if err != nil || len(plans) != 0 {
		t.Errorf("no plans: %v, %v", plans, err)
	}
	plans, err = pgmo.ParseExplainJSON([]byte(`[{"Plan": {"Node Type": "Result", "Actual Startup Time": 1.5, "Actual Loops": 1, "Plan Width": 4.0}}]`))
	if err != nil || plans[0].Plan.ActualStartupTime != 1500*time.Microsecond || plans[0].Plan.PlanWidth != 4 {
		t.Errorf("numbers: %+v, %v", plans, err)
	}
}

// auto_explain logs one plan alone, not in an array, with the statement's
// text (captured with log_format = json, log_analyze and log_buffers on the
// lab, 2026-12-11).
func TestParseExplainAutoExplain(t *testing.T) {
	for _, v := range []string{"pg15", "pg18"} {
		data, err := os.ReadFile("testdata/explain/" + v + "_auto_explain_analyze.json")
		if err != nil {
			t.Fatal(err)
		}
		plans, err := pgmo.ParseExplainJSON(data)
		if err != nil || len(plans) != 1 {
			t.Fatalf("%s: %d plans, %v", v, len(plans), err)
		}
		p := plans[0]
		if !strings.HasPrefix(p.QueryText, "SELECT count(*) FROM pg_catalog.pg_class c") || p.Plan.NodeType != "Aggregate" ||
			!p.Plan.Analyzed || p.Plan.Buffers.SharedHit == 0 {
			t.Errorf("%s: %q %+v", v, p.QueryText, *p.Plan)
		}
		if _, ok := p.Properties.Get("Query Text"); !ok {
			t.Errorf("%s: Query Text not kept in Properties", v)
		}
	}
	plans, err := pgmo.ParseExplainJSON([]byte(`{"Plan": {"Node Type": "Result"}}`))
	if err != nil || len(plans) != 1 || plans[0].QueryText != "" {
		t.Errorf("an EXPLAIN entry alone: %v, %v", plans, err)
	}
}
