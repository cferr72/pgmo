package pgmo

import (
	"context"
	"fmt"
	"iter"
	"slices"
	"strings"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Foreign data writes
// ============================================================
//
// foreign_data_write.go is the writes of the foreign data families: CREATE,
// ALTER, OWNER TO, RENAME TO, DROP (CASCADE opt-in) and COMMENT ON of a
// foreign data wrapper, a server and a foreign table, a foreign table's SET
// SCHEMA; CREATE, ALTER and DROP USER MAPPING; IMPORT FOREIGN SCHEMA. Who
// may is left to the server (42501): a wrapper takes a superuser, a server
// USAGE on its wrapper to create and its ownership to alter, a user mapping
// the server's ownership, or being its role with USAGE on the server. A
// foreign table's columns and constraints are altered through TableRef:
// ALTER TABLE takes a foreign table for them.
//
// Every object carries OPTIONS, which its wrapper's validator checks. The
// server refuses to ADD one that is there (42710), and to SET or DROP one
// that is not (42704), so OptionChanges says which is meant.
//
// A user mapping's password is sent as it is: the wrapper presents it to
// the remote side, so there is no verifier to send in its place, and the
// server's log holds it under log_statement = ddl. It is never captured or
// observed (IsSecretOption).

// OptionChanges are the changes ALTER … OPTIONS (…) makes to the options of
// a foreign data object. The zero value changes nothing.
type OptionChanges struct {
	Add  []ParameterSetting // options the object does not have
	Set  []ParameterSetting // new values of options it has
	Drop []string           // names of options it has
}

func (c OptionChanges) empty() bool { return len(c.Add)+len(c.Set)+len(c.Drop) == 0 }

// clause is " OPTIONS (DROP …, SET …, ADD …)", "" for no change, each value
// written by value. No prefix: the caller names the operation.
func (c OptionChanges) clause(value func(ParameterSetting) string) (string, error) {
	if c.empty() {
		return "", nil
	}
	if err := checkOptionNames(slices.Concat(c.Add, c.Set), c.Drop...); err != nil {
		return "", err
	}
	var parts []string
	for _, n := range c.Drop {
		parts = append(parts, "DROP "+pgsql.QuoteIdent(n))
	}
	for _, p := range c.Set {
		parts = append(parts, "SET "+pgsql.QuoteIdent(p.Name)+" "+value(p))
	}
	for _, p := range c.Add {
		parts = append(parts, "ADD "+pgsql.QuoteIdent(p.Name)+" "+value(p))
	}
	return " OPTIONS (" + strings.Join(parts, ", ") + ")", nil
}

// checkOptionNames refuses an option with no name, one holding "=" (stored
// as "name=value", it would read back as another), and one named twice.
func checkOptionNames(options []ParameterSetting, more ...string) error {
	seen := map[string]bool{}
	for _, n := range append(slices.Collect(settingNames(options)), more...) {
		switch {
		case n == "":
			return invalidf("an option with no name")
		case strings.Contains(n, "="):
			return invalidf("option %q: a name cannot hold =", n)
		case seen[n]:
			return invalidf("option %q is given twice", n)
		}
		seen[n] = true
	}
	return nil
}

func settingNames(options []ParameterSetting) iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, p := range options {
			if !yield(p.Name) {
				return
			}
		}
	}
}

// createOptions is a CREATE's " OPTIONS (…)", "" for none.
func createOptions(options []ParameterSetting) (string, error) {
	if len(options) == 0 {
		return "", nil
	}
	if err := checkOptionNames(options); err != nil {
		return "", err
	}
	return " OPTIONS " + genericOptions(options), nil
}

// optionLiteral writes an option's value as a literal; shownOptionLiteral
// writes a secret's as PasswordPlaceholder, bare.
func optionLiteral(p ParameterSetting) string { return pgsql.QuoteLiteral(p.Value) }

func shownOptionLiteral(p ParameterSetting) string {
	if IsSecretOption(p.Name) {
		return PasswordPlaceholder
	}
	return optionLiteral(p)
}

// IsSecretOption reports whether a user mapping's option name holds a
// secret, which a script writes as PasswordPlaceholder and a caller should
// not show: password (postgres_fdw's, and most wrappers'), sslpassword, any
// name ending so. PostgreSQL does not say which options are secret.
func IsSecretOption(name string) bool { return strings.HasSuffix(name, "password") }

// ------------------------------------------------------------
// Foreign data wrappers
// ------------------------------------------------------------

// CreateForeignDataWrapperRequest describes a new foreign data wrapper. One
// an extension brings (postgres_fdw, file_fdw) is made by CreateExtension.
type CreateForeignDataWrapperRequest struct {
	Name string

	// Handler, Validator and Connection are the wrapper's functions, as
	// ForeignDataWrapper's; zero for none. Each named needs its schema.
	// Connection is PostgreSQL 19's.
	Handler, Validator, Connection ObjectName

	Options []ParameterSetting
}

// wrapperFunction is a wrapper's function clause: " HANDLER app.f", or " NO
// HANDLER" for the zero name. No prefix.
func wrapperFunction(num int, keyword string, f ObjectName) (string, error) {
	if keyword == "CONNECTION" && before(num, PostgreSQL19) {
		return "", refusalf(ErrUnsupportedVersion, "a wrapper's CONNECTION function needs %s or later; the server is %s", PostgreSQL19, ServerVersion(num))
	}
	if f == (ObjectName{}) {
		return " NO " + keyword, nil
	}
	if err := checkQualified(keywordLabel(keyword)+" function", f.Schema, f.Name); err != nil {
		return "", err
	}
	return " " + keyword + " " + f.QualifiedName(), nil
}

// CreateForeignDataWrapper creates the wrapper req describes, and returns it
// read back from the catalog — or, under Scripting(ctx), the
// ForeignDataWrapperRef handle. It needs superuser.
func (d *Database) CreateForeignDataWrapper(ctx context.Context, req CreateForeignDataWrapperRequest) (*ForeignDataWrapper, error) {
	if req.Name == "" {
		return nil, invalidf("pgmo: create foreign data wrapper: no name")
	}
	op := "create foreign data wrapper " + pgsql.QuoteIdent(req.Name)
	stmt := "CREATE FOREIGN DATA WRAPPER " + pgsql.QuoteIdent(req.Name)
	for _, f := range []struct {
		keyword string
		name    ObjectName
	}{{"HANDLER", req.Handler}, {"VALIDATOR", req.Validator}, {"CONNECTION", req.Connection}} {
		if f.name == (ObjectName{}) {
			continue
		}
		clause, err := wrapperFunction(int(d.server.version), f.keyword, f.name)
		if err != nil {
			return nil, fmt.Errorf("pgmo: %s: %w", op, err)
		}
		stmt += clause
	}
	opts, err := createOptions(req.Options)
	if err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	if err := d.exec(ctx, stmt+opts); err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return createdObject(ctx, d.ForeignDataWrapperRef(req.Name), func() (*ForeignDataWrapper, error) {
		return d.ForeignDataWrapperByName(ctx, req.Name)
	})
}

// ForeignDataWrapperChanges are the changes Alter makes; the zero value
// changes nothing.
type ForeignDataWrapperChanges struct {
	// Handler, Validator and Connection (PostgreSQL 19) replace the
	// wrapper's functions; a pointer to the zero ObjectName removes one (NO
	// HANDLER). The server warns that what depends on the wrapper may
	// change with them.
	Handler, Validator, Connection *ObjectName

	Options OptionChanges
}

// Alter changes the wrapper (ALTER FOREIGN DATA WRAPPER) in one statement;
// no change sends nothing. It needs superuser. Nothing is mirrored: read the
// wrapper again.
func (w *ForeignDataWrapper) Alter(ctx context.Context, c ForeignDataWrapperChanges) error {
	return alterObject(ctx, w.ddl, func() (string, error) {
		var act string
		for _, f := range []struct {
			keyword string
			name    *ObjectName
		}{{"HANDLER", c.Handler}, {"VALIDATOR", c.Validator}, {"CONNECTION", c.Connection}} {
			if f.name == nil {
				continue
			}
			clause, err := wrapperFunction(int(w.db.server.version), f.keyword, *f.name)
			if err != nil {
				return "", err
			}
			act += clause
		}
		opts, err := c.Options.clause(optionLiteral)
		return act + opts, err
	})
}

// SetOwner makes role the wrapper's owner, mirrored onto Owner (not under
// WithScript). The server takes a superuser alone as one.
func (w *ForeignDataWrapper) SetOwner(ctx context.Context, role string) error {
	return ownObject(ctx, w.ddl, role, &w.Owner)
}

// SetComment sets the wrapper's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (w *ForeignDataWrapper) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, w.ddl, text, &w.Comment)
}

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

// ------------------------------------------------------------
// Foreign servers
// ------------------------------------------------------------

// CreateForeignServerRequest describes a new foreign server.
type CreateForeignServerRequest struct {
	Name string

	// Wrapper is the foreign data wrapper it is reached through.
	Wrapper string

	// Type and Version are TYPE and VERSION, free text the wrapper may
	// read; "" for none. The type cannot be changed afterwards.
	Type, Version string

	// Options are for postgres_fdw its host, port and dbname. Every role
	// reads them: a secret belongs in a user mapping.
	Options []ParameterSetting
}

// CreateForeignServer creates the server req describes (CREATE SERVER), and
// returns it read back from the catalog — or, under Scripting(ctx), the
// ForeignServerRef handle. It needs USAGE on the wrapper, and connects to
// nothing.
func (d *Database) CreateForeignServer(ctx context.Context, req CreateForeignServerRequest) (*ForeignServer, error) {
	if req.Name == "" {
		return nil, invalidf("pgmo: create server: no name")
	}
	op := "create server " + pgsql.QuoteIdent(req.Name)
	if req.Wrapper == "" {
		return nil, invalidf("pgmo: %s: no foreign data wrapper", op)
	}
	opts, err := createOptions(req.Options)
	if err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	stmt := "CREATE SERVER " + pgsql.QuoteIdent(req.Name)
	if req.Type != "" {
		stmt += " TYPE " + pgsql.QuoteLiteral(req.Type)
	}
	if req.Version != "" {
		stmt += " VERSION " + pgsql.QuoteLiteral(req.Version)
	}
	stmt += " FOREIGN DATA WRAPPER " + pgsql.QuoteIdent(req.Wrapper) + opts
	if err := d.exec(ctx, stmt); err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return createdObject(ctx, d.ForeignServerRef(req.Name), func() (*ForeignServer, error) {
		return d.ForeignServerByName(ctx, req.Name)
	})
}

// ForeignServerChanges are the changes Alter makes; the zero value changes
// nothing. A server's type and wrapper are fixed when it is created.
type ForeignServerChanges struct {
	Version *string // "" removes it (VERSION NULL)
	Options OptionChanges
}

// Alter changes the server (ALTER SERVER) in one statement; no change sends
// nothing. Version is mirrored (not under WithScript); Options is not: read
// the server again.
func (s *ForeignServer) Alter(ctx context.Context, c ForeignServerChanges) error {
	err := alterObject(ctx, s.ddl, func() (string, error) {
		var act string
		if c.Version != nil {
			act = " VERSION NULL"
			if *c.Version != "" {
				act = " VERSION " + pgsql.QuoteLiteral(*c.Version)
			}
		}
		opts, err := c.Options.clause(optionLiteral)
		return act + opts, err
	})
	if err == nil && c.Version != nil {
		setIfApplied(ctx, &s.Version, *c.Version)
	}
	return err
}

// SetOwner makes role the server's owner, mirrored onto Owner (not under
// WithScript). The new owner needs USAGE on the wrapper.
func (s *ForeignServer) SetOwner(ctx context.Context, role string) error {
	return ownObject(ctx, s.ddl, role, &s.Owner)
}

// SetComment sets the server's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (s *ForeignServer) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, s.ddl, text, &s.Comment)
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

// ------------------------------------------------------------
// User mappings
// ------------------------------------------------------------

// CreateUserMappingRequest describes a new user mapping.
type CreateUserMappingRequest struct {
	Server string // the foreign server's name
	User   string // the role mapped; "" for PUBLIC

	// Options are for postgres_fdw its user and password. A secret among
	// them (IsSecretOption) reaches the server in the clear and is never
	// captured.
	Options []ParameterSetting
}

// CreateUserMapping creates the mapping req describes (CREATE USER MAPPING),
// and returns it read back from the catalog — or, under Scripting(ctx), the
// UserMappingRef handle. A WithScript capture holds PasswordPlaceholder for
// a secret option, unless ctx carries WithScriptSecrets.
func (d *Database) CreateUserMapping(ctx context.Context, req CreateUserMappingRequest) (*UserMapping, error) {
	m := d.UserMappingRef(req.Server, req.User)
	o, err := m.ddl("create")
	if err != nil {
		return nil, err
	}
	if err := checkOptionNames(req.Options); err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", o.op("create"), err)
	}
	sent := "CREATE USER MAPPING " + o.name
	shown := sent
	if len(req.Options) > 0 {
		sent += " OPTIONS " + genericOptions(req.Options)
		shown += " OPTIONS " + userMappingOptions(req.Options)
	}
	if _, err := d.server.execInSecret(ctx, d.Name, sent, shown); err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", o.op("create"), err)
	}
	return createdObject(ctx, m, func() (*UserMapping, error) {
		return d.UserMappingByName(ctx, req.Server, req.User)
	})
}

// AlterOptions changes the mapping's options (ALTER USER MAPPING … OPTIONS)
// in one statement; no change sends nothing. A secret is sent and captured
// as CreateUserMapping's. Options is not mirrored: read the mapping again.
func (m *UserMapping) AlterOptions(ctx context.Context, c OptionChanges) error {
	o, err := m.ddl("alter")
	if err != nil || c.empty() {
		return err
	}
	sent, err := c.clause(optionLiteral)
	if err != nil {
		return fmt.Errorf("pgmo: %s: %w", o.op("alter"), err)
	}
	shown, err := c.clause(shownOptionLiteral)
	if err != nil {
		return fmt.Errorf("pgmo: %s: %w", o.op("alter"), err)
	}
	head := "ALTER USER MAPPING " + o.name
	if _, err := m.db.server.execInSecret(ctx, m.db.Name, head+sent, head+shown); err != nil {
		return fmt.Errorf("pgmo: %s: %w", o.op("alter"), err)
	}
	return nil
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

// ------------------------------------------------------------
// Foreign tables
// ------------------------------------------------------------

// CreateForeignTableRequest describes a new foreign table.
type CreateForeignTableRequest struct {
	Schema, Name string

	// Server is the foreign server it is read through.
	Server string

	// Columns are its columns, each with its own FDWOptions, and
	// Constraints its checks: a foreign table takes no key, which the
	// server refuses (0A000). Neither is enforced on the remote rows. None
	// for a partition, which has its parent's columns.
	Columns     []ColumnSpec
	Constraints []ConstraintSpec

	// Inherits are the parents (INHERITS); PartitionOf and PartitionBound
	// make a partition, as CreateTableRequest's.
	Inherits       []ObjectName
	PartitionOf    ObjectName
	PartitionBound string

	// Options are for postgres_fdw the remote schema_name and table_name.
	Options []ParameterSetting
}

// CreateForeignTable creates the foreign table req describes, and returns it
// read back from the catalog — or, under Scripting(ctx), the
// ForeignTableRef handle. It needs CREATE on the schema and USAGE on the
// server, and does not check that the remote table is there.
func (d *Database) CreateForeignTable(ctx context.Context, req CreateForeignTableRequest) (*ForeignTable, error) {
	if err := requireQualified("create foreign table", req.Schema, req.Name); err != nil {
		return nil, err
	}
	op := "create foreign table " + pgsql.QualifiedName(req.Schema, req.Name)
	if req.Server == "" {
		return nil, invalidf("pgmo: %s: no server", op)
	}
	body, err := createTableStatement(int(d.server.version), CreateTableRequest{Schema: req.Schema, Name: req.Name,
		Columns: req.Columns, Constraints: req.Constraints, Inherits: req.Inherits,
		PartitionOf: req.PartitionOf, PartitionBound: req.PartitionBound})
	if err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	opts, err := createOptions(req.Options)
	if err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	stmt := "CREATE FOREIGN " + strings.TrimPrefix(body, "CREATE ") + " SERVER " + pgsql.QuoteIdent(req.Server) + opts
	if err := d.exec(ctx, stmt); err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return createdObject(ctx, d.ForeignTableRef(req.Schema, req.Name), func() (*ForeignTable, error) {
		return d.ForeignTableByName(ctx, req.Schema, req.Name)
	})
}

// AlterOptions changes the foreign table's options (ALTER FOREIGN TABLE …
// OPTIONS) in one statement; no change sends nothing. Options is not
// mirrored: read the table again.
func (t *ForeignTable) AlterOptions(ctx context.Context, c OptionChanges) error {
	return alterObject(ctx, t.ddl, func() (string, error) { return c.clause(optionLiteral) })
}

// AlterColumnOptions changes the options of the column name (ALTER FOREIGN
// TABLE … ALTER COLUMN … OPTIONS), as AlterOptions the table's.
func (t *ForeignTable) AlterColumnOptions(ctx context.Context, name string, c OptionChanges) error {
	return alterObject(ctx, t.ddl, func() (string, error) {
		if name == "" {
			return "", invalidf("no column")
		}
		opts, err := c.clause(optionLiteral)
		if opts == "" {
			return "", err
		}
		return " ALTER COLUMN " + pgsql.QuoteIdent(name) + opts, nil
	})
}

// SetOwner makes role the foreign table's owner, mirrored onto Owner (not
// under WithScript).
func (t *ForeignTable) SetOwner(ctx context.Context, role string) error {
	return ownObject(ctx, t.ddl, role, &t.Owner)
}

// SetComment sets the foreign table's comment, "" removing it, mirrored onto
// Comment (not under WithScript).
func (t *ForeignTable) SetComment(ctx context.Context, text string) error {
	return commentObject(ctx, t.ddl, text, &t.Comment)
}

// ImportForeignSchemaRequest describes the foreign tables to make of a
// remote schema's tables.
type ImportForeignSchemaRequest struct {
	// RemoteSchema is the schema on the remote side, Schema the local one
	// the foreign tables go in.
	RemoteSchema, Schema string

	// LimitTo names the remote tables to import, Except those to leave out;
	// at most one of the two. Neither imports every table.
	LimitTo, Except []string

	// Options are the wrapper's, for postgres_fdw import_default,
	// import_collate, import_generated and import_not_null.
	Options []ParameterSetting
}

// ImportSchema makes a foreign table of each table of a remote schema
// (IMPORT FOREIGN SCHEMA), all or none. The server connects to the remote
// side as the connected role's user mapping; a wrapper that cannot import is
// refused (HV00R, or 55000 for one with no handler). List the result with
// Database.ForeignTables.
func (s *ForeignServer) ImportSchema(ctx context.Context, req ImportForeignSchemaRequest) error {
	o, err := s.ddl("import a schema from")
	if err != nil {
		return err
	}
	fail := func(err error) error { return fmt.Errorf("pgmo: %s: %w", o.op("import a schema from"), err) }
	switch {
	case req.RemoteSchema == "":
		return fail(invalidf("no remote schema"))
	case req.Schema == "":
		return fail(ErrSchemaRequired)
	case len(req.LimitTo) > 0 && len(req.Except) > 0:
		return fail(invalidf("LIMIT TO and EXCEPT exclude one another"))
	}
	if err := requireNames("the table list", slices.Concat(req.LimitTo, req.Except)); err != nil {
		return fail(err)
	}
	opts, err := createOptions(req.Options)
	if err != nil {
		return fail(err)
	}
	stmt := "IMPORT FOREIGN SCHEMA " + pgsql.QuoteIdent(req.RemoteSchema)
	switch {
	case len(req.LimitTo) > 0:
		stmt += " LIMIT TO (" + identList(req.LimitTo) + ")"
	case len(req.Except) > 0:
		stmt += " EXCEPT (" + identList(req.Except) + ")"
	}
	stmt += " FROM " + o.keyword + " " + o.name + " INTO " + pgsql.QuoteIdent(req.Schema) + opts
	return o.do(ctx, "import a schema from", stmt)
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
