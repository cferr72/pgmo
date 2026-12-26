package pgmo

import (
	"context"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Scripter — conversions, transforms, publications
// ============================================================

// ScriptConversion scripts the conversion schema.name: CREATE [DEFAULT]
// CONVERSION with its encodings and function, its owner and comment.
func (sc *Scripter) ScriptConversion(ctx context.Context, schema, name string) (string, error) {
	op := "script conversion " + pgsql.QualifiedName(schema, name)
	return scriptOf(ctx, sc.in(schema), func(ctx context.Context) (*Conversion, error) {
		return sc.db.ConversionByName(ctx, schema, name)
	}, func(c *Conversion) (string, error) {
		o := sc.opts
		cname := o.name(c.Schema, c.Name)
		if s, ok := o.member("conversion "+cname, c.Origin); ok {
			return s, nil
		}
		return o.script(op, o.drop("CONVERSION", cname), func(s *scriptText) error {
			kind := "CONVERSION "
			if c.Default {
				kind = "DEFAULT CONVERSION "
			}
			s.add("CREATE " + kind + cname + " FOR " + pgsql.QuoteLiteral(c.Source) + " TO " + pgsql.QuoteLiteral(c.Destination) +
				" FROM " + c.Function.QualifiedName())
			s.add(o.owner("CONVERSION", cname, c.Owner))
			s.add(o.comment("CONVERSION "+cname, c.Comment))
			return nil
		})
	})
}

// ScriptTransform scripts the transform of the type typ, by OID, for language:
// CREATE TRANSFORM with the functions it has, and its comment. It has no owner.
func (sc *Scripter) ScriptTransform(ctx context.Context, typ OID, language string) (string, error) {
	op := "script transform"
	return scriptOf(ctx, sc.in(""), func(ctx context.Context) (*Transform, error) {
		return sc.db.TransformByType(ctx, typ, language)
	}, func(t *Transform) (string, error) {
		o, sig := sc.opts, t.Signature()
		if s, ok := o.member("transform "+sig, t.Origin); ok {
			return s, nil
		}
		return o.script(op+" "+sig, o.drop("TRANSFORM", sig), func(s *scriptText) error {
			var with []string
			for _, f := range []struct {
				direction string
				name      ObjectName
			}{{"FROM", t.FromSQL}, {"TO", t.ToSQL}} {
				if f.name != (ObjectName{}) {
					with = append(with, f.direction+" SQL WITH FUNCTION "+f.name.QualifiedName()+"(internal)")
				}
			}
			s.add("CREATE " + o.orReplace() + "TRANSFORM " + sig + definitionList(with))
			s.add(o.comment("TRANSFORM "+sig, t.Comment))
			return nil
		})
	})
}

// ScriptPublication scripts the publication name: CREATE PUBLICATION with the
// tables and schemas it names and the options that are not the server's
// defaults, its owner and comment. A table is written ONLY, as pg_dump does:
// each descendant published with it is a member of its own.
func (sc *Scripter) ScriptPublication(ctx context.Context, name string) (string, error) {
	op := "script publication " + pgsql.QuoteIdent(name)
	type publication struct {
		*Publication
		tables, except []*PublicationTable
		schemas        []string
	}
	return scriptOf(ctx, sc.in(""), func(ctx context.Context) (*publication, error) {
		p, err := sc.db.PublicationByName(ctx, name)
		if err != nil {
			return nil, err
		}
		r := &publication{Publication: p}
		if r.tables, err = p.Tables(ctx); err != nil {
			return nil, err
		}
		if r.except, err = p.ExceptTables(ctx); err != nil {
			return nil, err
		}
		r.schemas, err = p.Schemas(ctx)
		return r, err
	}, func(p *publication) (string, error) {
		o, pname := sc.opts, p.QualifiedName()
		return o.script(op, o.drop("PUBLICATION", pname), func(s *scriptText) error {
			s.add("CREATE PUBLICATION " + pname + publicationMembers(p.Publication, p.tables, p.except, p.schemas) + publicationOptions(p.Publication))
			s.add(o.owner("PUBLICATION", pname, p.Owner))
			s.add(o.comment("PUBLICATION "+pname, p.Comment))
			return nil
		})
	})
}

// publicationMembers is CREATE PUBLICATION's FOR clause, on lines of its own;
// "" for a publication of nothing.
func publicationMembers(p *Publication, tables, except []*PublicationTable, schemas []string) string {
	var members []string
	if p.AllTables {
		members = append(members, allTables(except, nil, ""))
	}
	if p.AllSequences {
		members = append(members, "ALL SEQUENCES")
	}
	for _, t := range tables {
		members = append(members, t.member(pgsql.QualifiedName(t.Schema, t.Name)))
	}
	for _, s := range schemas {
		members = append(members, "TABLES IN SCHEMA "+pgsql.QuoteIdent(s))
	}
	if len(members) == 0 {
		return ""
	}
	return "\n    FOR " + strings.Join(members, ",\n        ")
}

// allTables is ALL TABLES with its EXCEPT clause; the table self, if any, is
// written name.
func allTables(except []*PublicationTable, self *PublicationTable, name string) string {
	if len(except) == 0 {
		return "ALL TABLES"
	}
	list := make([]string, len(except))
	for i, t := range except {
		list[i] = "TABLE ONLY " + pgsql.QualifiedName(t.Schema, t.Name)
		if self != nil && t.RelationOID == self.RelationOID {
			list[i] = "TABLE ONLY " + name
		}
	}
	return "ALL TABLES EXCEPT (" + strings.Join(list, ", ") + ")"
}

// restore is the statement that puts the table, dropped and created again as
// name, back in the publication: ADD for a member; for one of those EXCEPT
// leaves out, which nothing adds to, SET of the whole list.
func (m *tablePublication) restore(name string) string {
	if !m.pub.AllTables {
		return "ALTER PUBLICATION " + m.pub.QualifiedName() + " ADD " + m.member(name)
	}
	s := "ALTER PUBLICATION " + m.pub.QualifiedName() + " SET " + allTables(m.except, m.PublicationTable, name)
	if m.pub.AllSequences {
		s += ", ALL SEQUENCES"
	}
	return s
}

// member is the table, written name, as CREATE and ALTER PUBLICATION take it.
func (t *PublicationTable) member(name string) string {
	m := "TABLE ONLY " + name
	if len(t.Columns) > 0 {
		m += " (" + identList(t.Columns) + ")"
	}
	if t.RowFilter != "" {
		m += " WHERE (" + t.RowFilter + ")"
	}
	return m
}

// publicationOptions is CREATE PUBLICATION's WITH clause: the options whose
// value is not the server's default; "" when all are.
func publicationOptions(p *Publication) string {
	var opts []string
	if !p.Insert || !p.Update || !p.Delete || !p.Truncate {
		var ops []string
		for _, op := range []struct {
			on   bool
			name string
		}{{p.Insert, "insert"}, {p.Update, "update"}, {p.Delete, "delete"}, {p.Truncate, "truncate"}} {
			if op.on {
				ops = append(ops, op.name)
			}
		}
		opts = append(opts, "publish = "+pgsql.QuoteLiteral(strings.Join(ops, ", ")))
	}
	if p.ViaRoot {
		opts = append(opts, "publish_via_partition_root = true")
	}
	if p.GeneratedColumns != "" && p.GeneratedColumns != "none" {
		opts = append(opts, "publish_generated_columns = "+p.GeneratedColumns)
	}
	if len(opts) == 0 {
		return ""
	}
	return "\n    WITH (" + strings.Join(opts, ", ") + ")"
}
