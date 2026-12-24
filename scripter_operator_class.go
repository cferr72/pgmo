package pgmo

import (
	"context"
	"fmt"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripting access methods, operator classes and families
// ============================================================
//
// As pg_dump, a class is written with the family it is in, which its script
// expects to exist, and with the members it owns; the family's script adds the
// loose ones, before any class (operator_class.go says which are which). In a
// whole-database script a loop through a loose member — an operator over a
// range type whose SUBTYPE_OPCLASS is a class of that family — moves them to an
// ALTER OPERATOR FAMILY after it; and those added to a family of initdb's or an
// extension's, which pg_dump loses, are an item of their own.

// familyMemberList is the operators and functions as CREATE OPERATOR CLASS and
// ALTER OPERATOR FAMILY … ADD list them. A function's operand types are always
// stated: they default to its arguments' types only for some.
func familyMemberList(ops []FamilyOperator, fns []FamilyFunction) []string {
	var out []string
	for _, m := range ops {
		s := fmt.Sprintf("OPERATOR %d %s", m.Strategy, m.Signature())
		if m.OrderBy.Name != "" {
			s += " FOR ORDER BY " + m.OrderBy.QualifiedName()
		}
		out = append(out, s)
	}
	for _, m := range fns {
		out = append(out, fmt.Sprintf("FUNCTION %d (%s, %s) %s", m.Support, m.Left, m.Right, m.FunctionSignature()))
	}
	return out
}

// addFamilyMembers is ALTER OPERATOR FAMILY sig ADD for the members, "" for
// none.
func addFamilyMembers(sig string, ops []FamilyOperator, fns []FamilyFunction) string {
	list := familyMemberList(ops, fns)
	if len(list) == 0 {
		return ""
	}
	return "ALTER OPERATOR FAMILY " + sig + " ADD\n    " + strings.Join(list, ",\n    ")
}

// ScriptOperatorFamily scripts the operator family schema.name of the access
// method method: CREATE OPERATOR FAMILY, ALTER OPERATOR FAMILY … ADD for its
// loose members, owner and comment. Its classes are scripted on their own: DROP
// OPERATOR FAMILY drops them, which a note names.
func (sc *Scripter) ScriptOperatorFamily(ctx context.Context, schema, name, method string) (string, error) {
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*OperatorFamily, error) {
		return sc.db.OperatorFamilyByName(ctx, schema, name, method)
	}, func(f *OperatorFamily) (string, error) { return sc.operatorFamilyScript(f, true) })
}

// operatorFamilyScript is ScriptOperatorFamily for f, with its loose members
// when members.
func (sc *Scripter) operatorFamilyScript(f *OperatorFamily, members bool) (string, error) {
	o := sc.opts
	sig := o.name(f.Schema, f.Name) + " USING " + pgsql.QuoteIdent(f.Method)
	if s, ok := o.member("operator family "+sig, f.Origin); ok {
		return s, nil
	}
	script, err := o.script("script operator family "+f.Signature(), o.drop("OPERATOR FAMILY", sig), func(s *scriptText) error {
		s.add("CREATE OPERATOR FAMILY " + sig)
		if members {
			s.add(addFamilyMembers(sig, f.Operators, f.Functions))
		}
		s.add(o.owner("OPERATOR FAMILY", sig, f.Owner))
		s.add(o.comment("OPERATOR FAMILY "+sig, f.Comment))
		return nil
	})
	if err != nil || len(f.Classes) == 0 || o.Verb != ScriptDrop && o.Verb != ScriptDropAndCreate {
		return script, err
	}
	names := make([]string, len(f.Classes))
	for i, c := range f.Classes {
		names[i] = c.QualifiedName()
	}
	var note scriptText
	tail := ""
	if o.Verb == ScriptDropAndCreate {
		tail = ", and this script does not create them again"
	}
	note.notef("WARNING: DROP OPERATOR FAMILY %s drops its operator classes too%s: %s", sig, tail, strings.Join(names, ", "))
	return note.String() + "\n" + script, nil
}

// ScriptOperatorClass scripts the operator class schema.name of the access
// method method: CREATE OPERATOR CLASS in its family, which is scripted on its
// own (ScriptOperatorFamily), with the storage type and the members the class
// owns; owner and comment.
func (sc *Scripter) ScriptOperatorClass(ctx context.Context, schema, name, method string) (string, error) {
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*OperatorClass, error) {
		return sc.db.OperatorClassByName(ctx, schema, name, method)
	}, sc.operatorClassScript)
}

// operatorClassScript is ScriptOperatorClass for c.
func (sc *Scripter) operatorClassScript(c *OperatorClass) (string, error) {
	o := sc.opts
	sig := o.name(c.Schema, c.Name) + " USING " + pgsql.QuoteIdent(c.Method)
	if s, ok := o.member("operator class "+sig, c.Origin); ok {
		return s, nil
	}
	return o.script("script operator class "+c.Signature(), o.drop("OPERATOR CLASS", sig), func(s *scriptText) error {
		var list []string
		if c.Storage != "" {
			list = append(list, "STORAGE "+c.Storage)
		}
		list = append(list, familyMemberList(c.Operators, c.Functions)...)
		if len(list) == 0 {
			// The list cannot be empty; the server drops a STORAGE that is the
			// input type.
			list = append(list, "STORAGE "+c.Input)
		}
		def := ""
		if c.Default {
			def = "DEFAULT "
		}
		s.add("CREATE OPERATOR CLASS " + o.name(c.Schema, c.Name) + "\n    " + def + "FOR TYPE " + c.Input +
			" USING " + pgsql.QuoteIdent(c.Method) + " FAMILY " + o.nameIn(c.Schema, c.Family.Schema, c.Family.Name) + " AS\n    " +
			strings.Join(list, ",\n    "))
		s.add(o.owner("OPERATOR CLASS", sig, c.Owner))
		s.add(o.comment("OPERATOR CLASS "+sig, c.Comment))
		return nil
	})
}

// ScriptAccessMethod scripts the access method name: CREATE ACCESS METHOD with
// its type and handler, and its comment. It has no owner.
func (sc *Scripter) ScriptAccessMethod(ctx context.Context, name string) (string, error) {
	op := "script access method " + pgsql.QuoteIdent(name)
	return scriptOf(ctx, sc.in(""), func(ctx context.Context) (*AccessMethod, error) {
		return sc.db.AccessMethodByName(ctx, name)
	}, func(a *AccessMethod) (string, error) {
		o, aname := sc.opts, a.QualifiedName()
		if s, ok := o.member("access method "+aname, a.Origin); ok {
			return s, nil
		}
		kind := a.Kind.Keyword()
		if kind == "" {
			return "", unsupportedf("pgmo: %s: unknown type %q", op, string(a.Kind))
		}
		return o.script(op, o.drop("ACCESS METHOD", aname), func(s *scriptText) error {
			s.add("CREATE ACCESS METHOD " + aname + " TYPE " + kind + " HANDLER " + a.Handler.QualifiedName())
			s.add(o.comment("ACCESS METHOD "+aname, a.Comment))
			return nil
		})
	})
}

// ------------------------------------------------------------
// Whole database
// ------------------------------------------------------------

// familyItem is what an operator family's item writes: the family, without its
// loose members once a loop detached them.
type familyItem struct {
	family   *OperatorFamily
	detached bool
}

// familyMembersPart is a family's loose members, detached together.
var familyMembersPart = orderPart{members: true, detachable: true}

// collectOperatorClasses: operator families, their classes, and what was added
// to the families of initdb and of extensions.
func (b *dbScript) collectOperatorClasses() error {
	ctx, d, sc := b.ctx, b.sc.db, b.sc
	families, err := d.OperatorFamilies(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, f := range families {
		if b.skip(f.Address(), f.Origin) {
			continue
		}
		b.addOperatorFamily(f)
	}
	classes, err := d.OperatorClasses(ctx, userObjects())
	if err != nil {
		return err
	}
	for _, c := range classes {
		if b.skip(c.Address(), c.Origin) {
			continue
		}
		b.put(c.Address(), item(ScriptedOperatorClass, rankOperatorClass, c.Schema, c.Name, c.Name+"\x00"+c.Method,
			"operator class "+c.Signature(), func() (string, error) { return sc.operatorClassScript(c) }))
		b.memberParts(c.Address(), c.Operators, c.Functions)
	}
	return b.collectAddedMembers()
}

// addOperatorFamily adds a family's item.
func (b *dbScript) addOperatorFamily(f *OperatorFamily) {
	fi := &familyItem{family: f}
	it := item(ScriptedOperatorFamily, rankOperatorFamily, f.Schema, f.Name, f.Name+"\x00"+f.Method,
		"operator family "+f.Signature(), func() (string, error) { return b.sc.operatorFamilyScript(f, !fi.detached) })
	it.family, it.awaited = fi, true
	b.put(f.Address(), it)
	b.memberParts(f.Address(), f.Operators, f.Functions)
}

// memberParts records the members as parts of the class or family at owner.
func (b *dbScript) memberParts(owner ObjectAddress, ops []FamilyOperator, fns []FamilyFunction) {
	for _, a := range memberAddresses(ops, fns) {
		b.parts[a] = orderPartRow{part: a, owner: owner}
	}
}

// memberAddresses are the members' addresses in pg_depend.
func memberAddresses(ops []FamilyOperator, fns []FamilyFunction) []ObjectAddress {
	var out []ObjectAddress
	for _, m := range ops {
		out = append(out, ObjectAddress{Catalog: "pg_amop", OID: m.OID})
	}
	for _, m := range fns {
		out = append(out, ObjectAddress{Catalog: "pg_amproc", OID: m.OID})
	}
	return out
}

// detachFamily detaches the loose members of the family fi.
func (b *dbScript) detachFamily(fi *familyItem) *dbItem {
	fi.detached = true
	f := fi.family
	sig := b.sc.opts.name(f.Schema, f.Name) + " USING " + pgsql.QuoteIdent(f.Method)
	return familyMembersItem(f, f.Schema, addFamilyMembers(sig, f.Operators, f.Functions))
}

// familyMembersItem is the item of stmts, which add members to the family f,
// rendered under path.
func familyMembersItem(f *OperatorFamily, path string, stmts ...string) *dbItem {
	it := item(ScriptedOperatorFamilyMembers, rankOperatorFamily, f.Schema, f.Name, f.Name+"\x00"+f.Method,
		"members of operator family "+f.Signature(), statements(stmts...))
	it.path = path
	return it
}

// collectAddedMembers adds an item for each family of initdb's or an
// extension's given members since, but by an extension's own script
// (addedFamilyMembers). An extension updated since may have added one all the
// same, unless its operator or function is the user's: any other is added only
// where it is missing.
func (b *dbScript) collectAddedMembers() error {
	d := b.sc.db
	ops, fns, err := d.addedFamilyMembers(b.ctx)
	if err != nil {
		return err
	}
	if len(ops)+len(fns) == 0 {
		return nil
	}
	families, err := d.OperatorFamilies(b.ctx, ObjectFilter{})
	if err != nil {
		return err
	}
	for _, f := range families {
		var sure, unsure OperatorFamily
		for _, m := range ops {
			if m.family == f.OID {
				own := &unsure
				if m.userMade {
					own = &sure
				}
				own.Operators = append(own.Operators, m.FamilyOperator)
			}
		}
		for _, m := range fns {
			if m.family == f.OID {
				own := &unsure
				if m.userMade {
					own = &sure
				}
				own.Functions = append(own.Functions, m.FamilyFunction)
			}
		}
		stmts := addedMemberStatements(f.Signature(), &sure, &unsure)
		if len(stmts) == 0 {
			continue
		}
		i := b.put(ObjectAddress{}, familyMembersItem(f, "", stmts...))
		for _, o := range []*OperatorFamily{&sure, &unsure} {
			for _, a := range memberAddresses(o.Operators, o.Functions) {
				b.byAddr[a] = i
			}
		}
	}
	return nil
}

// addedMemberStatements add to the family sig the members sure has at once, and
// each of unsure's in a block that passes over one already there. The block's
// subtransaction also keeps the member from being taken for an extension's when
// the replay, one transaction, is scripted again (addedFamilyMembers).
func addedMemberStatements(sig string, sure, unsure *OperatorFamily) []string {
	var out []string
	if s := addFamilyMembers(sig, sure.Operators, sure.Functions); s != "" {
		out = append(out, s)
	}
	guard := func(add string) {
		out = append(out, "DO "+pgsql.QuoteDollar("BEGIN\n"+add+";\nEXCEPTION WHEN duplicate_object THEN NULL;\nEND"))
	}
	for _, m := range unsure.Operators {
		guard(addFamilyMembers(sig, []FamilyOperator{m}, nil))
	}
	for _, m := range unsure.Functions {
		guard(addFamilyMembers(sig, nil, []FamilyFunction{m}))
	}
	return out
}
