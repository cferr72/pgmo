package pgmo

import (
	"context"
	"fmt"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Operator writes
// ============================================================
//
// operator_write.go is CREATE OPERATOR, ALTER OPERATOR … SET (RESTRICT, JOIN)
// / OWNER TO / SET SCHEMA, DROP OPERATOR and COMMENT ON OPERATOR; PostgreSQL
// renames none. An operator's name is no identifier and is written as it is,
// so one holding anything but operator characters is refused here: quoting
// could not make it safe.

// CreateOperatorRequest describes a new operator.
type CreateOperatorRequest struct {
	Schema, Name string

	// Left and Right are the operand types as DDL writes them, written as
	// given; Left is "" for a prefix operator.
	Left, Right string

	// Function implements it; required, with its schema.
	Function ObjectName

	// Commutator and Negator name the operators that are this one's, zero
	// for none. One not there yet is made as a shell.
	Commutator, Negator ObjectName

	// Restrict and Join are the selectivity estimators, zero for none.
	Restrict, Join ObjectName

	Hashes, Merges bool
}

// checkOperatorName refuses a name that is not an operator's: the server's
// lexer takes these characters and no other. No prefix.
func checkOperatorName(name string) error {
	if name == "" {
		return invalidf("no operator name")
	}
	if strings.Trim(name, "+-*/<>=~!@#%^&|`?") != "" || strings.Contains(name, "--") || strings.Contains(name, "/*") {
		return invalidf("%q is not an operator name", name)
	}
	return nil
}

// CreateOperator creates the operator req describes, and returns its
// OperatorRef handle: OperatorByName reads by the operand types' OIDs, which
// the type names as written do not give. It needs CREATE on the schema and
// EXECUTE on the functions.
func (d *Database) CreateOperator(ctx context.Context, req CreateOperatorRequest) (*Operator, error) {
	p := d.OperatorRef(req.Schema, req.Name, req.Left, req.Right)
	o, err := p.ddl("create")
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Operator, error) { return nil, fmt.Errorf("pgmo: %s: %w", o.op("create"), err) }
	opts, err := functionClauses(" = ", []functionClause{{"FUNCTION", req.Function, true}})
	if err != nil {
		return fail(err)
	}
	if req.Left != "" {
		opts = append(opts, "LEFTARG = "+sqlText(req.Left))
	}
	opts = append(opts, "RIGHTARG = "+sqlText(req.Right))
	for _, c := range []struct {
		keyword string
		name    ObjectName
	}{{"COMMUTATOR", req.Commutator}, {"NEGATOR", req.Negator}} {
		if c.name == (ObjectName{}) {
			continue
		}
		if err := checkQualified(keywordLabel(c.keyword), c.name.Schema, c.name.Name); err != nil {
			return fail(err)
		}
		if err := checkOperatorName(c.name.Name); err != nil {
			return fail(err)
		}
		opts = append(opts, c.keyword+" = OPERATOR("+pgsql.QuoteIdent(c.name.Schema)+"."+c.name.Name+")")
	}
	estimators, err := functionClauses(" = ", []functionClause{{"RESTRICT", req.Restrict, false}, {"JOIN", req.Join, false}})
	if err != nil {
		return fail(err)
	}
	opts = append(opts, estimators...)
	if req.Hashes {
		opts = append(opts, "HASHES")
	}
	if req.Merges {
		opts = append(opts, "MERGES")
	}
	if err := o.do(ctx, "create", "CREATE OPERATOR "+p.QualifiedName()+" ("+strings.Join(opts, ", ")+")"); err != nil {
		return nil, err
	}
	return p, nil
}

// OperatorChanges are the changes Alter makes; the zero value changes
// nothing.
type OperatorChanges struct {
	// Restrict and Join replace the selectivity estimators; a pointer to
	// the zero ObjectName removes one (NONE).
	Restrict, Join *ObjectName
}

// Alter changes the operator's estimators (ALTER OPERATOR … SET), mirrored
// (not under WithScript); no change sends nothing.
func (o *Operator) Alter(ctx context.Context, c OperatorChanges) error {
	err := alterObject(ctx, o.ddl, func() (string, error) {
		var set []string
		for _, e := range []struct {
			keyword string
			name    *ObjectName
		}{{"RESTRICT", c.Restrict}, {"JOIN", c.Join}} {
			switch {
			case e.name == nil:
			case *e.name == ObjectName{}:
				set = append(set, e.keyword+" = NONE")
			default:
				clause, err := functionClauses(" = ", []functionClause{{e.keyword, *e.name, true}})
				if err != nil {
					return "", err
				}
				set = append(set, clause...)
			}
		}
		if len(set) == 0 {
			return "", nil
		}
		return " SET (" + strings.Join(set, ", ") + ")", nil
	})
	if err != nil {
		return err
	}
	if c.Restrict != nil {
		setIfApplied(ctx, &o.Restrict, *c.Restrict)
	}
	if c.Join != nil {
		setIfApplied(ctx, &o.Join, *c.Join)
	}
	return nil
}

func (o *Operator) ddl(verb string) (ddlObject, error) {
	op := verb + " operator"
	if err := requireQualified(op, o.Schema, o.Name); err != nil {
		return ddlObject{}, err
	}
	if err := checkOperatorName(o.Name); err != nil {
		return ddlObject{}, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	if o.Right == "" {
		return ddlObject{}, invalidf("pgmo: %s %s: no right operand type", op, o.QualifiedName())
	}
	return ddlObject{keyword: "OPERATOR", name: o.Signature(), run: o.db.exec}, nil
}

// Drop drops the operator, with CASCADE when opts.Cascade.
func (o *Operator) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, o.ddl, opts)
}

// SetSchema moves the operator to schema, mirrored onto Schema (not under
// WithScript).
func (o *Operator) SetSchema(ctx context.Context, schema string) error {
	return moveObject(ctx, o.ddl, schema, &o.Schema)
}

// SetOwner makes role the operator's owner, mirrored onto Owner (not under
// WithScript).
func (o *Operator) SetOwner(ctx context.Context, role string) error {
	return ownObject(ctx, o.ddl, role, &o.Owner)
}

// SetComment sets the operator's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (o *Operator) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, o.ddl, text, &o.Comment)
}
