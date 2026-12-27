package pgmo

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripter — DML templates (SELECT / INSERT / UPDATE / DELETE / CALL)
// ============================================================
//
// These mirror SSMS's "SELECT To", "INSERT To" and friends (gosmo's
// scripter_dml.go): a statement skeleton for the object, with a
// <name, type,> placeholder wherever the operator has to supply something.
// The placeholders are deliberately not valid SQL — PostgreSQL stops at the
// "<" (42601) — so a template run as-is fails rather than writing whatever
// default was guessed for it.
//
// A template states no verb: the Scripter's Verb is not consulted, and its
// SchemaQualify alone applies (the object's name, qualified or bare).

// dmlRelationQuery resolves a relation a template is written for: its OID
// and relkind, among the kinds that have columns to select.
const dmlRelationQuery = `SELECT c.oid, c.relkind::pg_catalog.text
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = $1::pg_catalog.text AND c.relname = $2::pg_catalog.text
	AND c.relkind IN ('r', 'p', 'v', 'm', 'f')`

// dmlRelation reads the columns of the table, view, materialized view or
// foreign table schema.name, refusing a materialized view when writable
// asks for a relation a row can be written to.
func (sc *Scripter) dmlRelation(ctx context.Context, op, schema, name string, writable bool) ([]*Column, error) {
	if schema == "" || name == "" {
		return nil, invalidf("pgmo: %s: schema and name are required", op)
	}
	q, err := sc.db.server.onDatabase(ctx, sc.db.Name)
	if err != nil {
		return nil, err
	}
	var oid OID
	var kind string
	err = queryRowScan(ctx, q, dmlRelationQuery, []any{schema, name}, &oid, &kind)
	if err != nil {
		return nil, rowErr(err, notFoundf("pgmo: %s: no table, view, materialized view or foreign table %s",
			op, pgsql.QualifiedName(schema, name)), op)
	}
	if writable && RelationKind(kind) == RelationMaterializedView {
		return nil, invalidf("pgmo: %s: %s is a materialized view, whose rows only REFRESH writes",
			op, pgsql.QualifiedName(schema, name))
	}
	return scanRows(ctx, q, op, scanColumn, columnsQuery, oid)
}

// ScriptSelect writes a SELECT of every column of the table, view,
// materialized view or foreign table schema.name.
func (sc *Scripter) ScriptSelect(ctx context.Context, schema, name string) (string, error) {
	cols, err := sc.dmlRelation(ctx, "script select "+pgsql.QualifiedName(schema, name), schema, name, false)
	if err != nil {
		return "", err
	}
	return buildSelectScript(sc.opts.name(schema, name), cols), nil
}

// ScriptInsert writes an INSERT template for the table, view or foreign
// table schema.name: every column a value may be given for. A materialized
// view is refused (ErrInvalidRequest).
func (sc *Scripter) ScriptInsert(ctx context.Context, schema, name string) (string, error) {
	cols, err := sc.dmlRelation(ctx, "script insert "+pgsql.QualifiedName(schema, name), schema, name, true)
	if err != nil {
		return "", err
	}
	return buildInsertScript(sc.opts.name(schema, name), cols), nil
}

// ScriptUpdate writes an UPDATE template for the table, view or foreign
// table schema.name: every column a value may be given for, and a WHERE
// placeholder. A materialized view is refused (ErrInvalidRequest).
func (sc *Scripter) ScriptUpdate(ctx context.Context, schema, name string) (string, error) {
	cols, err := sc.dmlRelation(ctx, "script update "+pgsql.QualifiedName(schema, name), schema, name, true)
	if err != nil {
		return "", err
	}
	return buildUpdateScript(sc.opts.name(schema, name), cols), nil
}

// ScriptDelete writes a DELETE template for the table, view or foreign
// table schema.name, with a WHERE placeholder. A materialized view is
// refused (ErrInvalidRequest).
func (sc *Scripter) ScriptDelete(ctx context.Context, schema, name string) (string, error) {
	if _, err := sc.dmlRelation(ctx, "script delete "+pgsql.QualifiedName(schema, name), schema, name, true); err != nil {
		return "", err
	}
	return "DELETE FROM " + sc.opts.name(schema, name) + "\nWHERE  <Search Conditions,,>;\n", nil
}

// ScriptFunctionCall writes a call template for the function schema.name
// taking the input argument types args (nil when the name is not
// overloaded): SELECT f(…) of a function returning one value, SELECT * FROM
// f(…) of one returning rows or OUT arguments — with a column definition
// list placeholder for a bare record, which the call has to describe — and
// an OVER placeholder for a window function. A trigger or event trigger
// function, which only its triggers call, is refused (ErrInvalidRequest).
func (sc *Scripter) ScriptFunctionCall(ctx context.Context, schema, name string, args []OID) (string, error) {
	op := "script function call " + pgsql.QualifiedName(schema, name)
	f, err := sc.db.FunctionByName(ctx, schema, name, args)
	if err != nil {
		return "", err
	}
	switch f.ReturnType {
	case "trigger":
		return "", invalidf("pgmo: %s: a trigger function is called by its triggers alone", op)
	case "event_trigger":
		return "", invalidf("pgmo: %s: an event trigger function is called by its triggers alone", op)
	}
	return buildFunctionCallScript(sc.opts.name(schema, name), f), nil
}

// ScriptExecute writes SSMS's EXECUTE template for the procedure
// schema.name taking the input argument types args (nil when the name is
// not overloaded): a CALL with a placeholder per input and NULL for each
// OUT argument, which CALL takes and returns as a column of its result row.
func (sc *Scripter) ScriptExecute(ctx context.Context, schema, name string, args []OID) (string, error) {
	p, err := sc.db.ProcedureByName(ctx, schema, name, args)
	if err != nil {
		return "", err
	}
	return "CALL " + sc.opts.name(schema, name) + "(" + strings.Join(callArguments(p.Arguments, true), ", ") + ");\n", nil
}

// writable drops the columns a row cannot be given a value for, since a
// template naming one is a statement that always fails: a generated column
// (428C9) and a GENERATED ALWAYS identity, which refuses a value without
// OVERRIDING SYSTEM VALUE on INSERT and anything but DEFAULT on UPDATE. A
// BY DEFAULT identity takes one, so stays, as a serial column does.
func writable(cols []*Column) []*Column {
	out := make([]*Column, 0, len(cols))
	for _, c := range cols {
		if c.Generated != GeneratedNone || c.Identity == IdentityAlways {
			continue
		}
		out = append(out, c)
	}
	return out
}

// columnPlaceholder is the <name, type,> token for a value the operator
// has to supply.
func columnPlaceholder(c *Column) string {
	return "<" + c.Name + ", " + c.Type + ",>"
}

func buildSelectScript(rel string, cols []*Column) string {
	if len(cols) == 0 {
		return "SELECT *\nFROM   " + rel + ";\n"
	}
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = pgsql.QuoteIdent(c.Name)
	}
	return "SELECT " + strings.Join(names, "\n     , ") + "\nFROM   " + rel + ";\n"
}

func buildInsertScript(rel string, cols []*Column) string {
	w := writable(cols)
	if len(w) == 0 {
		return "INSERT INTO " + rel + "\nDEFAULT VALUES;\n"
	}
	names := make([]string, len(w))
	values := make([]string, len(w))
	for i, c := range w {
		names[i] = pgsql.QuoteIdent(c.Name)
		values[i] = columnPlaceholder(c)
	}
	return "INSERT INTO " + rel + "\n           (" + strings.Join(names, "\n          , ") +
		")\nVALUES     (" + strings.Join(values, "\n          , ") + ");\n"
}

func buildUpdateScript(rel string, cols []*Column) string {
	w := writable(cols)
	if len(w) == 0 {
		return "-- " + pgsql.CommentSafe(rel) + " has no updatable columns.\n"
	}
	sets := make([]string, len(w))
	for i, c := range w {
		sets[i] = pgsql.QuoteIdent(c.Name) + " = " + columnPlaceholder(c)
	}
	return "UPDATE " + rel + "\nSET    " + strings.Join(sets, "\n     , ") + "\nWHERE  <Search Conditions,,>;\n"
}

// callArguments are a call's arguments in declaration order: a placeholder
// per input — VARIADIC before the array a variadic one takes whole, $n for
// an unnamed one, n its place among the inputs — and, when withOut, NULL for
// each OUT argument (a procedure's CALL; a function's call names its inputs
// alone).
func callArguments(params []RoutineArgument, withOut bool) []string {
	var out []string
	in := 0
	for _, p := range params {
		switch {
		case p.Mode.IsInput():
			in++
			name := p.Name
			if name == "" {
				name = "$" + strconv.Itoa(in)
			}
			ph := "<" + name + ", " + p.Type + ",>"
			if p.Mode == ArgumentVariadic {
				ph = "VARIADIC " + ph
			}
			out = append(out, ph)
		case withOut && p.Mode == ArgumentOut:
			out = append(out, "NULL")
		}
	}
	return out
}

// buildFunctionCallScript writes f's call as fn(…). A function returning
// rows, or a record through OUT arguments, is selected from, which yields
// its columns; one returning a bare record also needs the column definition
// list the call has to supply.
func buildFunctionCallScript(fn string, f *Function) string {
	call := fn + "(" + strings.Join(callArguments(f.Arguments, false), ", ") + ")"
	if f.Kind == RoutineWindow {
		return "SELECT " + call + " OVER (<Window Definition,,>)\nFROM   <Table Name,,>;\n"
	}
	outs := false // a record of INOUT arguments alone has its columns from them too
	for _, a := range f.Arguments {
		if !a.Mode.IsInput() || a.Mode == ArgumentInOut && f.ReturnType == "record" {
			outs = true
			break
		}
	}
	switch {
	case f.ReturnType == "record" && !outs:
		return fmt.Sprintf("SELECT *\nFROM   %s AS %s(<Column Definitions,,>);\n", call, pgsql.QuoteIdent(f.Name))
	case f.ReturnsSet || outs:
		return "SELECT *\nFROM   " + call + ";\n"
	}
	return "SELECT " + call + ";\n"
}
