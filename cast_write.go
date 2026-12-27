package pgmo

import (
	"context"
	"fmt"
)

// ============================================================
// Cast writes
// ============================================================
//
// cast_write.go is CREATE CAST, DROP CAST and COMMENT ON CAST; there is no
// ALTER CAST. A cast is named by its two types, SQL as the caller writes it.
// Creating one needs the ownership of either type, and superuser WITHOUT
// FUNCTION, left to the server.

// CreateCastRequest describes a new cast.
type CreateCastRequest struct {
	// Source and Target are type names as DDL writes them, written as given
	// (CastRef).
	Source, Target string

	// Method is how it converts; Function and FunctionArguments, its
	// argument types as SQL, are CastByFunction's.
	Method            CastMethod
	Function          ObjectName
	FunctionArguments []string

	// Context is where the server applies it unasked; "" is CastExplicit.
	Context CastContext
}

// CreateCast creates the cast req describes, and returns its CastRef handle:
// CastByTypes reads by OID, which the type names as written do not give.
func (d *Database) CreateCast(ctx context.Context, req CreateCastRequest) (*Cast, error) {
	c := d.CastRef(req.Source, req.Target)
	o, err := c.ddl("create")
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Cast, error) { return nil, fmt.Errorf("pgmo: %s: %w", o.op("create"), err) }
	spec := Cast{Method: req.Method, Context: req.Context, Function: req.Function, FunctionArguments: req.FunctionArguments}
	switch req.Context {
	case "", CastExplicit, CastAssignment, CastImplicit:
	default:
		return fail(invalidf("unknown cast context %q", string(req.Context)))
	}
	if req.Method == CastByFunction {
		if err := checkQualified("function", req.Function.Schema, req.Function.Name); err != nil {
			return fail(err)
		}
		if err := requireNames("the function's argument types", req.FunctionArguments); err != nil {
			return fail(err)
		}
	} else if req.Function != (ObjectName{}) || len(req.FunctionArguments) > 0 {
		return fail(invalidf("a function with a cast method that uses none"))
	}
	how, err := castClause(&spec)
	if err != nil {
		return fail(err)
	}
	if err := o.do(ctx, "create", "CREATE CAST "+o.name+" "+how); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Cast) ddl(verb string) (ddlObject, error) {
	if c.Source == "" || c.Target == "" {
		return ddlObject{}, invalidf("pgmo: %s cast: a cast needs its source and target types", verb)
	}
	return ddlObject{keyword: "CAST", name: c.Signature(), run: c.db.exec}, nil
}

// Drop drops the cast, with CASCADE when opts.Cascade.
func (c *Cast) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, c.ddl, opts)
}

// SetComment sets the cast's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (c *Cast) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, c.ddl, text, &c.Comment)
}
