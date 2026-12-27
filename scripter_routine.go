package pgmo

import (
	"context"
	"strconv"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripting routines: functions, procedures, aggregates
// ============================================================
//
// A function's and a procedure's CREATE is the server's own
// (pg_get_functiondef, Body.Definition), which always reads CREATE OR
// REPLACE: the script keeps it under ScriptAlter and writes a plain CREATE
// otherwise. An aggregate has no such function; its CREATE AGGREGATE is
// built from pg_aggregate's fields.

// signature is a routine's name with its argument types as the script
// writes it: qualified or bare by SchemaQualify.
func (o ScriptOptions) signature(r *RoutineIdentity) string {
	return o.name(r.Schema, r.Name) + "(" + strings.Join(r.SignatureArguments(), ", ") + ")"
}

// aggregateSignature is signature as AGGREGATE takes it: "ag(*)" for one
// taking no arguments.
func (o ScriptOptions) aggregateSignature(r *RoutineIdentity) string {
	if len(r.ArgumentTypeNames) == 0 {
		return o.name(r.Schema, r.Name) + "(*)"
	}
	return o.signature(r)
}

// routineCreate is pg_get_functiondef's text for keyword (FUNCTION,
// PROCEDURE) as the verb writes it: OR REPLACE only under ScriptAlter, and
// the routine's own name bare with SchemaQualify off. The server always
// qualifies the name; a header not in the expected form is left as the
// server wrote it.
func (o ScriptOptions) routineCreate(def, keyword string, r *RoutineIdentity) string {
	head := "CREATE OR REPLACE " + keyword + " " + pgsql.QualifiedName(r.Schema, r.Name) + "("
	rest, ok := strings.CutPrefix(def, head)
	if !ok {
		return strings.TrimRight(def, "\n")
	}
	return strings.TrimRight("CREATE "+o.orReplace()+keyword+" "+o.name(r.Schema, r.Name)+"("+rest, "\n")
}

// routineParts is what scripting a function or a procedure reads: the
// fields the two types share, and the server's CREATE.
type routineParts struct {
	Origin
	RoutineIdentity
	owner, comment    string
	privileges        []PrivilegeGrant
	privilegesDefault bool
	definition        string
	oid               OID
	// constructs is the range or multirange type whose CREATE TYPE made the
	// function; zero for any other routine.
	constructs ObjectName
}

// scriptRoutine scripts the function or procedure schema.name that read
// reads: the server's CREATE, owner, comment and privileges. kind is its
// keyword too; label is what comments and errors call it.
func (sc *Scripter) scriptRoutine(ctx context.Context, kind SecurableKind, label, schema, name string,
	read func(context.Context) (*routineParts, error)) (string, error) {
	sc, err := sc.remaking(ctx, schema)
	if err != nil {
		return "", err
	}
	keyword := string(kind)
	op := "script " + label + " " + pgsql.QualifiedName(schema, name)
	addr := func(r *routineParts) ObjectAddress {
		if r.constructs.Name != "" {
			return ObjectAddress{}
		}
		return restoreAddress("pg_proc", r.oid, r.Origin)
	}
	return scriptRestoring(ctx, sc, schema, true, read, addr, func(r *routineParts) (string, error) {
		o := sc.opts
		sig := o.signature(&r.RoutineIdentity)
		if s, ok := o.member(label+" "+sig, r.Origin); ok {
			return s, nil
		}
		if r.constructs.Name != "" {
			var s scriptText
			s.notef("%s %s is a constructor of type %s: created and dropped with it", label, sig, r.constructs.QualifiedName())
			return s.String(), nil
		}
		return o.script(op, o.drop(keyword, sig), func(s *scriptText) error {
			s.add(o.routineCreate(r.definition, keyword, &r.RoutineIdentity))
			s.add(o.owner(keyword, sig, r.owner))
			s.add(o.comment(keyword+" "+sig, r.comment))
			s.add(sc.privileges(keyword+" "+sig, kind, r.owner, r.privileges, r.privilegesDefault)...)
			return nil
		})
	})
}

// ScriptFunction scripts the function (or window function) schema.name
// taking the input argument types args (nil when the name is not
// overloaded): the server's CREATE FUNCTION (OR REPLACE under ScriptAlter),
// owner, comment and privileges. A constructor of a range or multirange type is
// a note saying so: its type makes it, and replacing it would leave the type
// that no longer drops it.
func (sc *Scripter) ScriptFunction(ctx context.Context, schema, name string, args []OID) (string, error) {
	return sc.scriptRoutine(ctx, SecurableFunction, "function", schema, name, func(ctx context.Context) (*routineParts, error) {
		f, err := sc.db.FunctionByName(ctx, schema, name, args)
		if err != nil {
			return nil, err
		}
		body, err := f.Body(ctx)
		if err != nil {
			return nil, err
		}
		constructs, err := f.constructedType(ctx)
		if err != nil {
			return nil, err
		}
		return &routineParts{f.Origin, f.RoutineIdentity, f.Owner, f.Comment, f.Privileges, f.PrivilegesDefault, body.Definition, f.OID, constructs}, nil
	})
}

// ScriptProcedure scripts the procedure schema.name taking the input
// argument types args (nil when the name is not overloaded): the server's
// CREATE PROCEDURE (OR REPLACE under ScriptAlter), owner, comment and
// privileges.
func (sc *Scripter) ScriptProcedure(ctx context.Context, schema, name string, args []OID) (string, error) {
	return sc.scriptRoutine(ctx, SecurableProcedure, "procedure", schema, name, func(ctx context.Context) (*routineParts, error) {
		p, err := sc.db.ProcedureByName(ctx, schema, name, args)
		if err != nil {
			return nil, err
		}
		body, err := p.Body(ctx)
		if err != nil {
			return nil, err
		}
		return &routineParts{p.Origin, p.RoutineIdentity, p.Owner, p.Comment, p.Privileges, p.PrivilegesDefault, body.Definition, p.OID, ObjectName{}}, nil
	})
}

// ScriptAggregate scripts the aggregate schema.name taking the argument
// types args (nil when the name is not overloaded): CREATE AGGREGATE (OR
// REPLACE under ScriptAlter) built from its fields, owner, comment and
// privileges.
func (sc *Scripter) ScriptAggregate(ctx context.Context, schema, name string, args []OID) (string, error) {
	sc, err := sc.remaking(ctx, schema)
	if err != nil {
		return "", err
	}
	op := "script aggregate " + pgsql.QualifiedName(schema, name)
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*Aggregate, error) {
		return sc.db.AggregateByName(ctx, schema, name, args)
	}, func(a *Aggregate) (string, error) {
		o := sc.opts
		sig := o.aggregateSignature(&a.RoutineIdentity)
		if s, ok := o.member("aggregate "+sig, a.Origin); ok {
			return s, nil
		}
		return o.script(op, o.drop("AGGREGATE", sig), func(s *scriptText) error {
			s.add(o.aggregateCreate(a, int(sc.db.server.version)))
			s.add(o.owner("AGGREGATE", sig, a.Owner))
			s.add(o.comment("AGGREGATE "+sig, a.Comment))
			// GRANT takes an aggregate under FUNCTION, whose form of a
			// zero-argument one is ag(), not ag(*).
			s.add(sc.privileges("FUNCTION "+o.signature(&a.RoutineIdentity), SecurableFunction, a.Owner, a.Privileges, a.PrivilegesDefault)...)
			return nil
		})
	})
}

// aggregateArgument is one argument as CREATE AGGREGATE's list writes it:
// [mode] [name] type, the mode only when VARIADIC (an aggregate's
// arguments are inputs).
func aggregateArgument(a RoutineArgument) string {
	var parts []string
	if a.Mode == ArgumentVariadic {
		parts = append(parts, a.Mode.String())
	}
	if a.Name != "" {
		parts = append(parts, pgsql.QuoteIdent(a.Name))
	}
	return strings.Join(append(parts, a.Type), " ")
}

// aggregateCreate is the aggregate's CREATE AGGREGATE, its options in the
// order the documentation lists them, each written only when it is not the
// default. num is the server's version.
func (o ScriptOptions) aggregateCreate(a *Aggregate, num int) string {
	args := make([]string, len(a.Arguments))
	for i, arg := range a.Arguments {
		args[i] = aggregateArgument(arg)
	}
	var list string
	switch {
	case a.AggregateKind != AggregateNormal && a.DirectArguments <= len(args):
		list = strings.Join(args[:a.DirectArguments], ", ")
		if list != "" {
			list += " "
		}
		aggregated := args[a.DirectArguments:]
		if len(aggregated) == 0 && len(args) > 0 {
			// One VARIADIC argument, direct and aggregated both, is stored once
			// and written twice.
			aggregated = args[len(args)-1:]
		}
		list += "ORDER BY " + strings.Join(aggregated, ", ")
	case len(args) == 0:
		list = "*"
	default:
		list = strings.Join(args, ", ")
	}
	fn := func(n ObjectName) string { return n.QualifiedName() }
	opts := []string{"SFUNC = " + fn(a.TransitionFunction), "STYPE = " + a.StateType}
	if a.StateSpace != 0 {
		opts = append(opts, "SSPACE = "+strconv.Itoa(a.StateSpace))
	}
	defaultModify := FinalReadOnly
	if a.AggregateKind != AggregateNormal {
		defaultModify = FinalReadWrite
	}
	if a.FinalFunction.Name != "" {
		opts = append(opts, "FINALFUNC = "+fn(a.FinalFunction))
		if a.FinalExtra {
			opts = append(opts, "FINALFUNC_EXTRA")
		}
	}
	if a.FinalModify != "" && a.FinalModify != defaultModify {
		opts = append(opts, "FINALFUNC_MODIFY = "+a.FinalModify.String())
	}
	if a.CombineFunction.Name != "" {
		opts = append(opts, "COMBINEFUNC = "+fn(a.CombineFunction))
	}
	if a.SerialFunction.Name != "" {
		opts = append(opts, "SERIALFUNC = "+fn(a.SerialFunction))
	}
	if a.DeserialFunction.Name != "" {
		opts = append(opts, "DESERIALFUNC = "+fn(a.DeserialFunction))
	}
	if a.HasInitialCondition {
		opts = append(opts, "INITCOND = "+pgsql.QuoteLiteral(a.InitialCondition))
	}
	if a.MovingTransitionFunction.Name != "" {
		opts = append(opts, "MSFUNC = "+fn(a.MovingTransitionFunction),
			"MINVFUNC = "+fn(a.MovingInverseFunction), "MSTYPE = "+a.MovingStateType)
		if a.MovingStateSpace != 0 {
			opts = append(opts, "MSSPACE = "+strconv.Itoa(a.MovingStateSpace))
		}
		if a.MovingFinalFunction.Name != "" {
			opts = append(opts, "MFINALFUNC = "+fn(a.MovingFinalFunction))
			if a.MovingFinalExtra {
				opts = append(opts, "MFINALFUNC_EXTRA")
			}
		}
		if a.MovingFinalModify != "" && a.MovingFinalModify != defaultModify {
			opts = append(opts, "MFINALFUNC_MODIFY = "+a.MovingFinalModify.String())
		}
		if a.HasMovingInitialCondition {
			opts = append(opts, "MINITCOND = "+pgsql.QuoteLiteral(a.MovingInitialCondition))
		}
	}
	if a.SortOperator != "" {
		opts = append(opts, "SORTOP = "+a.SortOperator)
	}
	if a.SupportFunction.Name != "" && atLeast(num, PostgreSQL19) {
		opts = append(opts, "SUPPORT = "+fn(a.SupportFunction))
	}
	switch a.Parallel {
	case ParallelSafe:
		opts = append(opts, "PARALLEL = SAFE")
	case ParallelRestricted:
		opts = append(opts, "PARALLEL = RESTRICTED")
	}
	if a.AggregateKind == AggregateHypothetical {
		opts = append(opts, "HYPOTHETICAL")
	}
	return "CREATE " + o.orReplace() + "AGGREGATE " + o.name(a.Schema, a.Name) + " (" + list + ") (\n    " +
		strings.Join(opts, ",\n    ") + "\n)"
}
