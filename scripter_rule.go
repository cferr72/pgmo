package pgmo

import (
	"context"
	"strconv"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripting rules and extended statistics objects
// ============================================================
//
// Both are the server's text (P5.2): pg_get_ruledef and
// pg_get_statisticsobjdef render the whole CREATE statement. A table's
// script restates them with it (scripter_relation.go); ScriptRule and
// ScriptStatisticsObject script one alone.

// ------------------------------------------------------------
// Rules
// ------------------------------------------------------------

// ruleStatements are the rule's CREATE RULE — the server's definition
// without its semicolon, OR REPLACE when orReplace — and the ENABLE or
// DISABLE restating a state other than the default. rel is its relation's
// name as the script writes it; the definition names the relation
// qualified whatever the search_path (pg_get_ruledef always does).
func ruleStatements(r *Rule, rel string, orReplace bool) []string {
	def := strings.TrimSuffix(strings.TrimSpace(r.Definition), ";")
	if orReplace {
		if rest, ok := strings.CutPrefix(def, "CREATE RULE "); ok {
			def = "CREATE OR REPLACE RULE " + rest
		}
	}
	stmts := []string{def}
	rname := pgsql.QuoteIdent(r.Name)
	switch r.Enabled {
	case TriggerDisabled:
		stmts = append(stmts, "ALTER TABLE "+rel+" DISABLE RULE "+rname)
	case TriggerEnabledReplica:
		stmts = append(stmts, "ALTER TABLE "+rel+" ENABLE REPLICA RULE "+rname)
	case TriggerEnabledAlways:
		stmts = append(stmts, "ALTER TABLE "+rel+" ENABLE ALWAYS RULE "+rname)
	}
	return stmts
}

// ScriptRule scripts the rewrite rule name on the table or view
// schema.table: the server's CREATE RULE (OR REPLACE under ScriptAlter),
// its enabled state and its comment. A view's query, its _RETURN rule, is
// the view's script: ErrNotFound here.
func (sc *Scripter) ScriptRule(ctx context.Context, schema, table, name string) (string, error) {
	op := "script rule " + pgsql.QuoteIdent(name) + " on " + pgsql.QualifiedName(schema, table)
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*Rule, error) {
		return sc.db.RuleByName(ctx, schema, table, name)
	}, func(r *Rule) (string, error) {
		o := sc.opts
		rel := o.name(r.Schema, r.Table)
		rname := pgsql.QuoteIdent(r.Name)
		if s, ok := o.member("rule "+rname+" on "+rel, r.Origin); ok {
			return s, nil
		}
		return o.script(op, o.dropOn("RULE", rname, rel), func(s *scriptText) error {
			s.add(ruleStatements(r, rel, o.Verb == ScriptAlter)...)
			s.add(o.comment("RULE "+rname+" ON "+rel, r.Comment))
			return nil
		})
	})
}

// ------------------------------------------------------------
// Extended statistics objects
// ------------------------------------------------------------

// statisticsStatements are the statistics object's CREATE STATISTICS — the
// server's definition, its name as o writes it, with IF NOT EXISTS when o
// asks — and SET STATISTICS for a target other than the default.
// pg_get_statisticsobjdef always writes the name qualified; a definition
// not starting so is left as the server gave it.
func (o ScriptOptions) statisticsStatements(s *StatisticsObject, path string) []string {
	name := o.nameIn(path, s.Schema, s.Name)
	def := s.Definition
	if rest, ok := strings.CutPrefix(def, "CREATE STATISTICS "+pgsql.QualifiedName(s.Schema, s.Name)+" "); ok {
		def = "CREATE STATISTICS" + o.ifNotExists() + " " + name + " " + rest
	}
	stmts := []string{def}
	if s.StatisticsTarget >= 0 {
		stmts = append(stmts, "ALTER STATISTICS "+name+" SET STATISTICS "+strconv.Itoa(s.StatisticsTarget))
	}
	return stmts
}

// relationStatistics are the CREATE statements of a relation's statistics
// objects, an extension's members left out: CREATE EXTENSION makes them.
func (o ScriptOptions) relationStatistics(stats []*StatisticsObject, path string) []string {
	var stmts []string
	for _, s := range stats {
		if !s.IsExtensionMember() {
			stmts = append(stmts, o.statisticsStatements(s, path)...)
		}
	}
	return stmts
}

// relationStatisticsTail are the owner and comment of a relation's
// statistics objects, but an extension's members.
func (o ScriptOptions) relationStatisticsTail(stats []*StatisticsObject, path string) []string {
	var stmts []string
	for _, s := range stats {
		if !s.IsExtensionMember() {
			name := o.nameIn(path, s.Schema, s.Name)
			stmts = append(stmts, o.owner("STATISTICS", name, s.Owner), o.comment("STATISTICS "+name, s.Comment))
		}
	}
	return stmts
}

// ScriptStatisticsObject scripts the extended statistics object
// schema.name: the server's CREATE STATISTICS, its statistics target,
// owner and comment. ScriptAlter falls back to CREATE: PostgreSQL has no
// CREATE OR REPLACE STATISTICS.
func (sc *Scripter) ScriptStatisticsObject(ctx context.Context, schema, name string) (string, error) {
	op := "script statistics object " + pgsql.QualifiedName(schema, name)
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*StatisticsObject, error) {
		return sc.db.StatisticsObjectByName(ctx, schema, name)
	}, func(st *StatisticsObject) (string, error) {
		o := sc.opts
		sname := o.name(st.Schema, st.Name)
		if s, ok := o.member("statistics object "+sname, st.Origin); ok {
			return s, nil
		}
		return o.script(op, o.drop("STATISTICS", sname), func(s *scriptText) error {
			s.add(o.statisticsStatements(st, st.Schema)...)
			s.add(o.relationStatisticsTail([]*StatisticsObject{st}, st.Schema)...)
			return nil
		})
	})
}
