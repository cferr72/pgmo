package pgmo_test

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// P5.6: every write a pgMS dialog can offer "Script Changes" for works under
// WithScript. A dialog builds its writes from the same code whether it
// applies or scripts — only the context differs (gossms's prop_apply.go and
// new_object_dialog.go) — so each exported write must, under WithScript:
//
//   - succeed and capture at least one statement, from handles alone: a
//     dialog scripting a create has nothing on the server to read, and a
//     Ref handle is all it holds for an object an earlier page only scripted;
//   - send nothing at all — no write, no read, no connection to another
//     database — so Script Changes works for a role that may not run it and
//     on a cluster the user only means to look at;
//   - leave its receiver as it was (setIfApplied): the dialog's Apply after a
//     Script Changes builds its writes from the same handle, and a handle
//     already believing the scripted change happened writes nothing for it;
//   - for a create, return a handle naming what it created (createdObject),
//     which the dialog's later pages write through.
//
// scriptChanges holds one call per write; TestEveryWriteHasAScriptChange
// holds its keys against the source (ScriptableWrites,
// script_changes_internal_test.go), so a write added later without a case
// fails here. The statements themselves are pinned whole in the
// script_*_write_test.go files; here only that there is one.

// scriptChange is one write, called on recv: the handle it must leave as it
// was — nil for a create, checked by its result instead, and for a Server
// method, as a Server is a connection and holds no catalog state to mirror.
type scriptChange struct {
	recv any
	call func(context.Context) error
}

// scriptDB is the database every database-scoped change writes in.
const scriptDB = "app"

// created checks a create's result: a non-nil handle named name.
func created[T any](h *T, err error, name string) error {
	if err != nil {
		return err
	}
	if h == nil {
		return fmt.Errorf("returned a nil handle")
	}
	if got := reflect.ValueOf(h).Elem().FieldByName("Name").String(); got != name {
		return fmt.Errorf("returned a handle named %q, want %q", got, name)
	}
	return nil
}

func scriptChanges(s *pgmo.Server) map[string]scriptChange {
	d := s.DatabaseRef(scriptDB)
	drop := pgmo.DropOptions{}
	grant := pgmo.PrivilegeChange{Action: pgmo.ActionGrant, Privileges: []pgmo.Privilege{pgmo.PrivilegeConnect}, Grantees: []string{"r"}}
	fn := pgmo.ObjectName{Schema: "app", Name: "f"}
	ix := pgmo.CreateIndexRequest{Name: "i", Columns: []pgmo.IndexColumn{{Column: "a"}}}

	db := s.DatabaseRef(scriptDB)
	dom := d.DomainRef("app", "d")
	et := d.EventTriggerRef("e")
	ext := d.ExtensionRef("x")
	f := d.FunctionRef("app", "f", []string{"integer"})
	mv := d.MaterializedViewRef("app", "mv")
	pol := d.PolicyRef("app", "t", "p")
	pss := d.StatStatementsRef("public")
	cron := d.CronRef()
	job := cron.JobRef(7)
	setting := s.SettingRef("work_mem")
	pr := d.ProcedureRef("app", "p", nil)
	r := s.RoleRef("r")
	sch := d.SchemaRef("app")
	seq := d.SequenceRef("app", "s")
	tb := d.TableRef("app", "t")
	ts := s.TablespaceRef("ts")
	tr := d.TriggerRef("app", "t", "tr")
	ty := d.TypeRef("app", "ty")
	v := d.ViewRef("app", "v")
	agg := d.AggregateRef("app", "a", []string{"integer"})
	stx := d.StatisticsObjectRef("app", "st")
	rule := d.RuleRef("app", "v", "r")
	fdw := d.ForeignDataWrapperRef("w")
	srv := d.ForeignServerRef("sv")
	um := d.UserMappingRef("sv", "u")
	ft := d.ForeignTableRef("app", "ft")
	opts := pgmo.OptionChanges{Add: []pgmo.ParameterSetting{{Name: "a", Value: "b"}}}
	coll := d.CollationRef("app", "c")
	lang := d.LanguageRef("l")
	cast := d.CastRef("app.m", "integer")
	opr := d.OperatorRef("app", "===", "integer", "integer")
	tsp := d.TextSearchParserRef("app", "tp")
	tst := d.TextSearchTemplateRef("app", "tt")
	tsd := d.TextSearchDictionaryRef("app", "td")
	tsc := d.TextSearchConfigurationRef("app", "tc")

	// State a write clears or edits in place, so its mirroring would show:
	// on a bare Ref handle a reset leaves nil as nil.
	work := []pgmo.ParameterSetting{{Name: "work_mem", Value: "64MB"}}
	db.Settings = work
	r.Settings = work
	r.DatabaseSettings = []pgmo.DatabaseSettings{{Database: scriptDB, Settings: work}}
	ty.Labels = []string{"a"}

	return map[string]scriptChange{
		// Database
		"Database.Alter": {db, func(ctx context.Context) error {
			return db.Alter(ctx, pgmo.DatabaseChanges{AllowConnections: new(false), ConnectionLimit: new(5), IsTemplate: new(true)})
		}},
		"Database.AlterDefaultPrivileges": {db, func(ctx context.Context) error {
			return db.AlterDefaultPrivileges(ctx, pgmo.DefaultPrivilegeScope{ObjectType: pgmo.DefaultPrivilegeFunctions},
				pgmo.PrivilegeChange{Action: pgmo.ActionGrant, Privileges: []pgmo.Privilege{pgmo.PrivilegeExecute}, Grantees: []string{"r"}})
		}},
		"Database.ApplyPrivileges": {db, func(ctx context.Context) error {
			return db.ApplyPrivileges(ctx, sch.Securable(),
				pgmo.PrivilegeChange{Action: pgmo.ActionGrant, Privileges: []pgmo.Privilege{pgmo.PrivilegeUsage}, Grantees: []string{"r"}})
		}},
		"Database.CreateCompositeType": {nil, func(ctx context.Context) error {
			h, err := d.CreateCompositeType(ctx, pgmo.CreateCompositeTypeRequest{Schema: "app", Name: "c",
				Attributes: []pgmo.TypeAttributeSpec{{Name: "a", Type: "integer"}}})
			return created(h, err, "c")
		}},
		"Database.CreateDomain": {nil, func(ctx context.Context) error {
			h, err := d.CreateDomain(ctx, pgmo.CreateDomainRequest{Schema: "app", Name: "d", BaseType: "integer"})
			return created(h, err, "d")
		}},
		"Database.CreateEnumType": {nil, func(ctx context.Context) error {
			h, err := d.CreateEnumType(ctx, pgmo.CreateEnumTypeRequest{Schema: "app", Name: "e", Labels: []string{"a"}})
			return created(h, err, "e")
		}},
		"Database.CreateEventTrigger": {nil, func(ctx context.Context) error {
			h, err := d.CreateEventTrigger(ctx, pgmo.CreateEventTriggerRequest{Name: "e", Event: pgmo.EventTriggerDDLCommandEnd, Function: fn})
			return created(h, err, "e")
		}},
		"Database.CreateExtension": {nil, func(ctx context.Context) error {
			h, err := d.CreateExtension(ctx, pgmo.CreateExtensionRequest{Name: "x"})
			return created(h, err, "x")
		}},
		"Database.CreateFunction": {nil, func(ctx context.Context) error {
			h, err := d.CreateFunction(ctx, pgmo.CreateFunctionRequest{Schema: "app", Name: "f", Returns: "integer", Language: "sql", Body: "SELECT 1"})
			return created(h, err, "f")
		}},
		"Database.CreateMaterializedView": {nil, func(ctx context.Context) error {
			h, err := d.CreateMaterializedView(ctx, pgmo.CreateMaterializedViewRequest{Schema: "app", Name: "mv", Query: "SELECT 1 AS a"})
			return created(h, err, "mv")
		}},
		"Database.CreatePolicy": {nil, func(ctx context.Context) error {
			h, err := d.CreatePolicy(ctx, pgmo.CreatePolicyRequest{Schema: "app", Table: "t", Name: "p"})
			return created(h, err, "p")
		}},
		"Database.CreateProcedure": {nil, func(ctx context.Context) error {
			h, err := d.CreateProcedure(ctx, pgmo.CreateProcedureRequest{Schema: "app", Name: "p", Language: "sql", Body: "SELECT 1"})
			return created(h, err, "p")
		}},
		"Database.CreateRangeType": {nil, func(ctx context.Context) error {
			h, err := d.CreateRangeType(ctx, pgmo.CreateRangeTypeRequest{Schema: "app", Name: "rg", Subtype: "float8"})
			return created(h, err, "rg")
		}},
		"Database.CreateSchema": {nil, func(ctx context.Context) error {
			h, err := d.CreateSchema(ctx, pgmo.CreateSchemaRequest{Name: "app"})
			return created(h, err, "app")
		}},
		"Database.CreateSequence": {nil, func(ctx context.Context) error {
			h, err := d.CreateSequence(ctx, pgmo.CreateSequenceRequest{Schema: "app", Name: "s"})
			return created(h, err, "s")
		}},
		"Database.CreateTable": {nil, func(ctx context.Context) error {
			h, err := d.CreateTable(ctx, pgmo.CreateTableRequest{Schema: "app", Name: "t", Columns: []pgmo.ColumnSpec{{Name: "a", Type: "integer"}}})
			return created(h, err, "t")
		}},
		"Database.CreateTrigger": {nil, func(ctx context.Context) error {
			h, err := d.CreateTrigger(ctx, pgmo.CreateTriggerRequest{Schema: "app", Table: "t", Name: "tr", Timing: pgmo.TriggerBefore,
				Events: []pgmo.TriggerEvent{pgmo.TriggerInsert}, ForEachRow: true, Function: fn})
			return created(h, err, "tr")
		}},
		"Database.CreateView": {nil, func(ctx context.Context) error {
			h, err := d.CreateView(ctx, pgmo.CreateViewRequest{Schema: "app", Name: "v", Query: "SELECT 1 AS a"})
			return created(h, err, "v")
		}},
		"Database.Drop":               {db, func(ctx context.Context) error { return db.Drop(ctx, pgmo.DropDatabaseOptions{}) }},
		"Database.DropOwned":          {db, func(ctx context.Context) error { return db.DropOwned(ctx, []string{"r"}, drop) }},
		"Database.ReassignOwned":      {db, func(ctx context.Context) error { return db.ReassignOwned(ctx, []string{"r"}, "o") }},
		"Database.Rename":             {db, func(ctx context.Context) error { return db.Rename(ctx, "app2") }},
		"Database.ResetAllParameters": {db, func(ctx context.Context) error { return db.ResetAllParameters(ctx) }},
		"Database.ResetParameter":     {db, func(ctx context.Context) error { return db.ResetParameter(ctx, "work_mem") }},
		"Database.SetComment":         {db, func(ctx context.Context) error { return db.SetComment(ctx, "c") }},
		"Database.SetOwner":           {db, func(ctx context.Context) error { return db.SetOwner(ctx, "o") }},
		"Database.SetParameter":       {db, func(ctx context.Context) error { return db.SetParameter(ctx, "work_mem", "64MB") }},
		"Database.SetTablespace":      {db, func(ctx context.Context) error { return db.SetTablespace(ctx, "ts") }},

		// Domain
		"Domain.AddConstraint": {dom, func(ctx context.Context) error {
			return dom.AddConstraint(ctx, pgmo.DomainConstraintSpec{Name: "k", Check: "VALUE > 0"})
		}},
		"Domain.Drop":               {dom, func(ctx context.Context) error { return dom.Drop(ctx, drop) }},
		"Domain.DropConstraint":     {dom, func(ctx context.Context) error { return dom.DropConstraint(ctx, "k", drop) }},
		"Domain.Rename":             {dom, func(ctx context.Context) error { return dom.Rename(ctx, "d2") }},
		"Domain.SetComment":         {dom, func(ctx context.Context) error { return dom.SetComment(ctx, "c") }},
		"Domain.SetDefault":         {dom, func(ctx context.Context) error { return dom.SetDefault(ctx, "1") }},
		"Domain.SetNotNull":         {dom, func(ctx context.Context) error { return dom.SetNotNull(ctx, true) }},
		"Domain.SetOwner":           {dom, func(ctx context.Context) error { return dom.SetOwner(ctx, "o") }},
		"Domain.SetSchema":          {dom, func(ctx context.Context) error { return dom.SetSchema(ctx, "other") }},
		"Domain.ValidateConstraint": {dom, func(ctx context.Context) error { return dom.ValidateConstraint(ctx, "k") }},

		// Event trigger
		"EventTrigger.Drop":       {et, func(ctx context.Context) error { return et.Drop(ctx, drop) }},
		"EventTrigger.Rename":     {et, func(ctx context.Context) error { return et.Rename(ctx, "e2") }},
		"EventTrigger.SetComment": {et, func(ctx context.Context) error { return et.SetComment(ctx, "c") }},
		"EventTrigger.SetEnabled": {et, func(ctx context.Context) error { return et.SetEnabled(ctx, pgmo.TriggerDisabled) }},
		"EventTrigger.SetOwner":   {et, func(ctx context.Context) error { return et.SetOwner(ctx, "o") }},

		// Extension
		"Extension.Drop":       {ext, func(ctx context.Context) error { return ext.Drop(ctx, drop) }},
		"Extension.SetComment": {ext, func(ctx context.Context) error { return ext.SetComment(ctx, "c") }},
		"Extension.SetSchema":  {ext, func(ctx context.Context) error { return ext.SetSchema(ctx, "other") }},
		"Extension.Update":     {ext, func(ctx context.Context) error { return ext.Update(ctx, "2.0") }},

		// Function and procedure
		"Function.Drop":       {f, func(ctx context.Context) error { return f.Drop(ctx, drop) }},
		"Function.Rename":     {f, func(ctx context.Context) error { return f.Rename(ctx, "f2") }},
		"Function.SetComment": {f, func(ctx context.Context) error { return f.SetComment(ctx, "c") }},
		"Function.SetOwner":   {f, func(ctx context.Context) error { return f.SetOwner(ctx, "o") }},
		"Function.SetSchema":  {f, func(ctx context.Context) error { return f.SetSchema(ctx, "other") }},
		"Function.Alter": {f, func(ctx context.Context) error {
			return f.Alter(ctx, pgmo.FunctionChanges{Volatility: pgmo.VolatilityStable, Strict: new(true), Cost: new(5.0)})
		}},
		"Function.SetParameter":   {f, func(ctx context.Context) error { return f.SetParameter(ctx, "search_path", "app") }},
		"Function.ResetParameter": {f, func(ctx context.Context) error { return f.ResetParameter(ctx, "search_path") }},
		"Procedure.Drop":          {pr, func(ctx context.Context) error { return pr.Drop(ctx, drop) }},
		"Procedure.Rename":        {pr, func(ctx context.Context) error { return pr.Rename(ctx, "p2") }},
		"Procedure.SetComment":    {pr, func(ctx context.Context) error { return pr.SetComment(ctx, "c") }},
		"Procedure.SetOwner":      {pr, func(ctx context.Context) error { return pr.SetOwner(ctx, "o") }},
		"Procedure.SetSchema":     {pr, func(ctx context.Context) error { return pr.SetSchema(ctx, "other") }},
		"Procedure.Alter": {pr, func(ctx context.Context) error {
			return pr.Alter(ctx, pgmo.ProcedureChanges{SecurityDefiner: new(true)})
		}},
		"Procedure.SetParameter":   {pr, func(ctx context.Context) error { return pr.SetParameter(ctx, "work_mem", "64MB") }},
		"Procedure.ResetParameter": {pr, func(ctx context.Context) error { return pr.ResetParameter(ctx, "work_mem") }},

		// Materialized view
		"MaterializedView.CreateIndex": {mv, func(ctx context.Context) error { return mv.CreateIndex(ctx, ix) }},
		"MaterializedView.Drop":        {mv, func(ctx context.Context) error { return mv.Drop(ctx, drop) }},
		"MaterializedView.DropIndex": {mv, func(ctx context.Context) error {
			return mv.DropIndex(ctx, "i", pgmo.DropIndexOptions{})
		}},
		// Maintenance (maintenance.go, P6.6)
		"Database.Vacuum": {db, func(ctx context.Context) error {
			return db.Vacuum(ctx, pgmo.VacuumOptions{Analyze: true}, pgmo.MaintenanceTarget{Schema: "app", Name: "t", Columns: []string{"a"}})
		}},
		"Database.Analyze":       {db, func(ctx context.Context) error { return db.Analyze(ctx, pgmo.AnalyzeOptions{}) }},
		"Database.Reindex":       {db, func(ctx context.Context) error { return db.Reindex(ctx, pgmo.ReindexOptions{}) }},
		"Database.ReindexSystem": {db, func(ctx context.Context) error { return db.ReindexSystem(ctx) }},
		"Database.ReindexSchema": {db, func(ctx context.Context) error {
			return db.ReindexSchema(ctx, "app", pgmo.ReindexOptions{Concurrently: true})
		}},
		"Database.Cluster":        {db, func(ctx context.Context) error { return db.Cluster(ctx) }},
		"Table.Vacuum":            {tb, func(ctx context.Context) error { return tb.Vacuum(ctx, pgmo.VacuumOptions{Full: true}) }},
		"Table.Analyze":           {tb, func(ctx context.Context) error { return tb.Analyze(ctx, pgmo.AnalyzeOptions{SkipLocked: true}) }},
		"Table.Reindex":           {tb, func(ctx context.Context) error { return tb.Reindex(ctx, pgmo.ReindexOptions{}) }},
		"Table.ReindexIndex":      {tb, func(ctx context.Context) error { return tb.ReindexIndex(ctx, "i", pgmo.ReindexOptions{}) }},
		"Table.Cluster":           {tb, func(ctx context.Context) error { return tb.Cluster(ctx, pgmo.ClusterOptions{Index: "i"}) }},
		"Database.Repack":         {db, func(ctx context.Context) error { return db.Repack(ctx, pgmo.RepackOptions{UsingIndex: true}) }},
		"Table.Repack":            {tb, func(ctx context.Context) error { return tb.Repack(ctx, pgmo.RepackOptions{Index: "i"}) }},
		"MaterializedView.Repack": {mv, func(ctx context.Context) error { return mv.Repack(ctx, pgmo.RepackOptions{}) }},
		"MaterializedView.Vacuum": {mv, func(ctx context.Context) error { return mv.Vacuum(ctx, pgmo.VacuumOptions{}) }},
		"MaterializedView.Analyze": {mv, func(ctx context.Context) error {
			return mv.Analyze(ctx, pgmo.AnalyzeOptions{})
		}},
		"MaterializedView.Reindex": {mv, func(ctx context.Context) error {
			return mv.Reindex(ctx, pgmo.ReindexOptions{Concurrently: true})
		}},
		"MaterializedView.ReindexIndex": {mv, func(ctx context.Context) error {
			return mv.ReindexIndex(ctx, "i", pgmo.ReindexOptions{})
		}},
		"MaterializedView.Cluster": {mv, func(ctx context.Context) error {
			return mv.Cluster(ctx, pgmo.ClusterOptions{})
		}},

		"MaterializedView.Refresh": {mv, func(ctx context.Context) error {
			return mv.Refresh(ctx, pgmo.RefreshMaterializedViewOptions{})
		}},
		"MaterializedView.Rename":          {mv, func(ctx context.Context) error { return mv.Rename(ctx, "mv2") }},
		"MaterializedView.RenameIndex":     {mv, func(ctx context.Context) error { return mv.RenameIndex(ctx, "i", "i2") }},
		"MaterializedView.SetComment":      {mv, func(ctx context.Context) error { return mv.SetComment(ctx, "c") }},
		"MaterializedView.SetIndexComment": {mv, func(ctx context.Context) error { return mv.SetIndexComment(ctx, "i", "c") }},
		"MaterializedView.SetOwner":        {mv, func(ctx context.Context) error { return mv.SetOwner(ctx, "o") }},
		"MaterializedView.SetSchema":       {mv, func(ctx context.Context) error { return mv.SetSchema(ctx, "other") }},
		"MaterializedView.SetOptions": {mv, func(ctx context.Context) error {
			return mv.SetOptions(ctx, pgmo.ParameterSetting{Name: "fillfactor", Value: "70"})
		}},
		"MaterializedView.ResetOptions":  {mv, func(ctx context.Context) error { return mv.ResetOptions(ctx, "fillfactor") }},
		"MaterializedView.SetTablespace": {mv, func(ctx context.Context) error { return mv.SetTablespace(ctx, "ts") }},
		"MaterializedView.SetIndexOptions": {mv, func(ctx context.Context) error {
			return mv.SetIndexOptions(ctx, "i", pgmo.ParameterSetting{Name: "fillfactor", Value: "70"})
		}},
		"MaterializedView.ResetIndexOptions":  {mv, func(ctx context.Context) error { return mv.ResetIndexOptions(ctx, "i", "fillfactor") }},
		"MaterializedView.SetIndexTablespace": {mv, func(ctx context.Context) error { return mv.SetIndexTablespace(ctx, "i", "ts") }},

		// Aggregate
		"Aggregate.Drop":      {agg, func(ctx context.Context) error { return agg.Drop(ctx, drop) }},
		"Aggregate.Rename":    {agg, func(ctx context.Context) error { return agg.Rename(ctx, "a2") }},
		"Aggregate.SetSchema": {agg, func(ctx context.Context) error { return agg.SetSchema(ctx, "other") }},

		// Statistics object
		"StatisticsObject.Drop":      {stx, func(ctx context.Context) error { return stx.Drop(ctx, drop) }},
		"StatisticsObject.Rename":    {stx, func(ctx context.Context) error { return stx.Rename(ctx, "st2") }},
		"StatisticsObject.SetSchema": {stx, func(ctx context.Context) error { return stx.SetSchema(ctx, "other") }},

		// Rule
		"Rule.Drop":   {rule, func(ctx context.Context) error { return rule.Drop(ctx, drop) }},
		"Rule.Rename": {rule, func(ctx context.Context) error { return rule.Rename(ctx, "r2") }},

		// Foreign data wrapper and foreign table
		"ForeignDataWrapper.Drop":   {fdw, func(ctx context.Context) error { return fdw.Drop(ctx, drop) }},
		"ForeignDataWrapper.Rename": {fdw, func(ctx context.Context) error { return fdw.Rename(ctx, "w2") }},
		"ForeignServer.Drop":        {srv, func(ctx context.Context) error { return srv.Drop(ctx, drop) }},
		"ForeignServer.Rename":      {srv, func(ctx context.Context) error { return srv.Rename(ctx, "sv2") }},
		"UserMapping.Drop":          {um, um.Drop},
		"ForeignTable.Drop":         {ft, func(ctx context.Context) error { return ft.Drop(ctx, drop) }},
		"ForeignTable.Rename":       {ft, func(ctx context.Context) error { return ft.Rename(ctx, "ft2") }},
		"ForeignTable.SetSchema":    {ft, func(ctx context.Context) error { return ft.SetSchema(ctx, "other") }},

		// Foreign data, collations, languages, casts, operators and text
		// search (P4.13.5)
		"ForeignDataWrapper.SetOwner":   {fdw, func(ctx context.Context) error { return fdw.SetOwner(ctx, "o") }},
		"ForeignDataWrapper.SetComment": {fdw, func(ctx context.Context) error { return fdw.SetComment(ctx, "c") }},
		"ForeignDataWrapper.Alter": {fdw, func(ctx context.Context) error {
			return fdw.Alter(ctx, pgmo.ForeignDataWrapperChanges{Handler: &fn, Options: opts})
		}},
		"ForeignServer.SetOwner":   {srv, func(ctx context.Context) error { return srv.SetOwner(ctx, "o") }},
		"ForeignServer.SetComment": {srv, func(ctx context.Context) error { return srv.SetComment(ctx, "c") }},
		"ForeignServer.Alter": {srv, func(ctx context.Context) error {
			return srv.Alter(ctx, pgmo.ForeignServerChanges{Version: new("2"), Options: opts})
		}},
		"ForeignServer.ImportSchema": {srv, func(ctx context.Context) error {
			return srv.ImportSchema(ctx, pgmo.ImportForeignSchemaRequest{RemoteSchema: "r", Schema: "app"})
		}},
		"UserMapping.AlterOptions":        {um, func(ctx context.Context) error { return um.AlterOptions(ctx, opts) }},
		"ForeignTable.SetOwner":           {ft, func(ctx context.Context) error { return ft.SetOwner(ctx, "o") }},
		"ForeignTable.SetComment":         {ft, func(ctx context.Context) error { return ft.SetComment(ctx, "c") }},
		"ForeignTable.AlterOptions":       {ft, func(ctx context.Context) error { return ft.AlterOptions(ctx, opts) }},
		"ForeignTable.AlterColumnOptions": {ft, func(ctx context.Context) error { return ft.AlterColumnOptions(ctx, "a", opts) }},
		"Database.CreateForeignDataWrapper": {nil, func(ctx context.Context) error {
			h, err := d.CreateForeignDataWrapper(ctx, pgmo.CreateForeignDataWrapperRequest{Name: "w"})
			return created(h, err, "w")
		}},
		"Database.CreateForeignServer": {nil, func(ctx context.Context) error {
			h, err := d.CreateForeignServer(ctx, pgmo.CreateForeignServerRequest{Name: "sv", Wrapper: "w"})
			return created(h, err, "sv")
		}},
		"Database.CreateForeignTable": {nil, func(ctx context.Context) error {
			h, err := d.CreateForeignTable(ctx, pgmo.CreateForeignTableRequest{Schema: "app", Name: "ft", Server: "sv"})
			return created(h, err, "ft")
		}},
		"Database.CreateCollation": {nil, func(ctx context.Context) error {
			h, err := d.CreateCollation(ctx, pgmo.CreateCollationRequest{Schema: "app", Name: "c", Locale: "C"})
			return created(h, err, "c")
		}},
		"Database.CreateLanguage": {nil, func(ctx context.Context) error {
			h, err := d.CreateLanguage(ctx, pgmo.CreateLanguageRequest{Name: "l", Handler: fn})
			return created(h, err, "l")
		}},
		"Database.CreateOperator": {nil, func(ctx context.Context) error {
			h, err := d.CreateOperator(ctx, pgmo.CreateOperatorRequest{Schema: "app", Name: "===", Left: "integer", Right: "integer", Function: fn})
			return created(h, err, "===")
		}},
		"Database.CreateTextSearchParser": {nil, func(ctx context.Context) error {
			h, err := d.CreateTextSearchParser(ctx, pgmo.CreateTextSearchParserRequest{Schema: "app", Name: "tp", Start: fn, Token: fn, End: fn, LexTypes: fn})
			return created(h, err, "tp")
		}},
		"Database.CreateTextSearchTemplate": {nil, func(ctx context.Context) error {
			h, err := d.CreateTextSearchTemplate(ctx, pgmo.CreateTextSearchTemplateRequest{Schema: "app", Name: "tt", Lexize: fn})
			return created(h, err, "tt")
		}},
		"Database.CreateTextSearchDictionary": {nil, func(ctx context.Context) error {
			h, err := d.CreateTextSearchDictionary(ctx, pgmo.CreateTextSearchDictionaryRequest{Schema: "app", Name: "td", Template: fn})
			return created(h, err, "td")
		}},
		"Database.CreateTextSearchConfiguration": {nil, func(ctx context.Context) error {
			h, err := d.CreateTextSearchConfiguration(ctx, pgmo.CreateTextSearchConfigurationRequest{Schema: "app", Name: "tc", Parser: fn})
			return created(h, err, "tc")
		}},
		// A user mapping and a cast have no name: their handles are their
		// signatures.
		"Database.CreateUserMapping": {nil, func(ctx context.Context) error {
			h, err := d.CreateUserMapping(ctx, pgmo.CreateUserMappingRequest{Server: "sv", User: "u"})
			if err == nil && h.Signature() != um.Signature() {
				err = fmt.Errorf("returned a handle %s", h.Signature())
			}
			return err
		}},
		"Database.CreateCast": {nil, func(ctx context.Context) error {
			h, err := d.CreateCast(ctx, pgmo.CreateCastRequest{Source: "app.m", Target: "integer", Method: pgmo.CastByInOut})
			if err == nil && h.Signature() != cast.Signature() {
				err = fmt.Errorf("returned a handle %s", h.Signature())
			}
			return err
		}},
		"Collation.Drop":                            {coll, func(ctx context.Context) error { return coll.Drop(ctx, drop) }},
		"Collation.Rename":                          {coll, func(ctx context.Context) error { return coll.Rename(ctx, "new") }},
		"Collation.SetSchema":                       {coll, func(ctx context.Context) error { return coll.SetSchema(ctx, "other") }},
		"Collation.SetOwner":                        {coll, func(ctx context.Context) error { return coll.SetOwner(ctx, "o") }},
		"Collation.SetComment":                      {coll, func(ctx context.Context) error { return coll.SetComment(ctx, "c") }},
		"Collation.RefreshVersion":                  {coll, coll.RefreshVersion},
		"Language.Drop":                             {lang, func(ctx context.Context) error { return lang.Drop(ctx, drop) }},
		"Language.Rename":                           {lang, func(ctx context.Context) error { return lang.Rename(ctx, "new") }},
		"Language.SetOwner":                         {lang, func(ctx context.Context) error { return lang.SetOwner(ctx, "o") }},
		"Language.SetComment":                       {lang, func(ctx context.Context) error { return lang.SetComment(ctx, "c") }},
		"Cast.Drop":                                 {cast, func(ctx context.Context) error { return cast.Drop(ctx, drop) }},
		"Cast.SetComment":                           {cast, func(ctx context.Context) error { return cast.SetComment(ctx, "c") }},
		"Operator.Drop":                             {opr, func(ctx context.Context) error { return opr.Drop(ctx, drop) }},
		"Operator.SetSchema":                        {opr, func(ctx context.Context) error { return opr.SetSchema(ctx, "other") }},
		"Operator.SetOwner":                         {opr, func(ctx context.Context) error { return opr.SetOwner(ctx, "o") }},
		"Operator.SetComment":                       {opr, func(ctx context.Context) error { return opr.SetComment(ctx, "c") }},
		"Operator.Alter":                            {opr, func(ctx context.Context) error { return opr.Alter(ctx, pgmo.OperatorChanges{Restrict: &fn}) }},
		"TextSearchParser.Drop":                     {tsp, func(ctx context.Context) error { return tsp.Drop(ctx, drop) }},
		"TextSearchParser.Rename":                   {tsp, func(ctx context.Context) error { return tsp.Rename(ctx, "new") }},
		"TextSearchParser.SetSchema":                {tsp, func(ctx context.Context) error { return tsp.SetSchema(ctx, "other") }},
		"TextSearchParser.SetComment":               {tsp, func(ctx context.Context) error { return tsp.SetComment(ctx, "c") }},
		"TextSearchTemplate.Drop":                   {tst, func(ctx context.Context) error { return tst.Drop(ctx, drop) }},
		"TextSearchTemplate.Rename":                 {tst, func(ctx context.Context) error { return tst.Rename(ctx, "new") }},
		"TextSearchTemplate.SetSchema":              {tst, func(ctx context.Context) error { return tst.SetSchema(ctx, "other") }},
		"TextSearchTemplate.SetComment":             {tst, func(ctx context.Context) error { return tst.SetComment(ctx, "c") }},
		"TextSearchDictionary.Drop":                 {tsd, func(ctx context.Context) error { return tsd.Drop(ctx, drop) }},
		"TextSearchDictionary.Rename":               {tsd, func(ctx context.Context) error { return tsd.Rename(ctx, "new") }},
		"TextSearchDictionary.SetSchema":            {tsd, func(ctx context.Context) error { return tsd.SetSchema(ctx, "other") }},
		"TextSearchDictionary.SetOwner":             {tsd, func(ctx context.Context) error { return tsd.SetOwner(ctx, "o") }},
		"TextSearchDictionary.SetComment":           {tsd, func(ctx context.Context) error { return tsd.SetComment(ctx, "c") }},
		"TextSearchDictionary.AlterOptions":         {tsd, func(ctx context.Context) error { return tsd.AlterOptions(ctx, nil, "stopwords") }},
		"TextSearchConfiguration.Drop":              {tsc, func(ctx context.Context) error { return tsc.Drop(ctx, drop) }},
		"TextSearchConfiguration.Rename":            {tsc, func(ctx context.Context) error { return tsc.Rename(ctx, "new") }},
		"TextSearchConfiguration.SetSchema":         {tsc, func(ctx context.Context) error { return tsc.SetSchema(ctx, "other") }},
		"TextSearchConfiguration.SetOwner":          {tsc, func(ctx context.Context) error { return tsc.SetOwner(ctx, "o") }},
		"TextSearchConfiguration.SetComment":        {tsc, func(ctx context.Context) error { return tsc.SetComment(ctx, "c") }},
		"TextSearchConfiguration.AddMapping":        {tsc, func(ctx context.Context) error { return tsc.AddMapping(ctx, []string{"word"}, fn) }},
		"TextSearchConfiguration.AlterMapping":      {tsc, func(ctx context.Context) error { return tsc.AlterMapping(ctx, []string{"word"}, fn) }},
		"TextSearchConfiguration.ReplaceDictionary": {tsc, func(ctx context.Context) error { return tsc.ReplaceDictionary(ctx, fn, fn) }},
		"TextSearchConfiguration.DropMapping":       {tsc, func(ctx context.Context) error { return tsc.DropMapping(ctx, "word") }},

		// Policy
		"Policy.Alter": {pol, func(ctx context.Context) error {
			return pol.Alter(ctx, pgmo.PolicyChanges{Roles: []string{"r"}, Using: new("true"), WithCheck: new("true")})
		}},
		"Policy.Drop":       {pol, func(ctx context.Context) error { return pol.Drop(ctx) }},
		"Policy.Rename":     {pol, func(ctx context.Context) error { return pol.Rename(ctx, "p2") }},
		"Policy.SetComment": {pol, func(ctx context.Context) error { return pol.SetComment(ctx, "c") }},

		// Role
		"Role.AddMember": {r, func(ctx context.Context) error {
			return r.AddMember(ctx, "m", pgmo.MembershipOptions{Admin: new(true)})
		}},
		"Role.Alter": {r, func(ctx context.Context) error {
			return r.Alter(ctx, pgmo.RoleAttributes{CanLogin: new(true), ConnectionLimit: new(3)})
		}},
		"Role.ClearPassword": {r, func(ctx context.Context) error { return r.ClearPassword(ctx) }},
		"Role.Drop":          {r, func(ctx context.Context) error { return r.Drop(ctx) }},
		"Role.RemoveMember": {r, func(ctx context.Context) error {
			return r.RemoveMember(ctx, "m", pgmo.RevokeMembershipOptions{})
		}},
		"Role.Rename":                     {r, func(ctx context.Context) error { return r.Rename(ctx, "r2") }},
		"Role.ResetAllDatabaseParameters": {r, func(ctx context.Context) error { return r.ResetAllDatabaseParameters(ctx, scriptDB) }},
		"Role.ResetAllParameters":         {r, func(ctx context.Context) error { return r.ResetAllParameters(ctx) }},
		"Role.ResetDatabaseParameter":     {r, func(ctx context.Context) error { return r.ResetDatabaseParameter(ctx, scriptDB, "work_mem") }},
		"Role.ResetParameter":             {r, func(ctx context.Context) error { return r.ResetParameter(ctx, "work_mem") }},
		"Role.SetComment":                 {r, func(ctx context.Context) error { return r.SetComment(ctx, "c") }},
		"Role.SetDatabaseParameter": {r, func(ctx context.Context) error {
			return r.SetDatabaseParameter(ctx, scriptDB, "work_mem", "64MB")
		}},
		"Role.SetParameter": {r, func(ctx context.Context) error { return r.SetParameter(ctx, "work_mem", "64MB") }},
		"Role.SetPassword":  {r, func(ctx context.Context) error { return r.SetPassword(ctx, "s3cr3t") }},

		// Schema
		"Schema.Drop":       {sch, func(ctx context.Context) error { return sch.Drop(ctx, drop) }},
		"Schema.Rename":     {sch, func(ctx context.Context) error { return sch.Rename(ctx, "app2") }},
		"Schema.SetComment": {sch, func(ctx context.Context) error { return sch.SetComment(ctx, "c") }},
		"Schema.SetOwner":   {sch, func(ctx context.Context) error { return sch.SetOwner(ctx, "o") }},

		// Sequence
		"Sequence.Alter": {seq, func(ctx context.Context) error {
			return seq.Alter(ctx, pgmo.SequenceChanges{SequenceOptions: pgmo.SequenceOptions{Cycle: new(true)}, Restart: new(int64(42))})
		}},
		"Sequence.Drop":       {seq, func(ctx context.Context) error { return seq.Drop(ctx, drop) }},
		"Sequence.Rename":     {seq, func(ctx context.Context) error { return seq.Rename(ctx, "s2") }},
		"Sequence.SetComment": {seq, func(ctx context.Context) error { return seq.SetComment(ctx, "c") }},
		"Sequence.SetOwner":   {seq, func(ctx context.Context) error { return seq.SetOwner(ctx, "o") }},
		"Sequence.SetSchema":  {seq, func(ctx context.Context) error { return seq.SetSchema(ctx, "other") }},

		// pg_stat_statements
		"StatStatements.Reset": {pss, func(ctx context.Context) error {
			return pss.Reset(ctx, pgmo.StatementReset{QueryID: 7, MinMaxOnly: true})
		}},

		// pg_cron
		"Cron.CreateJob": {nil, func(ctx context.Context) error {
			h, err := cron.CreateJob(ctx, pgmo.CreateCronJobRequest{Name: "nj", Schedule: "@daily", Command: "SELECT 1", Inactive: true})
			return created(h, err, "nj")
		}},
		"CronJob.Alter": {job, func(ctx context.Context) error {
			return job.Alter(ctx, pgmo.CronJobChanges{Schedule: new("@hourly"), Command: new("SELECT 2"), Active: new(false)})
		}},
		"CronJob.SetEnabled": {job, func(ctx context.Context) error { return job.SetEnabled(ctx, false) }},
		"CronJob.Drop":       {job, func(ctx context.Context) error { return job.Drop(ctx) }},

		// Server
		"Server.CancelBackend": {nil, func(ctx context.Context) error {
			_, err := s.CancelBackend(ctx, 4242)
			return err
		}},
		"Server.TerminateBackend": {nil, func(ctx context.Context) error {
			_, err := s.TerminateBackend(ctx, 4242, time.Second)
			return err
		}},
		"Server.RotateLogFile": {nil, func(ctx context.Context) error {
			_, err := s.RotateLogFile(ctx)
			return err
		}},
		"Server.ReloadConfiguration": {nil, func(ctx context.Context) error {
			_, err := s.ReloadConfiguration(ctx)
			return err
		}},
		"Server.ReloadConfigurationAndWait": {nil, func(ctx context.Context) error {
			_, err := s.ReloadConfigurationAndWait(ctx, time.Second)
			return err
		}},
		"Server.AlterSystemResetAll": {nil, func(ctx context.Context) error { return s.AlterSystemResetAll(ctx) }},
		"Setting.AlterSystemSet":     {setting, func(ctx context.Context) error { return setting.AlterSystemSet(ctx, "64MB") }},
		"Setting.AlterSystemReset":   {setting, func(ctx context.Context) error { return setting.AlterSystemReset(ctx) }},
		"Setting.SetLocal": {setting, func(ctx context.Context) error {
			return s.InTransaction(ctx, func(ctx context.Context) error { return setting.SetLocal(ctx, "64MB") })
		}},
		"Server.ApplyPrivileges": {nil, func(ctx context.Context) error { return s.ApplyPrivileges(ctx, db.Securable(), grant) }},
		"Server.CreateDatabase": {nil, func(ctx context.Context) error {
			h, err := s.CreateDatabase(ctx, pgmo.CreateDatabaseRequest{Name: "new"})
			return created(h, err, "new")
		}},
		"Server.CreateRole": {nil, func(ctx context.Context) error {
			h, err := s.CreateRole(ctx, pgmo.CreateRoleRequest{Name: "nr", Password: "s3cr3t", InRole: []string{"g"}})
			return created(h, err, "nr")
		}},
		"Server.CreateTablespace": {nil, func(ctx context.Context) error {
			h, err := s.CreateTablespace(ctx, pgmo.CreateTablespaceRequest{Name: "nts", Location: "/srv/ts"})
			return created(h, err, "nts")
		}},
		"Server.InTransaction": {nil, func(ctx context.Context) error {
			return s.InTransaction(ctx, func(ctx context.Context) error { return r.SetComment(ctx, "c") })
		}},

		// Table
		"Table.Truncate": {tb, func(ctx context.Context) error {
			return tb.Truncate(ctx, pgmo.TruncateOptions{Cascade: true, RestartIdentity: true})
		}},
		"Table.AddColumn": {tb, func(ctx context.Context) error { return tb.AddColumn(ctx, pgmo.ColumnSpec{Name: "b", Type: "text"}) }},
		"Table.AddConstraint": {tb, func(ctx context.Context) error {
			return tb.AddConstraint(ctx, pgmo.ConstraintSpec{Name: "k", Kind: pgmo.ConstraintCheck, Check: "a > 0"})
		}},
		"Table.AlterColumn": {tb, func(ctx context.Context) error {
			return tb.AlterColumn(ctx, "a", pgmo.ColumnChanges{NotNull: new(true), Default: new("0")})
		}},
		"Table.CreateIndex":          {tb, func(ctx context.Context) error { return tb.CreateIndex(ctx, ix) }},
		"Table.Drop":                 {tb, func(ctx context.Context) error { return tb.Drop(ctx, drop) }},
		"Table.DropColumn":           {tb, func(ctx context.Context) error { return tb.DropColumn(ctx, "a", drop) }},
		"Table.DropConstraint":       {tb, func(ctx context.Context) error { return tb.DropConstraint(ctx, "k", drop) }},
		"Table.DropIndex":            {tb, func(ctx context.Context) error { return tb.DropIndex(ctx, "i", pgmo.DropIndexOptions{}) }},
		"Table.Rename":               {tb, func(ctx context.Context) error { return tb.Rename(ctx, "t2") }},
		"Table.RenameColumn":         {tb, func(ctx context.Context) error { return tb.RenameColumn(ctx, "a", "a2") }},
		"Table.RenameConstraint":     {tb, func(ctx context.Context) error { return tb.RenameConstraint(ctx, "k", "k2") }},
		"Table.RenameIndex":          {tb, func(ctx context.Context) error { return tb.RenameIndex(ctx, "i", "i2") }},
		"Table.SetColumnComment":     {tb, func(ctx context.Context) error { return tb.SetColumnComment(ctx, "a", "c") }},
		"Table.SetComment":           {tb, func(ctx context.Context) error { return tb.SetComment(ctx, "c") }},
		"Table.SetConstraintComment": {tb, func(ctx context.Context) error { return tb.SetConstraintComment(ctx, "k", "c") }},
		"Table.SetForceRowSecurity":  {tb, func(ctx context.Context) error { return tb.SetForceRowSecurity(ctx, true) }},
		"Table.SetIndexComment":      {tb, func(ctx context.Context) error { return tb.SetIndexComment(ctx, "i", "c") }},
		"Table.SetOwner":             {tb, func(ctx context.Context) error { return tb.SetOwner(ctx, "o") }},
		"Table.SetRowSecurity":       {tb, func(ctx context.Context) error { return tb.SetRowSecurity(ctx, true) }},
		"Table.SetSchema":            {tb, func(ctx context.Context) error { return tb.SetSchema(ctx, "other") }},
		"Table.ValidateConstraint":   {tb, func(ctx context.Context) error { return tb.ValidateConstraint(ctx, "k") }},
		"Table.SetOptions": {tb, func(ctx context.Context) error {
			return tb.SetOptions(ctx, pgmo.ParameterSetting{Name: "fillfactor", Value: "70"})
		}},
		"Table.ResetOptions":  {tb, func(ctx context.Context) error { return tb.ResetOptions(ctx, "fillfactor") }},
		"Table.SetTablespace": {tb, func(ctx context.Context) error { return tb.SetTablespace(ctx, "ts") }},
		"Table.SetIndexOptions": {tb, func(ctx context.Context) error {
			return tb.SetIndexOptions(ctx, "i", pgmo.ParameterSetting{Name: "fillfactor", Value: "70"})
		}},
		"Table.ResetIndexOptions":  {tb, func(ctx context.Context) error { return tb.ResetIndexOptions(ctx, "i", "fillfactor") }},
		"Table.SetIndexTablespace": {tb, func(ctx context.Context) error { return tb.SetIndexTablespace(ctx, "i", "ts") }},

		// Tablespace
		"Tablespace.Drop":         {ts, func(ctx context.Context) error { return ts.Drop(ctx) }},
		"Tablespace.Rename":       {ts, func(ctx context.Context) error { return ts.Rename(ctx, "ts2") }},
		"Tablespace.ResetOptions": {ts, func(ctx context.Context) error { return ts.ResetOptions(ctx, "seq_page_cost") }},
		"Tablespace.SetComment":   {ts, func(ctx context.Context) error { return ts.SetComment(ctx, "c") }},
		"Tablespace.SetOptions": {ts, func(ctx context.Context) error {
			return ts.SetOptions(ctx, pgmo.ParameterSetting{Name: "seq_page_cost", Value: "2"})
		}},
		"Tablespace.SetOwner": {ts, func(ctx context.Context) error { return ts.SetOwner(ctx, "o") }},

		// Trigger
		"Trigger.Drop":       {tr, func(ctx context.Context) error { return tr.Drop(ctx, drop) }},
		"Trigger.Rename":     {tr, func(ctx context.Context) error { return tr.Rename(ctx, "tr2") }},
		"Trigger.SetComment": {tr, func(ctx context.Context) error { return tr.SetComment(ctx, "c") }},
		"Trigger.SetEnabled": {tr, func(ctx context.Context) error { return tr.SetEnabled(ctx, pgmo.TriggerDisabled) }},

		// Type
		"Type.AddEnumValue":    {ty, func(ctx context.Context) error { return ty.AddEnumValue(ctx, "b", pgmo.EnumValuePosition{}) }},
		"Type.Drop":            {ty, func(ctx context.Context) error { return ty.Drop(ctx, drop) }},
		"Type.Rename":          {ty, func(ctx context.Context) error { return ty.Rename(ctx, "ty2") }},
		"Type.RenameEnumValue": {ty, func(ctx context.Context) error { return ty.RenameEnumValue(ctx, "a", "a2") }},
		"Type.SetComment":      {ty, func(ctx context.Context) error { return ty.SetComment(ctx, "c") }},
		"Type.SetOwner":        {ty, func(ctx context.Context) error { return ty.SetOwner(ctx, "o") }},
		"Type.SetSchema":       {ty, func(ctx context.Context) error { return ty.SetSchema(ctx, "other") }},

		// View
		"View.Drop":       {v, func(ctx context.Context) error { return v.Drop(ctx, drop) }},
		"View.Rename":     {v, func(ctx context.Context) error { return v.Rename(ctx, "v2") }},
		"View.SetComment": {v, func(ctx context.Context) error { return v.SetComment(ctx, "c") }},
		"View.SetOwner":   {v, func(ctx context.Context) error { return v.SetOwner(ctx, "o") }},
		"View.SetSchema":  {v, func(ctx context.Context) error { return v.SetSchema(ctx, "other") }},
		"View.Alter": {v, func(ctx context.Context) error {
			return v.Alter(ctx, pgmo.ViewChanges{CheckOption: new(pgmo.CheckOptionNone), SecurityBarrier: new(true)})
		}},
	}
}

// TestEveryWriteHasAScriptChange holds scriptChanges against the source:
// every exported write has a case, and every case is still a write.
func TestEveryWriteHasAScriptChange(t *testing.T) {
	writes := pgmo.ScriptableWrites(t)
	cases := scriptChanges(pgmotest.New(t).Server())
	for _, w := range writes {
		if _, ok := cases[w]; !ok {
			t.Errorf("%s writes, and has no case in scriptChanges: add one, so a pgMS dialog's Script Changes is known to work for it", w)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(cases)) {
		if !slices.Contains(writes, k) {
			t.Errorf("scriptChanges names %s, which is no exported write — stale entry", k)
		}
	}
}

// TestEveryWriteScriptsChanges runs each case under WithScript on a Server
// whose Fake answers nothing but the connect: it must capture, send nothing
// to any database, open none, and leave its receiver unchanged.
func TestEveryWriteScriptsChanges(t *testing.T) {
	f := pgmotest.New(t)
	s := f.Server()
	other := f.Database(scriptDB)
	for _, k := range slices.Sorted(maps.Keys(scriptChanges(s))) {
		t.Run(k, func(t *testing.T) {
			c := scriptChanges(s)[k] // fresh handles: an earlier case's mirroring cannot hide this one's
			before := handleState(c.recv)
			n, nIn, opens := len(f.Queries()), len(other.Queries()), other.Opens()

			ctx, script := pgmo.WithScript(t.Context())
			if err := c.call(ctx); err != nil {
				t.Fatalf("under WithScript: %v", err)
			}
			if script.Len() == 0 {
				t.Error("captured nothing")
			}
			if strings.Contains(script.String(), "s3cr3t") {
				t.Errorf("the cleartext password reached the script:\n%s", script)
			}
			if q := f.Queries()[n:]; len(q) != 0 {
				t.Errorf("sent under WithScript: %v", q)
			}
			if q := other.Queries()[nIn:]; len(q) != 0 {
				t.Errorf("sent to %q under WithScript: %v", scriptDB, q)
			}
			if other.Opens() != opens {
				t.Errorf("opened %q under WithScript", scriptDB)
			}
			if after := handleState(c.recv); after != before {
				t.Errorf("the receiver changed under WithScript:\nbefore %s\n after %s", before, after)
			}
		})
	}
}

// TestScriptChangesThroughCreatedHandles is a New-X dialog's Script Changes:
// its first page creates the object, its later pages write through the
// handle the create returned — which, under WithScript, is a Ref handle for
// an object that does not exist — and the whole runs in InTransaction, so
// the script applies whole or not at all. Nothing is sent, and the script
// holds every statement in the order the pages ran.
func TestScriptChangesThroughCreatedHandles(t *testing.T) {
	f := pgmotest.New(t)
	s := f.Server()
	// InTransaction runs on the Server's own database, so the table is
	// created there.
	d := s.DatabaseRef(pgmotest.DefaultDatabase)
	n, nIn := len(f.Queries()), len(f.Database(scriptDB).Queries())

	t.Run("new table", func(t *testing.T) {
		ctx, script := pgmo.WithScript(t.Context())
		err := s.InTransaction(ctx, func(ctx context.Context) error {
			tb, err := d.CreateTable(ctx, pgmo.CreateTableRequest{Schema: "app", Name: "t", Columns: []pgmo.ColumnSpec{{Name: "a", Type: "integer"}}})
			if err != nil {
				return err
			}
			for _, w := range []func() error{
				func() error {
					return tb.AddConstraint(ctx, pgmo.ConstraintSpec{Kind: pgmo.ConstraintPrimaryKey, Columns: []string{"a"}})
				},
				func() error {
					return tb.CreateIndex(ctx, pgmo.CreateIndexRequest{Name: "i", Columns: []pgmo.IndexColumn{{Column: "a"}}})
				},
				func() error { return tb.SetComment(ctx, "c") },
				func() error {
					return d.ApplyPrivileges(ctx, tb.Securable(), pgmo.PrivilegeChange{Action: pgmo.ActionGrant,
						Privileges: []pgmo.Privilege{pgmo.PrivilegeSelect}, Grantees: []string{"r"}})
				},
			} {
				if err := w(); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("under WithScript: %v", err)
		}
		want := []string{
			"BEGIN",
			"CREATE TABLE app.t (a integer)",
			"ALTER TABLE app.t ADD PRIMARY KEY (a)",
			"CREATE INDEX i ON app.t (a)",
			"COMMENT ON TABLE app.t IS 'c'",
			"GRANT SELECT ON TABLE app.t TO r",
			"COMMIT",
		}
		checkScript(t, script, want)
	})

	t.Run("new role", func(t *testing.T) {
		ctx, script := pgmo.WithScript(t.Context())
		err := s.InTransaction(ctx, func(ctx context.Context) error {
			r, err := s.CreateRole(ctx, pgmo.CreateRoleRequest{Name: "nr"})
			if err != nil {
				return err
			}
			if err := r.AddMember(ctx, "m", pgmo.MembershipOptions{}); err != nil {
				return err
			}
			if err := r.SetDatabaseParameter(ctx, scriptDB, "work_mem", "64MB"); err != nil {
				return err
			}
			return r.SetComment(ctx, "c")
		})
		if err != nil {
			t.Fatalf("under WithScript: %v", err)
		}
		checkScript(t, script, []string{
			"BEGIN",
			"CREATE ROLE nr",
			"GRANT nr TO m",
			"ALTER ROLE nr IN DATABASE app SET work_mem = '64MB'",
			"COMMENT ON ROLE nr IS 'c'",
			"COMMIT",
		})
	})

	if q := f.Queries()[n:]; len(q) != 0 {
		t.Errorf("sent under WithScript: %v", q)
	}
	if q := f.Database(scriptDB).Queries()[nIn:]; len(q) != 0 {
		t.Errorf("sent to %q under WithScript: %v", scriptDB, q)
	}
}

// handleState is h's fields printed, slices and maps by their elements — a
// write editing a slice in place (Labels[i] = …) shows, which a copy of the
// struct sharing its backing array would not; "" for nil.
func handleState(h any) string {
	if h == nil {
		return ""
	}
	return fmt.Sprintf("%#v", reflect.ValueOf(h).Elem().Interface())
}

// checkScript compares a collector's statements with want, in order.
func checkScript(t *testing.T, script *pgmo.ScriptCollector, want []string) {
	t.Helper()
	var got []string
	for _, e := range script.Entries() {
		got = append(got, e.SQL)
	}
	if !slices.Equal(got, want) {
		t.Errorf("script:\n got %q\nwant %q", got, want)
	}
}
