package pgmo

import (
	"context"
	"fmt"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Collation writes
// ============================================================
//
// collation_write.go is CREATE COLLATION (from a provider's locale, or a copy
// of another collation), ALTER COLLATION … REFRESH VERSION / RENAME TO /
// OWNER TO / SET SCHEMA, DROP COLLATION and COMMENT ON COLLATION. Creating
// one needs CREATE on its schema, the rest its ownership, left to the server
// (42501).

// CreateCollationRequest describes a new collation: a copy of From, or one
// of Provider's.
type CreateCollationRequest struct {
	Schema, Name string

	// From is the collation to copy (FROM); every field below is then zero.
	From ObjectName

	// Provider is libc, icu, or from PostgreSQL 17 builtin; "" is libc.
	Provider LocaleProvider

	// Locale is the provider's locale ("en-US", "C.UTF-8"). Collate and
	// CType are libc's two locales where they differ, instead of Locale.
	Locale         string
	Collate, CType string

	// Nondeterministic is DETERMINISTIC = false, ICU's alone: strings of
	// different bytes may compare equal.
	Nondeterministic bool

	// ICURules are ICU's tailoring rules (RULES, PostgreSQL 16).
	ICURules string
}

// createCollationStatement is req's CREATE COLLATION on a server at num, or
// its refusal. No prefix: the caller names the operation.
func createCollationStatement(num int, req CreateCollationRequest) (string, error) {
	head := "CREATE COLLATION " + pgsql.QualifiedName(req.Schema, req.Name)
	c := Collation{Provider: req.Provider, Locale: req.Locale, Collate: req.Collate, CType: req.CType,
		Deterministic: !req.Nondeterministic, ICURules: req.ICURules}
	if req.From != (ObjectName{}) {
		if req != (CreateCollationRequest{Schema: req.Schema, Name: req.Name, From: req.From}) {
			return "", invalidf("a copy of a collation takes no option of its own")
		}
		if err := checkQualified("copy of collation", req.From.Schema, req.From.Name); err != nil {
			return "", err
		}
		return head + " FROM " + req.From.QualifiedName(), nil
	}
	if c.Provider == "" {
		c.Provider = LocaleProviderLibc
	}
	switch c.Provider {
	case LocaleProviderLibc:
		switch {
		case c.Locale != "" && (c.Collate != "" || c.CType != ""):
			return "", invalidf("LOCALE excludes LC_COLLATE and LC_CTYPE")
		case c.Locale != "":
			c.Collate, c.CType = c.Locale, c.Locale
		case c.Collate == "" || c.CType == "":
			return "", invalidf("no locale (Locale, or both Collate and CType)")
		}
	default:
		if c.Collate != "" || c.CType != "" {
			return "", invalidf("LC_COLLATE and LC_CTYPE are libc's; the %s provider takes a locale", c.Provider)
		}
		if c.Locale == "" {
			return "", invalidf("no locale")
		}
	}
	switch {
	case c.Provider != LocaleProviderICU && (req.Nondeterministic || req.ICURules != ""):
		return "", invalidf("a nondeterministic collation and ICU rules need the icu provider")
	case c.Provider == LocaleProviderBuiltin && before(num, PostgreSQL17):
		return "", refusalf(ErrUnsupportedVersion, "the builtin locale provider needs %s or later; the server is %s", PostgreSQL17, ServerVersion(num))
	case c.ICURules != "" && before(num, PostgreSQL16):
		return "", refusalf(ErrUnsupportedVersion, "ICU rules need %s or later; the server is %s", PostgreSQL16, ServerVersion(num))
	}
	opts, err := collationOptions(&c)
	if err != nil {
		return "", err
	}
	return head + " (" + strings.Join(opts, ", ") + ")", nil
}

// CreateCollation creates the collation req describes, and returns it read
// back from the catalog — or, under Scripting(ctx), the CollationRef handle.
func (d *Database) CreateCollation(ctx context.Context, req CreateCollationRequest) (*Collation, error) {
	if err := requireQualified("create collation", req.Schema, req.Name); err != nil {
		return nil, err
	}
	op := "create collation " + pgsql.QualifiedName(req.Schema, req.Name)
	stmt, err := createCollationStatement(int(d.server.version), req)
	if err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	if err := d.exec(ctx, stmt); err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return createdObject(ctx, d.CollationRef(req.Schema, req.Name), func() (*Collation, error) {
		return d.CollationByName(ctx, req.Schema, req.Name)
	})
}

// RefreshVersion records the provider's present version of the collation
// (ALTER COLLATION … REFRESH VERSION), which silences the server's mismatch
// warning: rebuild the indexes that use it first. Version is not mirrored:
// read the collation again.
func (c *Collation) RefreshVersion(ctx context.Context) error {
	return alterObject(ctx, c.ddl, func() (string, error) { return " REFRESH VERSION", nil })
}

func (c *Collation) ddl(verb string) (ddlObject, error) {
	return c.db.qualified(verb, "COLLATION", c.Schema, c.Name)
}

// Drop drops the collation, with CASCADE when opts.Cascade.
func (c *Collation) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, c.ddl, opts)
}

// Rename renames the collation, mirrored onto Name (not under WithScript).
func (c *Collation) Rename(ctx context.Context, newName string) error {
	return renameObject(ctx, c.ddl, newName, &c.Name)
}

// SetSchema moves the collation to schema, mirrored onto Schema (not under
// WithScript).
func (c *Collation) SetSchema(ctx context.Context, schema string) error {
	return moveObject(ctx, c.ddl, schema, &c.Schema)
}

// SetOwner makes role the collation's owner, mirrored onto Owner (not under
// WithScript).
func (c *Collation) SetOwner(ctx context.Context, role string) error {
	return ownObject(ctx, c.ddl, role, &c.Owner)
}

// SetComment sets the collation's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (c *Collation) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, c.ddl, text, &c.Comment)
}
