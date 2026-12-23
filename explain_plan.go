package pgmo

// explain_plan.go parses EXPLAIN (FORMAT JSON) — what Database.Explain
// returns, or a plan saved from psql or auto_explain — into a tree of nodes.
// P6.5.
//
// The JSON keys are the text format's labels and change across releases:
// 18 reports "Actual Rows" with two decimals and adds "Disabled", "WAL
// Buffers Full" and "Index Searches"; 17 adds "Serialization" and planning
// "Memory Used"; a node type adds keys of its own in any release. So a node
// carries the keys every reader needs as typed fields, and every key it was
// given, in document order, as Properties: what pgmo does not know yet is
// still there to show.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"time"
)

// ExplainResult is one EXPLAIN: the document the server returned, and its
// plans parsed.
type ExplainResult struct {
	// JSON is the document as the server sent it, for saving or for a
	// reader of its own.
	JSON []byte

	// Plans holds one plan per statement the text became: one, unless a
	// rule rewrote the statement into several (none for a DO INSTEAD
	// NOTHING rule).
	Plans []*QueryPlan

	// RolledBack reports the statement ran (Analyze) and its effects were
	// rolled back: false without Analyze, where nothing ran, and with
	// KeepEffects.
	RolledBack bool
}

// QueryPlan is one statement's plan: the node tree and what EXPLAIN reports
// about the statement as a whole.
type QueryPlan struct {
	// Plan is the root node; nil for a utility statement (Utility).
	Plan *PlanNode

	// Utility names a utility statement, which has no plan: the server
	// writes its entry as a bare string, "Notify" for a NOTIFY a rule adds.
	// "" for a statement with a plan.
	Utility string

	// QueryText is "Query Text": the statement, as auto_explain logs it;
	// "" from EXPLAIN, which does not repeat it.
	QueryText string

	// PlanningTime is "Planning Time" (Summary), ExecutionTime "Execution
	// Time" (Analyze with Summary); zero when not reported.
	PlanningTime, ExecutionTime time.Duration

	// QueryIdentifier is the statement's query id (Verbose, with
	// compute_query_id on), as pg_stat_statements.queryid; zero when not
	// reported.
	QueryIdentifier int64

	// Settings are the planner settings that differ from their defaults
	// (the Settings option), name to value.
	Settings map[string]string

	// Triggers are the triggers the statement fired (Analyze).
	Triggers []PlanTrigger

	// Properties are every key of the statement's entry but "Plan", in
	// document order: the ones above, and "Planning" (buffers and memory),
	// "JIT", "Serialization" and whatever else the release reports.
	Properties PlanProperties
}

// PlanTrigger is one trigger's share of an analyzed statement.
type PlanTrigger struct {
	// Name is the trigger's; ConstraintName the constraint's, for a
	// constraint trigger (a foreign key's); Relation the table's, when the
	// server reports it (Verbose, or triggers on several tables).
	Name, ConstraintName, Relation string

	// Time is the time spent in it over every call (zero without Timing),
	// Calls how many times it fired.
	Time  time.Duration
	Calls int64
}

// PlanNode is one plan node. The typed fields are the ones most readers
// need; Properties holds every key the node had.
type PlanNode struct {
	// NodeType is the operation: "Seq Scan", "Hash Join", "Sort", ….
	NodeType string

	// ParentRelationship is how the node feeds its parent: "Outer",
	// "Inner", "Member", "Subquery", "InitPlan" or "SubPlan"; "" for the
	// root. SubplanName names an InitPlan or SubPlan ("InitPlan 1").
	ParentRelationship, SubplanName string

	// RelationName, Schema (Verbose) and Alias name the scanned relation,
	// IndexName the index; "" for a node that scans neither.
	RelationName, Schema, Alias, IndexName string

	// JoinType is a join's ("Inner", "Left", "Semi", …); Strategy an
	// aggregate's or set operation's ("Plain", "Sorted", "Hashed", "Mixed").
	JoinType, Strategy string

	// ParallelAware reports a node working with the other workers on one
	// shared scan.
	ParallelAware bool

	// StartupCost and TotalCost are the planner's estimate, in its cost
	// units; PlanRows the rows it expects per loop, PlanWidth their average
	// width in bytes.
	StartupCost, TotalCost, PlanRows float64
	PlanWidth                        int64

	// Analyzed reports the actual figures below were measured (Analyze).
	// A node that never ran has them, with ActualLoops 0.
	Analyzed bool

	// ActualStartupTime and ActualTotalTime are per loop, averaged (zero
	// without Timing); ActualRows the rows per loop, averaged — fractional
	// from 18, rounded to a whole number before; ActualLoops how many times
	// the node ran.
	ActualStartupTime, ActualTotalTime time.Duration
	ActualRows                         float64
	ActualLoops                        int64

	// WorkersPlanned and WorkersLaunched are a Gather's or Gather Merge's.
	WorkersPlanned, WorkersLaunched int64

	// Buffers is the node's buffer use (Buffers), its children's included.
	Buffers PlanBuffers

	// Plans are the node's children, in the order the server listed them.
	Plans []*PlanNode

	// Properties are every key of the node but "Plans", in document order.
	Properties PlanProperties
}

// PlanBuffers is buffer use, in blocks: shared buffers (tables and indexes),
// local (temporary tables) and temporary files (sorts and hashes that
// spilled).
type PlanBuffers struct {
	SharedHit, SharedRead, SharedDirtied, SharedWritten int64
	LocalHit, LocalRead, LocalDirtied, LocalWritten     int64
	TempRead, TempWritten                               int64
}

// PlanProperty is one key of a plan's JSON and its value, as decoded:
// a string, a json.Number (its text as the server wrote it, "0.00"), a
// bool, nil, a []any of these, or a PlanProperties for an object, whose
// keys keep their order.
type PlanProperty struct {
	Key   string
	Value any
}

// PlanProperties are a JSON object's keys in document order.
type PlanProperties []PlanProperty

// Get is key's value, and whether the object has it.
func (p PlanProperties) Get(key string) (any, bool) {
	for _, kv := range p {
		if kv.Key == key {
			return kv.Value, true
		}
	}
	return nil, false
}

// ParseExplainJSON parses the output of EXPLAIN (FORMAT JSON): an array of
// one entry per statement, each an object with its "Plan" or a utility
// statement's name — or one such object alone, as auto_explain logs a plan
// (log_format = json), with its "Query Text". Text that is neither is
// refused with ErrInvalidRequest.
func ParseExplainJSON(data []byte) ([]*QueryPlan, error) {
	plans, err := parseExplain(data)
	if err != nil {
		return nil, invalidf("pgmo: parse EXPLAIN JSON: %w", err)
	}
	return plans, nil
}

// parseExplain is ParseExplainJSON's work; its error carries no prefix.
func parseExplain(data []byte) ([]*QueryPlan, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeOrdered(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, newMalformedPlan("text after the document")
	}
	entries, ok := v.([]any)
	if entry, one := v.(PlanProperties); one {
		entries, ok = []any{entry}, true // auto_explain's
	}
	if !ok {
		return nil, newMalformedPlan("the document is neither an array nor a plan")
	}
	plans := make([]*QueryPlan, 0, len(entries))
	for i, e := range entries {
		if name, ok := e.(string); ok && name != "" {
			plans = append(plans, &QueryPlan{Utility: name})
			continue
		}
		props, ok := e.(PlanProperties)
		if !ok {
			return nil, newMalformedPlan("entry %d is not an object", i)
		}
		p, err := queryPlan(props)
		if err != nil {
			return nil, newMalformedPlan("entry %d: %v", i, err)
		}
		plans = append(plans, p)
	}
	return plans, nil
}

// queryPlan builds one statement's entry.
func queryPlan(props PlanProperties) (*QueryPlan, error) {
	root, ok := props.Get("Plan")
	if !ok {
		return nil, newMalformedPlan(`no "Plan"`)
	}
	rootProps, ok := root.(PlanProperties)
	if !ok {
		return nil, newMalformedPlan(`"Plan" is not an object`)
	}
	p := &QueryPlan{}
	var err error
	if p.Plan, err = planNode(rootProps); err != nil {
		return nil, err
	}
	for _, kv := range props {
		if kv.Key == "Plan" {
			continue
		}
		p.Properties = append(p.Properties, kv)
		switch kv.Key {
		case "Planning Time":
			p.PlanningTime = planMillis(kv.Value)
		case "Execution Time":
			p.ExecutionTime = planMillis(kv.Value)
		case "Query Identifier":
			p.QueryIdentifier = planInt(kv.Value)
		case "Query Text":
			p.QueryText = planText(kv.Value)
		case "Settings":
			if s, ok := kv.Value.(PlanProperties); ok {
				p.Settings = make(map[string]string, len(s))
				for _, set := range s {
					p.Settings[set.Key] = planText(set.Value)
				}
			}
		case "Triggers":
			list, _ := kv.Value.([]any)
			for _, t := range list {
				tp, _ := t.(PlanProperties)
				p.Triggers = append(p.Triggers, PlanTrigger{
					Name:           planText(planGet(tp, "Trigger Name")),
					ConstraintName: planText(planGet(tp, "Constraint Name")),
					Relation:       planText(planGet(tp, "Relation")),
					Time:           planMillis(planGet(tp, "Time")),
					Calls:          planInt(planGet(tp, "Calls")),
				})
			}
		}
	}
	return p, nil
}

// planNode builds a node and, recursively, its children.
func planNode(props PlanProperties) (*PlanNode, error) {
	n := &PlanNode{}
	for _, kv := range props {
		if kv.Key == "Plans" {
			children, ok := kv.Value.([]any)
			if !ok {
				return nil, newMalformedPlan(`"Plans" is not an array`)
			}
			for _, c := range children {
				cp, ok := c.(PlanProperties)
				if !ok {
					return nil, newMalformedPlan(`a "Plans" element is not an object`)
				}
				child, err := planNode(cp)
				if err != nil {
					return nil, err
				}
				n.Plans = append(n.Plans, child)
			}
			continue
		}
		n.Properties = append(n.Properties, kv)
		v := kv.Value
		switch kv.Key {
		case "Node Type":
			n.NodeType = planText(v)
		case "Parent Relationship":
			n.ParentRelationship = planText(v)
		case "Subplan Name":
			n.SubplanName = planText(v)
		case "Relation Name":
			n.RelationName = planText(v)
		case "Schema":
			n.Schema = planText(v)
		case "Alias":
			n.Alias = planText(v)
		case "Index Name":
			n.IndexName = planText(v)
		case "Join Type":
			n.JoinType = planText(v)
		case "Strategy":
			n.Strategy = planText(v)
		case "Parallel Aware":
			n.ParallelAware, _ = v.(bool)
		case "Startup Cost":
			n.StartupCost = planNumber(v)
		case "Total Cost":
			n.TotalCost = planNumber(v)
		case "Plan Rows":
			n.PlanRows = planNumber(v)
		case "Plan Width":
			n.PlanWidth = planInt(v)
		case "Actual Startup Time":
			n.ActualStartupTime = planMillis(v)
		case "Actual Total Time":
			n.ActualTotalTime = planMillis(v)
		case "Actual Rows":
			n.ActualRows = planNumber(v)
		case "Actual Loops":
			n.Analyzed, n.ActualLoops = true, planInt(v)
		case "Workers Planned":
			n.WorkersPlanned = planInt(v)
		case "Workers Launched":
			n.WorkersLaunched = planInt(v)
		case "Shared Hit Blocks":
			n.Buffers.SharedHit = planInt(v)
		case "Shared Read Blocks":
			n.Buffers.SharedRead = planInt(v)
		case "Shared Dirtied Blocks":
			n.Buffers.SharedDirtied = planInt(v)
		case "Shared Written Blocks":
			n.Buffers.SharedWritten = planInt(v)
		case "Local Hit Blocks":
			n.Buffers.LocalHit = planInt(v)
		case "Local Read Blocks":
			n.Buffers.LocalRead = planInt(v)
		case "Local Dirtied Blocks":
			n.Buffers.LocalDirtied = planInt(v)
		case "Local Written Blocks":
			n.Buffers.LocalWritten = planInt(v)
		case "Temp Read Blocks":
			n.Buffers.TempRead = planInt(v)
		case "Temp Written Blocks":
			n.Buffers.TempWritten = planInt(v)
		}
	}
	if n.NodeType == "" {
		return nil, newMalformedPlan(`a node has no "Node Type"`)
	}
	return n, nil
}

// decodeOrdered decodes the next JSON value, keeping each object's keys in
// order (PlanProperties), numbers as json.Number.
func decodeOrdered(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			props := PlanProperties{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string) // the decoder yields only string keys
				v, err := decodeOrdered(dec)
				if err != nil {
					return nil, err
				}
				props = append(props, PlanProperty{Key: key, Value: v})
			}
			_, err := dec.Token() // '}'
			return props, err
		case '[':
			list := []any{}
			for dec.More() {
				v, err := decodeOrdered(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token() // ']'
			return list, err
		}
		return nil, newMalformedPlan("unexpected %v", t)
	}
	return tok, nil // string, json.Number, bool or nil
}

// malformedPlan is the error of a document that is not EXPLAIN's JSON. It
// describes the document, not an argument — Explain reports it about the
// server's output, ParseExplainJSON wraps it as ErrInvalidRequest — so it is
// no refusal of its own.
type malformedPlan string

func (e malformedPlan) Error() string { return string(e) }

// newMalformedPlan formats a malformedPlan.
func newMalformedPlan(format string, args ...any) error {
	return malformedPlan(fmt.Sprintf(format, args...))
}

// planGet is a property's value, nil when absent.
func planGet(p PlanProperties, key string) any {
	v, _ := p.Get(key)
	return v
}

// planText is v as a string: a string's own text, a number's; "" otherwise.
func planText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	}
	return ""
}

// planNumber is v as a float64; 0 when it is not a number.
func planNumber(v any) float64 {
	n, _ := v.(json.Number)
	f, _ := n.Float64()
	return f
}

// planInt is v as an int64, rounding a number written with decimals; 0
// when it is not a number.
func planInt(v any) int64 {
	n, _ := v.(json.Number)
	if i, err := n.Int64(); err == nil {
		return i
	}
	f, _ := n.Float64()
	return int64(math.Round(f))
}

// planMillis is v, a number of milliseconds as EXPLAIN reports time, as a
// Duration rounded to the nanosecond.
func planMillis(v any) time.Duration {
	return time.Duration(math.Round(planNumber(v) * float64(time.Millisecond)))
}
