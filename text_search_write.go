package pgmo

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Text search writes
// ============================================================
//
// text_search_write.go is CREATE, ALTER, DROP and COMMENT ON TEXT SEARCH
// PARSER, TEMPLATE, DICTIONARY and CONFIGURATION. A parser and a template
// have no owner and take a superuser; a dictionary and a configuration take
// CREATE on their schema to create and their ownership to change, left to
// the server (42501).

// CreateTextSearchParserRequest describes a new text search parser: its
// functions, each with its schema. Headline alone may be zero.
type CreateTextSearchParserRequest struct {
	Schema, Name string

	Start, Token, End, LexTypes ObjectName
	Headline                    ObjectName
}

// CreateTextSearchParser creates the parser req describes, and returns it
// read back from the catalog — or, under Scripting(ctx), the
// TextSearchParserRef handle. It needs superuser.
func (d *Database) CreateTextSearchParser(ctx context.Context, req CreateTextSearchParserRequest) (*TextSearchParser, error) {
	p := d.TextSearchParserRef(req.Schema, req.Name)
	if err := createTextSearch(ctx, p.ddl, func() ([]string, error) {
		return functionClauses(" = ", []functionClause{{"START", req.Start, true}, {"GETTOKEN", req.Token, true},
			{"END", req.End, true}, {"LEXTYPES", req.LexTypes, true}, {"HEADLINE", req.Headline, false}})
	}); err != nil {
		return nil, err
	}
	return createdObject(ctx, p, func() (*TextSearchParser, error) {
		return d.TextSearchParserByName(ctx, req.Schema, req.Name)
	})
}

// createTextSearch runs CREATE TEXT SEARCH … name (options). options has no
// prefix on its refusal.
func createTextSearch(ctx context.Context, ddl ddlOf, options func() ([]string, error)) error {
	o, err := ddl("create")
	if err != nil {
		return err
	}
	opts, err := options()
	if err != nil {
		return fmt.Errorf("pgmo: %s: %w", o.op("create"), err)
	}
	return o.do(ctx, "create", "CREATE "+o.keyword+" "+o.name+" ("+strings.Join(opts, ", ")+")")
}

func (p *TextSearchParser) ddl(verb string) (ddlObject, error) {
	return p.db.qualified(verb, "TEXT SEARCH PARSER", p.Schema, p.Name)
}

// Drop drops the parser, with CASCADE when opts.Cascade.
func (p *TextSearchParser) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, p.ddl, opts)
}

// Rename renames the parser, mirrored onto Name (not under WithScript).
func (p *TextSearchParser) Rename(ctx context.Context, newName string) error {
	return renameObject(ctx, p.ddl, newName, &p.Name)
}

// SetSchema moves the parser to schema, mirrored onto Schema (not under
// WithScript).
func (p *TextSearchParser) SetSchema(ctx context.Context, schema string) error {
	return moveObject(ctx, p.ddl, schema, &p.Schema)
}

// SetComment sets the parser's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (p *TextSearchParser) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, p.ddl, text, &p.Comment)
}

// CreateTextSearchTemplateRequest describes a new text search template: its
// functions, each with its schema. Init may be zero.
type CreateTextSearchTemplateRequest struct {
	Schema, Name string

	Init, Lexize ObjectName
}

// CreateTextSearchTemplate creates the template req describes, and returns
// it read back from the catalog — or, under Scripting(ctx), the
// TextSearchTemplateRef handle. It needs superuser.
func (d *Database) CreateTextSearchTemplate(ctx context.Context, req CreateTextSearchTemplateRequest) (*TextSearchTemplate, error) {
	t := d.TextSearchTemplateRef(req.Schema, req.Name)
	if err := createTextSearch(ctx, t.ddl, func() ([]string, error) {
		return functionClauses(" = ", []functionClause{{"INIT", req.Init, false}, {"LEXIZE", req.Lexize, true}})
	}); err != nil {
		return nil, err
	}
	return createdObject(ctx, t, func() (*TextSearchTemplate, error) {
		return d.TextSearchTemplateByName(ctx, req.Schema, req.Name)
	})
}

func (t *TextSearchTemplate) ddl(verb string) (ddlObject, error) {
	return t.db.qualified(verb, "TEXT SEARCH TEMPLATE", t.Schema, t.Name)
}

// Drop drops the template, with CASCADE when opts.Cascade.
func (t *TextSearchTemplate) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, t.ddl, opts)
}

// Rename renames the template, mirrored onto Name (not under WithScript).
func (t *TextSearchTemplate) Rename(ctx context.Context, newName string) error {
	return renameObject(ctx, t.ddl, newName, &t.Name)
}

// SetSchema moves the template to schema, mirrored onto Schema (not under
// WithScript).
func (t *TextSearchTemplate) SetSchema(ctx context.Context, schema string) error {
	return moveObject(ctx, t.ddl, schema, &t.Schema)
}

// SetComment sets the template's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (t *TextSearchTemplate) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, t.ddl, text, &t.Comment)
}

// CreateTextSearchDictionaryRequest describes a new text search dictionary.
type CreateTextSearchDictionaryRequest struct {
	Schema, Name string

	// Template is the template it instantiates, Options what the template
	// takes ("stopwords", "language").
	Template ObjectName
	Options  []ParameterSetting
}

// dictionaryOptions are options as CREATE and ALTER TEXT SEARCH DICTIONARY
// list them. "template" is refused: the server would read it as TEMPLATE.
func dictionaryOptions(options []ParameterSetting, reset ...string) ([]string, error) {
	if err := checkOptionNames(options, reset...); err != nil {
		return nil, err
	}
	var out []string
	for _, p := range options {
		out = append(out, pgsql.QuoteIdent(p.Name)+" = "+pgsql.QuoteLiteral(p.Value))
	}
	for _, n := range reset {
		out = append(out, pgsql.QuoteIdent(n))
	}
	if slices.Contains(slices.Collect(settingNames(options)), "template") || slices.Contains(reset, "template") {
		return nil, invalidf("template is no option: it is fixed when the dictionary is created")
	}
	return out, nil
}

// CreateTextSearchDictionary creates the dictionary req describes, and
// returns it read back from the catalog — or, under Scripting(ctx), the
// TextSearchDictionaryRef handle. The template checks the options.
func (d *Database) CreateTextSearchDictionary(ctx context.Context, req CreateTextSearchDictionaryRequest) (*TextSearchDictionary, error) {
	dc := d.TextSearchDictionaryRef(req.Schema, req.Name)
	if err := createTextSearch(ctx, dc.ddl, func() ([]string, error) {
		if err := checkQualified("template", req.Template.Schema, req.Template.Name); err != nil {
			return nil, err
		}
		opts, err := dictionaryOptions(req.Options)
		return append([]string{"TEMPLATE = " + req.Template.QualifiedName()}, opts...), err
	}); err != nil {
		return nil, err
	}
	return createdObject(ctx, dc, func() (*TextSearchDictionary, error) {
		return d.TextSearchDictionaryByName(ctx, req.Schema, req.Name)
	})
}

// AlterOptions sets the dictionary's options set and removes those named by
// reset (ALTER TEXT SEARCH DICTIONARY) in one statement; none of either
// sends nothing. A session that has used the dictionary sees the change too.
// Options is not mirrored: read the dictionary again.
func (dc *TextSearchDictionary) AlterOptions(ctx context.Context, set []ParameterSetting, reset ...string) error {
	return alterObject(ctx, dc.ddl, func() (string, error) {
		opts, err := dictionaryOptions(set, reset...)
		if err != nil || len(opts) == 0 {
			return "", err
		}
		return " (" + strings.Join(opts, ", ") + ")", nil
	})
}

func (dc *TextSearchDictionary) ddl(verb string) (ddlObject, error) {
	return dc.db.qualified(verb, "TEXT SEARCH DICTIONARY", dc.Schema, dc.Name)
}

// Drop drops the dictionary, with CASCADE when opts.Cascade.
func (dc *TextSearchDictionary) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, dc.ddl, opts)
}

// Rename renames the dictionary, mirrored onto Name (not under WithScript).
func (dc *TextSearchDictionary) Rename(ctx context.Context, newName string) error {
	return renameObject(ctx, dc.ddl, newName, &dc.Name)
}

// SetSchema moves the dictionary to schema, mirrored onto Schema (not under
// WithScript).
func (dc *TextSearchDictionary) SetSchema(ctx context.Context, schema string) error {
	return moveObject(ctx, dc.ddl, schema, &dc.Schema)
}

// SetOwner makes role the dictionary's owner, mirrored onto Owner (not under
// WithScript).
func (dc *TextSearchDictionary) SetOwner(ctx context.Context, role string) error {
	return ownObject(ctx, dc.ddl, role, &dc.Owner)
}

// SetComment sets the dictionary's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (dc *TextSearchDictionary) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, dc.ddl, text, &dc.Comment)
}

// CreateTextSearchConfigurationRequest describes a new text search
// configuration: one with no mapping on Parser, or a copy of Copy with its
// mappings. Exactly one of the two is given.
type CreateTextSearchConfigurationRequest struct {
	Schema, Name string

	Parser ObjectName
	Copy   ObjectName
}

// CreateTextSearchConfiguration creates the configuration req describes, and
// returns it read back from the catalog — or, under Scripting(ctx), the
// TextSearchConfigurationRef handle.
func (d *Database) CreateTextSearchConfiguration(ctx context.Context, req CreateTextSearchConfigurationRequest) (*TextSearchConfiguration, error) {
	c := d.TextSearchConfigurationRef(req.Schema, req.Name)
	if err := createTextSearch(ctx, c.ddl, func() ([]string, error) {
		if (req.Parser == ObjectName{}) == (req.Copy == ObjectName{}) {
			return nil, invalidf("a configuration takes a parser or one to copy")
		}
		keyword, from := "PARSER", req.Parser
		if from == (ObjectName{}) {
			keyword, from = "COPY", req.Copy
		}
		if err := checkQualified(keywordLabel(keyword), from.Schema, from.Name); err != nil {
			return nil, err
		}
		return []string{keyword + " = " + from.QualifiedName()}, nil
	}); err != nil {
		return nil, err
	}
	return createdObject(ctx, c, func() (*TextSearchConfiguration, error) {
		return d.TextSearchConfigurationByName(ctx, req.Schema, req.Name)
	})
}

// mapping is ALTER TEXT SEARCH CONFIGURATION … <verb> MAPPING FOR tokens
// [WITH dictionaries].
func (c *TextSearchConfiguration) mapping(ctx context.Context, verb string, tokenTypes []string, with bool, dictionaries []ObjectName) error {
	return alterObject(ctx, c.ddl, func() (string, error) {
		if len(tokenTypes) == 0 {
			return "", invalidf("no token type")
		}
		if err := requireNames("the token types", tokenTypes); err != nil {
			return "", err
		}
		act := " " + verb + " MAPPING FOR " + identList(tokenTypes)
		if !with {
			return act, nil
		}
		if len(dictionaries) == 0 {
			return "", invalidf("no dictionary")
		}
		names := make([]string, len(dictionaries))
		for i, n := range dictionaries {
			if err := checkQualified("dictionary", n.Schema, n.Name); err != nil {
				return "", err
			}
			names[i] = n.QualifiedName()
		}
		return act + " WITH " + strings.Join(names, ", "), nil
	})
}

// AddMapping maps tokenTypes, which the configuration does not map yet, to
// dictionaries in the order tried (ADD MAPPING). Mappings is not mirrored by
// this or the next three: read the configuration again.
func (c *TextSearchConfiguration) AddMapping(ctx context.Context, tokenTypes []string, dictionaries ...ObjectName) error {
	return c.mapping(ctx, "ADD", tokenTypes, true, dictionaries)
}

// AlterMapping replaces the dictionaries of tokenTypes (ALTER MAPPING FOR).
func (c *TextSearchConfiguration) AlterMapping(ctx context.Context, tokenTypes []string, dictionaries ...ObjectName) error {
	return c.mapping(ctx, "ALTER", tokenTypes, true, dictionaries)
}

// ReplaceDictionary puts the dictionary to wherever the configuration maps
// to from (ALTER MAPPING REPLACE).
func (c *TextSearchConfiguration) ReplaceDictionary(ctx context.Context, from, to ObjectName) error {
	return alterObject(ctx, c.ddl, func() (string, error) {
		for _, n := range []ObjectName{from, to} {
			if err := checkQualified("dictionary", n.Schema, n.Name); err != nil {
				return "", err
			}
		}
		return " ALTER MAPPING REPLACE " + from.QualifiedName() + " WITH " + to.QualifiedName(), nil
	})
}

// DropMapping unmaps tokenTypes (DROP MAPPING FOR): their tokens are then
// ignored.
func (c *TextSearchConfiguration) DropMapping(ctx context.Context, tokenTypes ...string) error {
	return c.mapping(ctx, "DROP", tokenTypes, false, nil)
}

func (c *TextSearchConfiguration) ddl(verb string) (ddlObject, error) {
	return c.db.qualified(verb, "TEXT SEARCH CONFIGURATION", c.Schema, c.Name)
}

// Drop drops the configuration, with CASCADE when opts.Cascade.
func (c *TextSearchConfiguration) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, c.ddl, opts)
}

// Rename renames the configuration, mirrored onto Name (not under WithScript).
func (c *TextSearchConfiguration) Rename(ctx context.Context, newName string) error {
	return renameObject(ctx, c.ddl, newName, &c.Name)
}

// SetSchema moves the configuration to schema, mirrored onto Schema (not under
// WithScript).
func (c *TextSearchConfiguration) SetSchema(ctx context.Context, schema string) error {
	return moveObject(ctx, c.ddl, schema, &c.Schema)
}

// SetOwner makes role the configuration's owner, mirrored onto Owner (not under
// WithScript).
func (c *TextSearchConfiguration) SetOwner(ctx context.Context, role string) error {
	return ownObject(ctx, c.ddl, role, &c.Owner)
}

// SetComment sets the configuration's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (c *TextSearchConfiguration) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, c.ddl, text, &c.Comment)
}
