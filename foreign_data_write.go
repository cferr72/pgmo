package pgmo

import (
	"context"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Foreign data writes
// ============================================================
//
// foreign_data_write.go is the drops, renames and moves of the foreign
// data families: DROP FOREIGN DATA WRAPPER, DROP SERVER and DROP FOREIGN
// TABLE (CASCADE opt-in), DROP USER MAPPING, ALTER FOREIGN DATA WRAPPER /
// SERVER … RENAME TO, ALTER FOREIGN TABLE … RENAME TO / SET SCHEMA. Each
// needs the object's ownership (a user mapping's: the server's, or being
// its role with USAGE on the server), left to the server (42501). A foreign table's columns and constraints are altered
// through TableRef: ALTER TABLE takes a foreign table for them.
// CREATE/ALTER of wrappers, servers, user mappings and foreign tables are
// not written yet (OPEN-THREADS.md § Foreign data).

func (w *ForeignDataWrapper) ddl(verb string) (ddlObject, error) {
	if w.Name == "" {
		return ddlObject{}, invalidf("pgmo: %s foreign data wrapper: no name", verb)
	}
	return ddlObject{keyword: "FOREIGN DATA WRAPPER", name: pgsql.QuoteIdent(w.Name), run: w.db.exec}, nil
}

// Drop drops the wrapper (DROP FOREIGN DATA WRAPPER), with CASCADE when
// opts.Cascade — which drops its foreign servers, their user mappings and
// foreign tables. Without it a wrapper with a server is refused (2BP01).
func (w *ForeignDataWrapper) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, w.ddl, opts)
}

// Rename renames the wrapper (ALTER FOREIGN DATA WRAPPER … RENAME TO),
// mirrored onto Name (not under WithScript).
func (w *ForeignDataWrapper) Rename(ctx context.Context, newName string) error {
	return renameObject(ctx, w.ddl, newName, &w.Name)
}

func (s *ForeignServer) ddl(verb string) (ddlObject, error) {
	if s.Name == "" {
		return ddlObject{}, invalidf("pgmo: %s foreign server: no name", verb)
	}
	return ddlObject{keyword: "SERVER", name: pgsql.QuoteIdent(s.Name), run: s.db.exec}, nil
}

// Drop drops the foreign server (DROP SERVER), with CASCADE when
// opts.Cascade — which drops its user mappings and foreign tables, and the
// views over those. Without it a server with either is refused (2BP01).
func (s *ForeignServer) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, s.ddl, opts)
}

// Rename renames the foreign server (ALTER SERVER … RENAME TO), mirrored
// onto Name (not under WithScript).
func (s *ForeignServer) Rename(ctx context.Context, newName string) error {
	return renameObject(ctx, s.ddl, newName, &s.Name)
}

func (m *UserMapping) ddl(verb string) (ddlObject, error) {
	if m.Server == "" {
		return ddlObject{}, invalidf("pgmo: %s user mapping: no server", verb)
	}
	return ddlObject{keyword: "USER MAPPING", name: m.Signature(), run: m.db.exec}, nil
}

// Drop drops the user mapping (DROP USER MAPPING FOR … SERVER …). Nothing
// depends on a mapping, so it takes no DropOptions; a role left with no
// mapping of its own falls back on PUBLIC's, if the server has one.
func (m *UserMapping) Drop(ctx context.Context) error {
	return dropObject(ctx, m.ddl, DropOptions{})
}

func (t *ForeignTable) ddl(verb string) (ddlObject, error) {
	return t.db.qualified(verb, "FOREIGN TABLE", t.Schema, t.Name)
}

// Drop drops the foreign table (DROP FOREIGN TABLE), with CASCADE when
// opts.Cascade — which drops the views over it. The remote data is not
// touched.
func (t *ForeignTable) Drop(ctx context.Context, opts DropOptions) error {
	return dropObject(ctx, t.ddl, opts)
}

// Rename renames the foreign table (ALTER FOREIGN TABLE … RENAME TO),
// mirrored onto Name (not under WithScript).
func (t *ForeignTable) Rename(ctx context.Context, newName string) error {
	return renameObject(ctx, t.ddl, newName, &t.Name)
}

// SetSchema moves the foreign table to schema (ALTER FOREIGN TABLE … SET
// SCHEMA), mirrored onto Schema (not under WithScript).
func (t *ForeignTable) SetSchema(ctx context.Context, schema string) error {
	return moveObject(ctx, t.ddl, schema, &t.Schema)
}
