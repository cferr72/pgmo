package pgmo

import (
	"context"
	"fmt"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Procedural language writes
// ============================================================
//
// language_write.go is CREATE [OR REPLACE] [TRUSTED] LANGUAGE, ALTER LANGUAGE
// … RENAME TO / OWNER TO, DROP LANGUAGE and COMMENT ON LANGUAGE. A language
// usually comes with its extension (CreateExtension); this makes one from
// handler functions that are there already.

// CreateLanguageRequest describes a new procedural language.
type CreateLanguageRequest struct {
	Name string

	OrReplace bool // OR REPLACE
	Trusted   bool // TRUSTED: a role without superuser may be granted it

	// Handler is the call handler, required; Inline runs DO blocks and
	// Validator checks a function's body, zero for none. Each needs its
	// schema.
	Handler, Inline, Validator ObjectName
}

// CreateLanguage creates the language req describes, and returns it read
// back from the catalog — or, under Scripting(ctx), the LanguageRef handle.
// It needs superuser.
func (d *Database) CreateLanguage(ctx context.Context, req CreateLanguageRequest) (*Language, error) {
	if req.Name == "" {
		return nil, invalidf("pgmo: create language: no name")
	}
	op := "create language " + pgsql.QuoteIdent(req.Name)
	stmt := "CREATE "
	if req.OrReplace {
		stmt += "OR REPLACE "
	}
	if req.Trusted {
		stmt += "TRUSTED "
	}
	stmt += "LANGUAGE " + pgsql.QuoteIdent(req.Name)
	funcs, err := functionClauses(" ", []functionClause{{"HANDLER", req.Handler, true}, {"INLINE", req.Inline, false}, {"VALIDATOR", req.Validator, false}})
	if err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	if err := d.exec(ctx, stmt+" "+strings.Join(funcs, " ")); err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return createdObject(ctx, d.LanguageRef(req.Name), func() (*Language, error) {
		return d.LanguageByName(ctx, req.Name)
	})
}

// functionClause is one function a CREATE names by keyword.
type functionClause struct {
	keyword  string
	function ObjectName
	required bool
}

// functionClauses are the clauses naming a function, sep between the keyword
// and the name, or the refusal of one missing or without its schema. No
// prefix.
func functionClauses(sep string, clauses []functionClause) ([]string, error) {
	var out []string
	for _, c := range clauses {
		if c.function == (ObjectName{}) && !c.required {
			continue
		}
		if err := checkQualified(keywordLabel(c.keyword)+" function", c.function.Schema, c.function.Name); err != nil {
			return nil, err
		}
		out = append(out, c.keyword+sep+c.function.QualifiedName())
	}
	return out, nil
}

func (l *Language) ddl(verb string) (ddlObject, error) {
	if l.Name == "" {
		return ddlObject{}, invalidf("pgmo: %s language: no name", verb)
	}
	return ddlObject{keyword: "LANGUAGE", name: pgsql.QuoteIdent(l.Name), run: l.db.exec}, nil
}

// Drop drops the language, with CASCADE when opts.Cascade.
func (l *Language) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, l.ddl, opts)
}

// Rename renames the language, mirrored onto Name (not under WithScript).
func (l *Language) Rename(ctx context.Context, newName string) error {
	return renameObject(ctx, l.ddl, newName, &l.Name)
}

// SetOwner makes role the language's owner, mirrored onto Owner (not under
// WithScript).
func (l *Language) SetOwner(ctx context.Context, role string) error {
	return ownObject(ctx, l.ddl, role, &l.Owner)
}

// SetComment sets the language's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (l *Language) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, l.ddl, text, &l.Comment)
}
