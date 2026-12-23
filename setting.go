package pgmo

// setting.go is the server's configuration as pg_settings shows it: every
// parameter's value in this session, where that value came from, its range
// and whether a change waits for a restart (Settings, SettingByName,
// SettingRef), and the configuration files as the server would read them
// now (FileSettings) — PostgreSQL's counterpart of gosmo's Configurations
// (sys.configurations). The writes, ALTER SYSTEM and pg_reload_conf, are in
// setting_write.go. P6.8.
//
// pg_settings is the session's view, not the cluster's: a value set by the
// session (SET), its role or its database (ALTER ROLE/DATABASE … SET)
// shows here as that value, with Source saying so. What the files hold —
// postgresql.conf and postgresql.auto.conf, which ALTER SYSTEM writes — is
// FileSettings; a value written there takes effect at the next reload
// (Server.ReloadConfiguration) or, for a parameter set at server start, the
// next restart, which PendingRestart then reports.
//
// pg_settings has the same columns on 15–18, so nothing is gated.

import (
	"context"
	"fmt"

	"github.com/radix29/pgmo/pgsql"
)

// SettingContext is pg_settings.context: when a parameter may change.
type SettingContext string

// The contexts, from the least changeable.
const (
	// ContextInternal is fixed when the server is built or initialised
	// (block_size, data_checksums): read-only.
	ContextInternal SettingContext = "internal"
	// ContextPostmaster takes a server restart (shared_buffers,
	// max_connections): ALTER SYSTEM and a reload leave PendingRestart set.
	ContextPostmaster SettingContext = "postmaster"
	// ContextSighup takes a reload (ReloadConfiguration); a session cannot
	// SET it.
	ContextSighup SettingContext = "sighup"
	// ContextSuperuserBackend and ContextBackend are fixed when a session
	// starts: a reload changes them for sessions started afterwards. The
	// superuser- form may be given at connection only by a superuser or a
	// role granted SET on it.
	ContextSuperuserBackend SettingContext = "superuser-backend"
	ContextBackend          SettingContext = "backend"
	// ContextSuperuser may be SET by a session of a superuser or of a role
	// granted SET on it.
	ContextSuperuser SettingContext = "superuser"
	// ContextUser may be SET by any session.
	ContextUser SettingContext = "user"
)

// SettingType is pg_settings.vartype: how the value is written.
type SettingType string

// The types.
const (
	SettingBool    SettingType = "bool"
	SettingInteger SettingType = "integer"
	SettingReal    SettingType = "real"
	SettingString  SettingType = "string"
	SettingEnum    SettingType = "enum"
)

// Setting is a configuration parameter, a row of pg_settings, read by
// Server.Settings or SettingByName; a SettingRef carries only Name.
//
// A parameter marked superuser-only (the file locations, log_directory and
// others) has no row for a role that is neither a superuser nor a member of
// pg_read_all_settings (pg_monitor holds it): it is not listed, and
// SettingByName reports it ErrNotFound. Such a role also reads SourceFile
// and SourceLine empty.
type Setting struct {
	server *Server

	// Name is the parameter's name as the server spells it: lower case,
	// but for DateStyle, IntervalStyle and TimeZone, and an extension's as
	// the extension defined it (pg_stat_statements.max).
	Name string

	// Value is the value in this session, in Unit (shared_buffers reads
	// 16384 with Unit "8kB", not 128MB), as SHOW without its unit: a list
	// parameter keeps its elements' quotes (search_path reads "$user",
	// public). Values splits it as AlterSystemSet takes it back.
	Value string

	// Unit is the unit an integer or real Value counts — "kB", "8kB", "MB",
	// "ms", "s", "min" — and empty for none.
	Unit string

	// Category is the group the documentation files the parameter under
	// ("Resource Usage / Memory"), Description its one-line summary and
	// ExtraDescription the longer note, when there is one.
	Category, Description, ExtraDescription string

	// Context is when the parameter may change, Type how its value is
	// written.
	Context SettingContext
	Type    SettingType

	// Source is where Value came from, as the server names it: "default",
	// "configuration file", "command line", "environment variable",
	// "override", "database", "user", "database user", "client", "session"
	// and others.
	Source string

	// Min and Max bound an integer or real parameter (in Unit), empty for
	// another type; EnumValues are an enum's allowed values.
	Min, Max   string
	EnumValues []string

	// BootValue is the built-in default, used when nothing sets the
	// parameter; ResetValue the value RESET returns this session to.
	BootValue, ResetValue string

	// SourceFile and SourceLine locate the line that set Value when Source
	// is "configuration file"; empty and 0 otherwise, or when the role may
	// not see them (superuser or pg_read_all_settings).
	SourceFile string
	SourceLine int

	// PendingRestart reports the configuration files changed to a value
	// that takes a restart, read at a reload since: Value is still the old
	// one. The server clears it only when a reload finds the file's value
	// equal to the running one again — removing the line (AlterSystemReset)
	// leaves it set until the restart.
	PendingRestart bool

	// CanAlterSystem reports the role allowed to change the parameter with
	// ALTER SYSTEM (AlterSystemSet, AlterSystemReset): a superuser, or a
	// role granted ALTER SYSTEM on it (has_parameter_privilege). From 17,
	// allow_alter_system = off refuses it to everyone all the same.
	CanAlterSystem bool
}

// Server returns the server the setting was read from.
func (st *Setting) Server() *Server { return st.server }

// Values is Value as AlterSystemSet takes it back: a list-quoted parameter
// (search_path, temp_tablespaces, the preload libraries) split into its
// elements, unquoted; any other the one Value (ParameterSetting.Values).
func (st *Setting) Values() []string {
	return ParameterSetting{Name: st.Name, Value: st.Value}.Values()
}

// settingNameColumn is a parameter's name folded as the server compares
// one, ASCII letters only (guc_name_compare): lower() under the "C"
// collation lowers A–Z and nothing else.
const settingNameColumn = `pg_catalog.lower(s.name::pg_catalog.text COLLATE "C")`

// settingSelect reads pg_settings, ending in a WHERE a filter or a name
// appends to. has_parameter_privilege (15+) looks up pg_parameter_acl per
// row — a cache lookup, no subquery.
const settingSelect = `SELECT s.name,
	COALESCE(s.setting, ''),
	COALESCE(s.unit, ''),
	COALESCE(s.category, ''),
	COALESCE(s.short_desc, ''),
	COALESCE(s.extra_desc, ''),
	s.context,
	s.vartype,
	COALESCE(s.source, ''),
	COALESCE(s.min_val, ''),
	COALESCE(s.max_val, ''),
	COALESCE(s.enumvals, '{}'::pg_catalog.text[]),
	COALESCE(s.boot_val, ''),
	COALESCE(s.reset_val, ''),
	COALESCE(s.sourcefile, ''),
	COALESCE(s.sourceline, 0),
	COALESCE(s.pending_restart, false),
	pg_catalog.has_parameter_privilege(s.name, 'ALTER SYSTEM')
FROM pg_catalog.pg_settings s
WHERE true`

func scanSetting(s *Server, scan func(...any) error) (*Setting, error) {
	st := &Setting{server: s}
	var context, vartype string
	if err := scan(&st.Name, &st.Value, &st.Unit, &st.Category, &st.Description, &st.ExtraDescription,
		&context, &vartype, &st.Source, &st.Min, &st.Max, &st.EnumValues, &st.BootValue, &st.ResetValue,
		&st.SourceFile, &st.SourceLine, &st.PendingRestart, &st.CanAlterSystem); err != nil {
		return nil, err
	}
	st.Context, st.Type = SettingContext(context), SettingType(vartype)
	return st, nil
}

// settingFilterColumns are the settings listing's ObjectFilter columns: the
// name, folded as the server compares one; no schema, no system or
// extension notion.
var settingFilterColumns = filterColumns{name: settingNameColumn}

// Settings lists the configuration parameters the role may see, by name,
// narrowed by f: Name on the parameter's name, compared as the server
// compares one (ASCII case-insensitively, so datestyle finds DateStyle; a
// criterion quoted to keep its capitals finds none). Schema, System and
// ExtensionMember are ignored, as a parameter has none.
func (s *Server) Settings(ctx context.Context, f ObjectFilter) ([]*Setting, error) {
	where, args, err := f.clause(settingFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, s.on(ctx), "list settings", func(scan func(...any) error) (*Setting, error) {
		return scanSetting(s, scan)
	}, settingSelect+where+`
ORDER BY s.name COLLATE "C"`, args...)
}

// SettingByName reads the parameter name, matched as the server matches a
// parameter's name — ASCII case-insensitively (TimeZone, timezone) — and
// returned spelt as the server spells it. One the server does not know, or
// the role may not see, is ErrNotFound. Use SettingRef instead when only a
// handle to write through is needed.
func (s *Server) SettingByName(ctx context.Context, name string) (*Setting, error) {
	return readByName(ctx, s.on(ctx), s, scanSetting, settingSelect+`
	AND `+settingNameColumn+` = $1::pg_catalog.text`, []any{foldSettingName(name)},
		notFoundf("pgmo: setting %s not found", pgsql.QuoteIdent(name)),
		fmt.Sprintf("read setting %s", pgsql.QuoteIdent(name)))
}

// foldSettingName lowers A–Z in a parameter's name and nothing else, as the
// server's guc_name_compare compares names (settingNameColumn).
func foldSettingName(name string) string {
	b := []byte(name)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// SettingRef returns a handle for the parameter name without reading the
// catalog: Name is set and every other field is zero. The writes need only
// the name. It is not interchangeable with SettingByName.
func (s *Server) SettingRef(name string) *Setting {
	return &Setting{server: s, Name: name}
}

// FileSetting is one line of the server's configuration files that sets a
// parameter, a row of pg_file_settings: postgresql.conf, the files it
// includes, and postgresql.auto.conf, which ALTER SYSTEM writes.
type FileSetting struct {
	// SourceFile and SourceLine locate the line; SeqNo is its order among
	// all of them — a later line for the same parameter wins.
	SourceFile string
	SourceLine int
	SeqNo      int

	// Name is the parameter's name as the file spells it (datestyle, or
	// DateStyle as ALTER SYSTEM writes it), Value its value as written.
	Name, Value string

	// Applied reports the value is the one in effect, or would be at a
	// reload: false for a line a later one overrides, and for a value the
	// server cannot take (Error says why — a bad value, an unknown name, or
	// "setting could not be applied" for one waiting for a restart).
	Applied bool
	Error   string
}

// FileSettings reads the configuration files as the server would read them
// now, in the order it reads them (pg_file_settings): what a reload would
// apply, and why a line would not be. It reflects the files at the call,
// not at the last reload, so a line ALTER SYSTEM wrote is here at once,
// applied or not. A file the server cannot parse is one row with Error set
// and no Name.
//
// Only a superuser may read it, unless SELECT on pg_file_settings and
// EXECUTE on pg_show_all_file_settings were granted (IsPermissionDenied
// otherwise).
func (s *Server) FileSettings(ctx context.Context) ([]FileSetting, error) {
	return scanRows(ctx, s.on(ctx), "read configuration files", func(scan func(...any) error) (FileSetting, error) {
		var f FileSetting
		err := scan(&f.SourceFile, &f.SourceLine, &f.SeqNo, &f.Name, &f.Value, &f.Applied, &f.Error)
		return f, err
	}, fileSettingsQuery)
}

const fileSettingsQuery = `SELECT COALESCE(f.sourcefile, ''),
	COALESCE(f.sourceline, 0),
	COALESCE(f.seqno, 0),
	COALESCE(f.name, ''),
	COALESCE(f.setting, ''),
	COALESCE(f.applied, false),
	COALESCE(f.error, '')
FROM pg_catalog.pg_file_settings f
ORDER BY f.seqno`

// parameterPrivilegesQuery is the ACL of the configuration parameter $1, one
// row per privilege in the ACL's order. pg_parameter_acl holds names in
// lower case, folded in ASCII; its parname is of the "C" collation, so lower
// folds so too. Checked on pg15 and pg18.
var parameterPrivilegesQuery = `SELECT ` + aclGranteeName + `, pg_catalog.pg_get_userbyid(a.grantor)::pg_catalog.text, a.privilege, a.grantable
FROM pg_catalog.pg_parameter_acl p
CROSS JOIN LATERAL ` + aclExploded("p.paracl") + `
WHERE p.parname = pg_catalog.lower($1::pg_catalog.text COLLATE pg_catalog."C")
ORDER BY a.n`

// ParameterPrivileges reads the privileges granted on the configuration
// parameter name (SET, ALTER SYSTEM), the bootstrap superuser's own included,
// in the ACL's order. The name matches as the server's does, its ASCII case
// ignored; an old spelling the server still takes (sort_mem) is not looked
// up. nil for a parameter nobody was granted anything on: the server keeps
// a row only while there is a grant, so nil does not say the parameter
// exists (SettingByName does). Any role may read it.
func (s *Server) ParameterPrivileges(ctx context.Context, name string) ([]PrivilegeGrant, error) {
	return scanRows(ctx, s.on(ctx), fmt.Sprintf("read privileges on parameter %q", name),
		func(scan func(...any) error) (PrivilegeGrant, error) {
			var g PrivilegeGrant
			var privilege string
			err := scan(&g.Grantee, &g.Grantor, &privilege, &g.Grantable)
			g.Privilege = Privilege(privilege)
			return g, err
		}, parameterPrivilegesQuery, name)
}
