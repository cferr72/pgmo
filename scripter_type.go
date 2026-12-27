package pgmo

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripting sequences, types and domains
// ============================================================
//
// None has a server function rendering its CREATE: each is built from the
// catalog fields. A domain's default and constraints are the server's text
// (pg_get_expr, pg_get_constraintdef).

// ScriptSequence scripts the sequence schema.name: CREATE SEQUENCE with
// every option stated, OWNED BY (as ALTER SEQUENCE, since the owning
// table's script may come after it), owner, comment and privileges. Its
// current value is data, not DDL, and is not restated. An identity
// column's sequence is its column's: a note saying so.
func (sc *Scripter) ScriptSequence(ctx context.Context, schema, name string) (string, error) {
	sc, err := sc.remaking(ctx, schema)
	if err != nil {
		return "", err
	}
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*Sequence, error) {
		return sc.db.SequenceByName(ctx, schema, name)
	}, func(q *Sequence) (string, error) { return sc.sequenceScript(q, true) })
}

// sequenceScript is ScriptSequence's script of q, with its OWNED BY when
// ownedBy: a database script writes that once the owning table exists.
func (sc *Scripter) sequenceScript(q *Sequence, ownedBy bool) (string, error) {
	o := sc.opts
	op := "script sequence " + pgsql.QualifiedName(q.Schema, q.Name)
	qname := o.sequenceName(q.Schema, q)
	if s, ok := o.member("sequence "+qname, q.Origin); ok {
		return s, nil
	}
	if q.Identity {
		var s scriptText
		s.notef("sequence %s is the identity sequence of %s.%s: created and dropped with its column",
			qname, q.OwnedBy.QualifiedName(), pgsql.QuoteIdent(q.OwnedByColumn))
		return s.String(), nil
	}
	return o.script(op, o.drop("SEQUENCE", qname), func(s *scriptText) error {
		s.add(sc.sequenceCreate(q, qname))
		s.add(sc.sequenceTail(q, qname, ownedBy)...)
		return nil
	})
}

// sequenceName is q's name as a script of an object of schema path writes it:
// bare for a temporary one, created in the session's own schema.
func (o ScriptOptions) sequenceName(path string, q *Sequence) string {
	if q.Persistence == PersistenceTemporary {
		return pgsql.QuoteIdent(q.Name)
	}
	return o.nameIn(path, q.Schema, q.Name)
}

// sequenceCreate is CREATE SEQUENCE qname with every option of q stated.
func (sc *Scripter) sequenceCreate(q *Sequence, qname string) string {
	var b strings.Builder
	b.WriteString("CREATE ")
	switch q.Persistence {
	case PersistenceUnlogged:
		b.WriteString("UNLOGGED ")
	case PersistenceTemporary:
		b.WriteString("TEMPORARY ")
	}
	b.WriteString("SEQUENCE")
	b.WriteString(sc.opts.ifNotExists())
	b.WriteString(" ")
	b.WriteString(qname)
	if q.DataType != "" {
		b.WriteString("\n    AS ")
		b.WriteString(q.DataType)
	}
	b.WriteString("\n    START WITH ")
	b.WriteString(strconv.FormatInt(q.Start, 10))
	b.WriteString("\n    INCREMENT BY ")
	b.WriteString(strconv.FormatInt(q.Increment, 10))
	b.WriteString("\n    MINVALUE ")
	b.WriteString(strconv.FormatInt(q.MinValue, 10))
	b.WriteString("\n    MAXVALUE ")
	b.WriteString(strconv.FormatInt(q.MaxValue, 10))
	b.WriteString("\n    CACHE ")
	b.WriteString(strconv.FormatInt(q.Cache, 10))
	if q.Cycle {
		b.WriteString("\n    CYCLE")
	} else {
		b.WriteString("\n    NO CYCLE")
	}
	return b.String()
}

// sequenceTail is every statement after q's CREATE. Its owner comes before OWNED
// BY: the server takes a table and a sequence of one owner only, and changes
// neither's alone after.
func (sc *Scripter) sequenceTail(q *Sequence, qname string, ownedBy bool) []string {
	o := sc.opts
	stmts := []string{o.owner("SEQUENCE", qname, q.Owner)}
	if ownedBy {
		stmts = append(stmts, sequenceOwnedBy(qname, q))
	}
	stmts = append(stmts, o.comment("SEQUENCE "+qname, q.Comment))
	return append(stmts, sc.privileges("SEQUENCE "+qname, SecurableSequence, q.Owner, q.Privileges, q.PrivilegesDefault)...)
}

// sequenceOwnedBy is ALTER SEQUENCE … OWNED BY restating the column q is
// owned by, "" for none. qname is q's name as the script writes it.
func sequenceOwnedBy(qname string, q *Sequence) string {
	if q.OwnedBy.Name == "" {
		return ""
	}
	return "ALTER SEQUENCE " + qname + " OWNED BY " + q.OwnedBy.QualifiedName() + "." + pgsql.QuoteIdent(q.OwnedByColumn)
}

// ScriptType scripts the type schema.name — an enum, composite, range or
// base type, or a shell — as CREATE TYPE from its fields, then owner,
// comment and privileges. A multirange is its range's: a note saying so.
// A pseudo-type (pg_catalog's own) has no CREATE: ErrInvalidRequest.
func (sc *Scripter) ScriptType(ctx context.Context, schema, name string) (string, error) {
	sc, err := sc.remaking(ctx, schema)
	if err != nil {
		return "", err
	}
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*Type, error) {
		return sc.db.TypeByName(ctx, schema, name)
	}, sc.typeScript)
}

// typeScript is ScriptType's script of t.
func (sc *Scripter) typeScript(t *Type) (string, error) {
	o := sc.opts
	op := "script type " + pgsql.QualifiedName(t.Schema, t.Name)
	tname := o.name(t.Schema, t.Name)
	if s, ok := o.member("type "+tname, t.Origin); ok {
		return s, nil
	}
	switch {
	case t.Kind == TypeMultirange:
		var s scriptText
		s.notef("type %s is the multirange of range %s: created and dropped with it", tname, t.Range.QualifiedName())
		return s.String(), nil
	case t.Kind == TypePseudo && !t.Shell:
		return "", invalidf("pgmo: %s: a pseudo-type has no CREATE TYPE", op)
	}
	return o.script(op, o.drop("TYPE", tname), func(s *scriptText) error {
		create, err := typeCreate(t, tname)
		if err != nil {
			return wrapScript(op, err)
		}
		s.add(create)
		s.add(o.owner("TYPE", tname, t.Owner))
		s.add(o.comment("TYPE "+tname, t.Comment))
		for _, a := range t.Attributes {
			s.add(o.comment("COLUMN "+tname+"."+pgsql.QuoteIdent(a.Name), a.Comment))
		}
		s.add(sc.privileges("TYPE "+tname, SecurableType, t.Owner, t.Privileges, t.PrivilegesDefault)...)
		return nil
	})
}

// typeCreate is the type's CREATE TYPE under the name tname.
func typeCreate(t *Type, tname string) (string, error) {
	switch {
	case t.Shell:
		return "CREATE TYPE " + tname, nil
	case t.Kind == TypeEnum:
		labels := make([]string, len(t.Labels))
		for i, l := range t.Labels {
			labels[i] = pgsql.QuoteLiteral(l)
		}
		if len(labels) == 0 {
			return "CREATE TYPE " + tname + " AS ENUM ()", nil
		}
		return "CREATE TYPE " + tname + " AS ENUM (\n    " + strings.Join(labels, ",\n    ") + "\n)", nil
	case t.Kind == TypeComposite:
		attrs := make([]string, len(t.Attributes))
		for i, a := range t.Attributes {
			attrs[i] = pgsql.QuoteIdent(a.Name) + " " + a.Type
			if a.Collation.Name != "" {
				attrs[i] += " COLLATE " + a.Collation.QualifiedName()
			}
		}
		if len(attrs) == 0 {
			return "CREATE TYPE " + tname + " AS ()", nil
		}
		return "CREATE TYPE " + tname + " AS (\n    " + strings.Join(attrs, ",\n    ") + "\n)", nil
	case t.Kind == TypeRange:
		opts := []string{"SUBTYPE = " + t.Subtype}
		if t.SubtypeOperatorClass.Name != "" {
			opts = append(opts, "SUBTYPE_OPCLASS = "+t.SubtypeOperatorClass.QualifiedName())
		}
		if t.Collation.Name != "" {
			opts = append(opts, "COLLATION = "+t.Collation.QualifiedName())
		}
		if t.Canonical.Name != "" {
			opts = append(opts, "CANONICAL = "+t.Canonical.QualifiedName())
		}
		if t.SubtypeDiff.Name != "" {
			opts = append(opts, "SUBTYPE_DIFF = "+t.SubtypeDiff.QualifiedName())
		}
		if t.Multirange.Name != "" {
			opts = append(opts, "MULTIRANGE_TYPE_NAME = "+t.Multirange.QualifiedName())
		}
		return "CREATE TYPE " + tname + " AS RANGE (\n    " + strings.Join(opts, ",\n    ") + "\n)", nil
	case t.Kind == TypeBase:
		return baseTypeCreate(t, tname), nil
	}
	return "", invalidf("unknown type kind %q", string(t.Kind))
}

// baseTypeCreate is a base type's CREATE TYPE (INPUT = …, OUTPUT = …): every
// property stated, as pg_dump writes it.
func baseTypeCreate(t *Type, tname string) string {
	opts := []string{"INPUT = " + t.Input.QualifiedName(), "OUTPUT = " + t.Output.QualifiedName()}
	for _, f := range []struct {
		key string
		fn  ObjectName
	}{{"RECEIVE", t.Receive}, {"SEND", t.Send}, {"TYPMOD_IN", t.TypmodInput}, {"TYPMOD_OUT", t.TypmodOutput},
		{"ANALYZE", t.Analyze}, {"SUBSCRIPT", t.Subscript}} {
		if f.fn.Name != "" {
			opts = append(opts, f.key+" = "+f.fn.QualifiedName())
		}
	}
	switch {
	case t.InternalLength == -1:
		opts = append(opts, "INTERNALLENGTH = VARIABLE")
	case t.InternalLength > 0:
		opts = append(opts, "INTERNALLENGTH = "+strconv.Itoa(t.InternalLength))
	}
	if t.PassedByValue {
		opts = append(opts, "PASSEDBYVALUE")
	}
	if t.Alignment != "" {
		opts = append(opts, "ALIGNMENT = "+t.Alignment.String())
	}
	if t.Storage != "" {
		opts = append(opts, "STORAGE = "+t.Storage.String())
	}
	if t.Category != "" {
		opts = append(opts, "CATEGORY = "+pgsql.QuoteLiteral(string(t.Category)))
	}
	if t.Preferred {
		opts = append(opts, "PREFERRED = true")
	}
	if t.HasDefault {
		opts = append(opts, "DEFAULT = "+pgsql.QuoteLiteral(t.Default))
	}
	if t.Element != "" {
		opts = append(opts, "ELEMENT = "+t.Element)
	}
	if t.Delimiter != "" && t.Delimiter != "," {
		opts = append(opts, "DELIMITER = "+pgsql.QuoteLiteral(t.Delimiter))
	}
	if t.Collatable {
		opts = append(opts, "COLLATABLE = true")
	}
	return "CREATE TYPE " + tname + " (\n    " + strings.Join(opts, ",\n    ") + "\n)"
}

// ScriptDomain scripts the domain schema.name: CREATE DOMAIN with its base
// type, collation, default, NOT NULL and validated constraints (the
// server's definitions), any constraint not yet validated as ALTER DOMAIN
// … ADD CONSTRAINT … NOT VALID, owner, comment and privileges.
func (sc *Scripter) ScriptDomain(ctx context.Context, schema, name string) (string, error) {
	return sc.scriptDomain(ctx, schema, name, nil)
}

// scriptDomain is ScriptDomain without the constraints named in detached,
// which scriptDomainConstraints writes.
func (sc *Scripter) scriptDomain(ctx context.Context, schema, name string, detached []string) (string, error) {
	sc, err := sc.remaking(ctx, schema)
	if err != nil {
		return "", err
	}
	op := "script domain " + pgsql.QualifiedName(schema, name)
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*Domain, error) {
		return sc.db.DomainByName(ctx, schema, name)
	}, func(m *Domain) (string, error) {
		o := sc.opts
		dname := o.name(m.Schema, m.Name)
		if s, ok := o.member("domain "+dname, m.Origin); ok {
			return s, nil
		}
		return o.script(op, o.drop("DOMAIN", dname), func(s *scriptText) error {
			var b strings.Builder
			b.WriteString("CREATE DOMAIN ")
			b.WriteString(dname)
			b.WriteString(" AS ")
			b.WriteString(m.BaseType)
			if m.Collation.Name != "" {
				b.WriteString("\n    COLLATE ")
				b.WriteString(m.Collation.QualifiedName())
			}
			if m.Default != "" {
				b.WriteString("\n    DEFAULT ")
				b.WriteString(m.Default)
			}
			if m.NotNull {
				b.WriteString("\n   ")
				b.WriteString(notNullClause(domainNotNullName(m), false))
			}
			var later []string
			for _, c := range m.Constraints {
				switch {
				case slices.Contains(detached, c.Name):
				case c.Kind == ConstraintNotNull:
					// 17+ keeps NOT NULL as a constraint row too; written above.
				case c.Validated:
					b.WriteString("\n    CONSTRAINT ")
					b.WriteString(pgsql.QuoteIdent(c.Name))
					b.WriteString(" ")
					b.WriteString(c.Definition)
				default:
					later = append(later, addDomainConstraint(dname, c))
				}
			}
			s.add(b.String())
			s.add(later...)
			s.add(o.owner("DOMAIN", dname, m.Owner))
			s.add(o.comment("DOMAIN "+dname, m.Comment))
			for _, c := range m.Constraints {
				if !slices.Contains(detached, c.Name) {
					s.add(o.domainConstraintComment(dname, c))
				}
			}
			s.add(sc.privileges("DOMAIN "+dname, SecurableDomain, m.Owner, m.Privileges, m.PrivilegesDefault)...)
			return nil
		})
	})
}

// scriptDomainConstraints scripts the constraints of the domain schema.name
// named in names, each as ALTER DOMAIN … ADD CONSTRAINT with its comment.
func (sc *Scripter) scriptDomainConstraints(ctx context.Context, schema, name string, names []string) (string, error) {
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*Domain, error) {
		return sc.db.DomainByName(ctx, schema, name)
	}, func(m *Domain) (string, error) {
		dname := sc.opts.name(m.Schema, m.Name)
		var s scriptText
		for _, c := range m.Constraints {
			if slices.Contains(names, c.Name) {
				s.add(addDomainConstraint(dname, c), sc.opts.domainConstraintComment(dname, c))
			}
		}
		return s.String(), nil
	})
}

// addDomainConstraint adds c to the domain written dname; its definition
// says NOT VALID when c is not validated.
func addDomainConstraint(dname string, c DomainConstraint) string {
	return "ALTER DOMAIN " + dname + " ADD CONSTRAINT " + pgsql.QuoteIdent(c.Name) + " " + c.Definition
}

func (o ScriptOptions) domainConstraintComment(dname string, c DomainConstraint) string {
	return o.comment("CONSTRAINT "+pgsql.QuoteIdent(c.Name)+" ON DOMAIN "+dname, c.Comment)
}

// domainNotNullName is the name of m's NOT NULL constraint (17+), "" for the
// one the server gives an unnamed one and before 17, which keeps none.
func domainNotNullName(m *Domain) string {
	for _, c := range m.Constraints {
		if c.Kind == ConstraintNotNull && c.Name != m.Name+"_not_null" {
			return c.Name
		}
	}
	return ""
}
