package pgmo_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// What tells each logical replication read apart in a fake.
const (
	publicationsMatch     = "ds.objoid = p.oid"
	publicationRelMatch   = "FROM pg_catalog.pg_publication_rel pr"
	publishedTablesMatch  = "FROM pg_catalog.pg_publication_tables pt"
	publicationNSMatch    = "FROM pg_catalog.pg_publication_namespace pn"
	subscriptionsMatch    = "FROM pg_catalog.pg_subscription ss\n"
	connInfoPrivMatch     = "has_column_privilege"
	subscriptionRelMatch  = "FROM pg_catalog.pg_subscription_rel sr"
	subWorkersMatch       = "FROM pg_catalog.pg_stat_subscription st"
	subscriptionStatMatch = "FROM pg_catalog.pg_stat_subscription_stats st"
)

var publicationTypes = types(one(pgtype.OIDOID), txt(2), repeat(7, pgtype.BoolOID), txt(2))

// Publications fill every field, map pubgencols' codes and push the filter
// into the read; PublicationByName matches exactly through $1.
func TestPublications(t *testing.T) {
	rows := [][]any{
		{uint32(70001), "Orders", "own", false, true, true, true, false, true, true, "s", "the orders"},
		{uint32(70002), "all", "B b", true, false, true, false, true, false, false, "", ""},
	}
	f := pgmotest.New(t)
	f.Database("app").On(publicationsMatch, func(q pgmotest.Query) pgmotest.Result {
		if strings.Contains(q.Text, "p.pubname = $1") {
			if q.Arg(0) == "Orders" {
				return rowsOf(publicationTypes, rows[0])(q)
			}
			return rowsOf(publicationTypes)(q)
		}
		return rowsOf(publicationTypes, rows...)(q)
	})
	d := f.Server().DatabaseRef("app")
	got, err := d.Publications(t.Context(), pgmo.ObjectFilter{Name: []pgmo.TextCriterion{{Op: pgmo.TextContains, Value: "r"}}})
	if err != nil {
		t.Fatal(err)
	}
	sent := f.Database("app").Queries()[0]
	if !strings.Contains(sent.Text, "pg_catalog.strpos(p.pubname, $1) > 0") || sent.Arg(0) != "r" {
		t.Errorf("filter not pushed down: %s %v", sent.Text, sent.Args)
	}
	if len(got) != 2 {
		t.Fatalf("%d publications", len(got))
	}
	want := []pgmo.Publication{
		{OID: 70001, Name: "Orders", Owner: "own", AllSequences: true, Insert: true, Update: true, Truncate: true, ViaRoot: true,
			GeneratedColumns: "stored", Comment: "the orders"},
		{OID: 70002, Name: "all", Owner: "B b", AllTables: true, Insert: true, Delete: true},
	}
	for i, p := range got {
		if p.Database() != d {
			t.Errorf("[%d].Database() = %v", i, p.Database())
		}
		g := *p
		g.SetDatabase(nil)
		if !reflect.DeepEqual(g, want[i]) {
			t.Errorf("[%d] = %+v\nwant  %+v", i, g, want[i])
		}
	}
	if n := reflect.TypeFor[pgmo.Publication]().NumField(); n != 13 {
		t.Errorf("Publication has %d fields; this test checks 13 — add the new one", n)
	}
	if a := got[0].Address(); a != (pgmo.ObjectAddress{Catalog: "pg_publication", OID: 70001}) {
		t.Errorf("Address = %+v", a)
	}

	p, err := d.PublicationByName(t.Context(), "Orders")
	if err != nil || p.Name != "Orders" || p.GeneratedColumns != "stored" {
		t.Errorf("PublicationByName = %+v, %v", p, err)
	}
	if _, err := d.PublicationByName(t.Context(), "orders"); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("PublicationByName(orders): %v, want ErrNotFound", err)
	}
	if r := d.PublicationRef("x y"); r.Name != "x y" || r.OID != 0 || r.QualifiedName() != `"x y"` || r.Database() != d {
		t.Errorf("PublicationRef = %+v", *r)
	}
}

// A release before 18 never names pubgencols, nor one before 19 puballsequences.
func TestPublicationsGatedColumns(t *testing.T) {
	for _, v := range []pgmo.ServerVersion{pgmo.PostgreSQL15, pgmo.PostgreSQL17, pgmo.PostgreSQL18, pgmo.PostgreSQL19} {
		f := pgmotest.New(t)
		f.Version = v
		f.Database("app").On(publicationsMatch, rowsOf(publicationTypes))
		if _, err := f.Server().DatabaseRef("app").Publications(t.Context(), pgmo.ObjectFilter{}); err != nil {
			t.Fatal(err)
		}
		if named := strings.Contains(f.Database("app").Queries()[0].Text, "pubgencols"); named != (v >= pgmo.PostgreSQL18) {
			t.Errorf("%s: names pubgencols = %v", v, named)
		}
		if named := strings.Contains(f.Database("app").Queries()[0].Text, "puballsequences"); named != (v >= pgmo.PostgreSQL19) {
			t.Errorf("%s: names puballsequences = %v", v, named)
		}
	}
}

var publicationTableTypes = types(one(pgtype.OIDOID), txt(2), one(pgtype.TextArrayOID), txt(1))

// A publication's tables, published tables and schemas are read by its
// name through $1, so a Ref reads them; a member without a column list has
// nil Columns.
func TestPublicationMembers(t *testing.T) {
	f := pgmotest.New(t)
	app := f.Database("app")
	app.On(publicationRelMatch, rowsOf(publicationTableTypes,
		[]any{uint32(16400), "app", "child", nil, ""},
		[]any{uint32(16390), "app", "parent", []string{"id", "name"}, "(id > 0)"}))
	app.On(publishedTablesMatch, rowsOf(publicationTableTypes,
		[]any{uint32(16400), "app", "child", []string{"id", "note"}, ""}))
	app.On(publicationNSMatch, rowsOf(txt(1), []any{"app"}, []any{"Other"}))
	p := f.Server().DatabaseRef("app").PublicationRef("Orders")

	ts, err := p.Tables(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []pgmo.PublicationTable{
		{RelationOID: 16400, Schema: "app", Name: "child"},
		{RelationOID: 16390, Schema: "app", Name: "parent", Columns: []string{"id", "name"}, RowFilter: "(id > 0)"},
	}
	if len(ts) != len(want) {
		t.Fatalf("%d tables", len(ts))
	}
	for i, tb := range ts {
		if tb.Publication() != p {
			t.Errorf("[%d].Publication() = %v", i, tb.Publication())
		}
		g := *tb
		g.SetPublication(nil)
		if !reflect.DeepEqual(g, want[i]) {
			t.Errorf("[%d] = %+v\nwant  %+v", i, g, want[i])
		}
	}
	published, err := p.PublishedTables(t.Context())
	if err != nil || len(published) != 1 || !slices.Equal(published[0].Columns, []string{"id", "note"}) {
		t.Errorf("PublishedTables = %v, %v", published, err)
	}
	if _, err := p.ExceptTables(t.Context()); err != nil {
		t.Error(err)
	}
	var except []bool
	for _, q := range app.Queries() {
		if strings.Contains(q.Text, publicationRelMatch) {
			except = append(except, strings.Contains(q.Text, "AND pr.prexcept"))
			if !strings.Contains(q.Text, "pr.prexcept") {
				t.Errorf("members and excepted tables not told apart: %s", q.Text)
			}
		}
	}
	if !slices.Equal(except, []bool{false, true}) {
		t.Errorf("Tables and ExceptTables asked for the excepted: %v", except)
	}
	schemas, err := p.Schemas(t.Context())
	if err != nil || !slices.Equal(schemas, []string{"app", "Other"}) {
		t.Errorf("Schemas = %q, %v", schemas, err)
	}
	for _, q := range app.Queries() {
		if q.Arg(0) != "Orders" {
			t.Errorf("%.60q sent %v, want the name as $1", q.Text, q.Args)
		}
	}
}

var subscriptionTypes = types(one(pgtype.OIDOID), txt(1), one(pgtype.OIDOID), txt(2), one(pgtype.BoolOID), one(pgtype.TextArrayOID),
	txt(3), one(pgtype.BoolOID), txt(2), one(pgtype.BoolOID), txt(1), repeat(2, pgtype.BoolOID), txt(1), one(pgtype.BoolOID),
	one(pgtype.OIDOID), txt(1), one(pgtype.BoolOID), one(pgtype.Int4OID), one(pgtype.BoolOID), txt(2))

// subscriptionFake answers the conninfo privilege with readable and the
// subscription read with rows.
func subscriptionFake(t *testing.T, readable bool, rows ...[]any) *pgmotest.Fake {
	f := pgmotest.New(t)
	for _, q := range []*pgmotest.Fake{f, f.Database("app")} {
		q.On(connInfoPrivMatch, rowsOf(one(pgtype.BoolOID), []any{readable}))
		q.On(subscriptionsMatch, rowsOf(subscriptionTypes, rows...))
	}
	return f
}

// Subscriptions fill every field: the streaming and two-phase codes become
// their option values, a password in the connection string is masked.
func TestSubscriptions(t *testing.T) {
	rows := [][]any{
		{uint32(80001), "Sub", uint32(16384), "app", "own", true, []string{"p1", "P 2"},
			"sub_slot", "host=pub.lan dbname=app user=rep password=s3cret", "off", true,
			"p", "e", true, "1/10", true, true, "none", true,
			uint32(70010), "remote", true, int32(1500), true, "5s", "the sub"},
		{uint32(80002), "quiet", uint32(16385), "other", "B b", false, []string{"p1"},
			"", "postgresql://pub.lan/app", "remote_apply", false,
			"f", "d", false, nil, false, false, "", false, uint32(0), "", false, int32(0), false, "", ""},
	}
	f := subscriptionFake(t, true, rows...)
	s := f.Server()
	got, err := s.Subscriptions(t.Context(), pgmo.ObjectFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%d subscriptions", len(got))
	}
	want := []pgmo.Subscription{
		{OID: 80001, Name: "Sub", DatabaseOID: 16384, Database: "app", Owner: "own", Enabled: true, Publications: []string{"p1", "P 2"},
			SlotName: "sub_slot", ConnInfo: "host=pub.lan dbname=app user=rep password=" + pgmo.MaskedPassword,
			SynchronousCommit: "off", Binary: true, Streaming: "parallel", TwoPhaseState: "enabled", DisableOnError: true,
			SkipLSN: 0x1_00000010, PasswordRequired: true, RunAsOwner: true, OriginFilter: "none", Failover: true,
			ForeignServerOID: 70010, ForeignServer: "remote", RetainDeadTuples: true, MaxRetention: 1500 * time.Millisecond,
			RetentionActive: true, WALReceiverTimeout: "5s", Comment: "the sub"},
		{OID: 80002, Name: "quiet", DatabaseOID: 16385, Database: "other", Owner: "B b", Publications: []string{"p1"},
			ConnInfo: "postgresql://pub.lan/app", SynchronousCommit: "remote_apply", Streaming: "off", TwoPhaseState: "disabled"},
	}
	for i, sub := range got {
		if sub.Server() != s {
			t.Errorf("[%d].Server() = %v", i, sub.Server())
		}
		g := *sub
		g.SetServer(nil)
		if !reflect.DeepEqual(g, want[i]) {
			t.Errorf("[%d] = %+v\nwant  %+v", i, g, want[i])
		}
	}
	if n := reflect.TypeFor[pgmo.Subscription]().NumField(); n != 28 {
		t.Errorf("Subscription has %d fields; this test checks 28 — add the new one", n)
	}
	if sent := f.Queries()[len(f.Queries())-1].Text; !strings.Contains(sent, "ss.subconninfo") {
		t.Errorf("a role that may read conninfo does not: %s", sent)
	}
}

// Before 16, substream is a boolean, whose text is "true"/"false".
func TestSubscriptionStreamingBefore16(t *testing.T) {
	row := []any{uint32(80001), "s", uint32(16384), "app", "own", true, []string{"p"},
		"s", "", "off", false, "true", "p", false, nil, false, false, "", false, uint32(0), "", false, int32(0), false, "", ""}
	f := subscriptionFake(t, true, row)
	f.Version = pgmo.PostgreSQL15
	got, err := f.Server().Subscriptions(t.Context(), pgmo.ObjectFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Streaming != "on" || got[0].TwoPhaseState != "pending" {
		t.Errorf("Streaming = %q, TwoPhaseState = %q", got[0].Streaming, got[0].TwoPhaseState)
	}
	sent := f.Queries()[len(f.Queries())-1].Text
	for _, col := range []string{"subpasswordrequired", "subrunasowner", "suborigin", "subfailover"} {
		if strings.Contains(sent, col) {
			t.Errorf("15: read names %s", col)
		}
	}
}

// A role without SELECT on subconninfo gets a read that never names it,
// and ConnInfoHidden.
func TestSubscriptionConnInfoHidden(t *testing.T) {
	row := []any{uint32(80001), "s", uint32(16384), "app", "own", true, []string{"p"},
		"s", nil, "off", false, "f", "d", false, nil, true, false, "any", false, uint32(0), "", false, int32(0), false, "", ""}
	f := subscriptionFake(t, false, row)
	got, err := f.Server().DatabaseRef("app").Subscriptions(t.Context(), pgmo.ObjectFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if !got[0].ConnInfoHidden || got[0].ConnInfo != "" {
		t.Errorf("hidden: %+v", *got[0])
	}
	if slices.ContainsFunc(f.Queries(), func(q pgmotest.Query) bool { return strings.Contains(q.Text, "pg_subscription") }) {
		t.Errorf("Database.Subscriptions read on the Server's connection: %v", f.Queries())
	}
	app := f.Database("app").Queries()
	q := app[len(app)-1]
	if strings.Contains(q.Text, "subconninfo") {
		t.Errorf("the read names subconninfo: %s", q.Text)
	}
	if !strings.Contains(q.Text, "db.datname = $1") || q.Arg(0) != "app" {
		t.Errorf("not narrowed to the database: %s %v", q.Text, q.Args)
	}
}

// SubscriptionByName matches the database and the name exactly; a Ref's
// tables are read through its database's pool by its name.
func TestSubscriptionByNameAndTables(t *testing.T) {
	row := []any{uint32(80001), "Sub", uint32(16384), "app", "own", true, []string{"p"},
		"s", "", "off", false, "f", "d", false, nil, false, false, "", false, uint32(0), "", false, int32(0), false, "", ""}
	f := pgmotest.New(t)
	f.Database("app").On(connInfoPrivMatch, rowsOf(one(pgtype.BoolOID), []any{true}))
	f.Database("app").On(subscriptionsMatch, func(q pgmotest.Query) pgmotest.Result {
		if q.Arg(0) == "app" && q.Arg(1) == "Sub" {
			return rowsOf(subscriptionTypes, row)(q)
		}
		return rowsOf(subscriptionTypes)(q)
	})
	f.Database("app").On(subscriptionRelMatch, rowsOf(types(one(pgtype.OIDOID), txt(5)),
		[]any{uint32(16390), "app", "parent", "r", "r", "1/20"},
		[]any{uint32(16400), "app", "child", "S", "i", nil}))
	d := f.Server().DatabaseRef("app")
	s, err := d.SubscriptionByName(t.Context(), "Sub")
	if err != nil || s.Name != "Sub" || s.Database != "app" {
		t.Errorf("SubscriptionByName = %+v, %v", s, err)
	}
	if _, err := d.SubscriptionByName(t.Context(), "sub"); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("SubscriptionByName(sub): %v, want ErrNotFound", err)
	}

	ref := d.SubscriptionRef("Sub")
	if ref.Name != "Sub" || ref.Database != "app" || ref.OID != 0 || ref.Server() != d.Server() {
		t.Errorf("SubscriptionRef = %+v", *ref)
	}
	ts, err := ref.Tables(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 2 || ts[0].Subscription() != ref ||
		ts[0].RelationOID != 16390 || ts[0].Schema != "app" || ts[0].Name != "parent" || ts[0].Kind != pgmo.RelationTable || ts[0].State != pgmo.SubscriptionTableReady || ts[0].LSN != 0x1_00000020 ||
		ts[1].Kind != pgmo.RelationSequence || ts[1].State != pgmo.SubscriptionTableInit || ts[1].LSN != 0 {
		t.Errorf("Tables = %+v", ts)
	}
	if n := reflect.TypeFor[pgmo.SubscriptionTable]().NumField(); n != 7 {
		t.Errorf("SubscriptionTable has %d fields; this test checks 7 — add the new one", n)
	}
	if qs := f.Database("app").Queries(); len(qs) != 5 || qs[4].Arg(0) != "Sub" {
		t.Errorf("Tables read on app's pool: %v, want one read by the name", qs)
	}
}

// Each state names itself as the documentation does.
func TestSubscriptionTableStateString(t *testing.T) {
	for s, want := range map[pgmo.SubscriptionTableState]string{
		pgmo.SubscriptionTableInit: "initialize", pgmo.SubscriptionTableDataCopy: "data copy",
		pgmo.SubscriptionTableFinishedCopy: "finished copy", pgmo.SubscriptionTableSynchronized: "synchronized",
		pgmo.SubscriptionTableReady: "ready", "x": `SubscriptionTableState("x")`,
	} {
		if got := s.String(); got != want {
			t.Errorf("%q.String() = %q, want %q", string(s), got, want)
		}
	}
}

var subWorkerTypes = types(one(pgtype.OIDOID), txt(3), repeat(2, pgtype.Int4OID), one(pgtype.OIDOID), txt(2), tz(4))

// SubscriptionWorkers fill every field; a row without a worker is PID 0
// with no type, and before 17 the type is derived from the row.
func TestSubscriptionWorkers(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	f := pgmotest.New(t)
	f.On(subWorkersMatch, rowsOf(subWorkerTypes,
		[]any{uint32(80001), "s", "app", "apply", int32(500), int32(0), uint32(0), "1/40", "1/30", t0, t0.Add(time.Second), t0.Add(2 * time.Second), t0.Add(3 * time.Second)},
		[]any{uint32(80002), "idle", "app", "", int32(0), int32(0), uint32(0), nil, nil, nil, nil, nil, t0.Add(3 * time.Second)}))
	got, err := f.Server().SubscriptionWorkers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := pgmo.SubscriptionWorker{SubscriptionOID: 80001, Subscription: "s", Database: "app", WorkerType: "apply", PID: 500,
		ReceivedLSN: 0x1_00000040, LatestEndLSN: 0x1_00000030, LatestEndTime: t0,
		LastMessageSendTime: t0.Add(time.Second), LastMessageReceiptTime: t0.Add(2 * time.Second), SampledAt: t0.Add(3 * time.Second)}
	if len(got) != 2 || *got[0] != want {
		t.Fatalf("workers = %+v\nwant      %+v", got, want)
	}
	if w := got[1]; w.PID != 0 || w.WorkerType != "" || w.ReceivedLSN != 0 || !w.LatestEndTime.IsZero() {
		t.Errorf("idle = %+v", *w)
	}

	for v, rowWant := range map[pgmo.ServerVersion]string{pgmo.PostgreSQL15: "table synchronization", pgmo.PostgreSQL16: "parallel apply"} {
		f := pgmotest.New(t)
		f.Version = v
		leader, rel := int32(0), uint32(16390)
		if v == pgmo.PostgreSQL16 {
			leader, rel = 500, 0
		}
		f.On(subWorkersMatch, rowsOf(subWorkerTypes,
			[]any{uint32(80001), "s", "app", "", int32(501), leader, rel, nil, nil, nil, nil, nil, t0}))
		got, err := f.Server().SubscriptionWorkers(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got[0].WorkerType != rowWant {
			t.Errorf("%s: WorkerType = %q, want %q", v, got[0].WorkerType, rowWant)
		}
		sent := f.Queries()[len(f.Queries())-1].Text
		if strings.Contains(sent, "st.worker_type") || (v == pgmo.PostgreSQL15) == strings.Contains(sent, "st.leader_pid") {
			t.Errorf("%s: gated columns in %s", v, sent)
		}
	}
}

// SubscriptionStats fill every field; before 18 the conflict counters are
// never named.
func TestSubscriptionStats(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	statTypes := types(one(pgtype.OIDOID), txt(2), i8(11), tz(1))
	f := pgmotest.New(t)
	f.On(subscriptionStatMatch, rowsOf(statTypes,
		[]any{uint32(80001), "s", "app", int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), int64(7), int64(8), int64(9), int64(10), int64(11), t0}))
	got, err := f.Server().SubscriptionStats(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := pgmo.SubscriptionStats{SubscriptionOID: 80001, Subscription: "s", Database: "app", ApplyErrorCount: 1, SyncErrorCount: 2, SyncSequenceErrorCount: 3,
		ConflictInsertExists: 4, ConflictUpdateOriginDiffers: 5, ConflictUpdateExists: 6, ConflictUpdateMissing: 7,
		ConflictDeleteOriginDiffers: 8, ConflictDeleteMissing: 9, ConflictMultipleUniqueConflicts: 10, ConflictUpdateDeleted: 11, StatsReset: t0}
	if len(got) != 1 || *got[0] != want {
		t.Errorf("stats = %+v\nwant    %+v", got, want)
	}

	f = pgmotest.New(t)
	f.Version = pgmo.PostgreSQL17
	f.On(subscriptionStatMatch, rowsOf(statTypes))
	if _, err := f.Server().SubscriptionStats(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sent := f.Queries()[len(f.Queries())-1].Text; strings.Contains(sent, "confl_") {
		t.Errorf("17: read names a conflict counter: %s", sent)
	}
}

// DROP and CREATE of a table ends by putting it back in the publications the
// read gives, under the name the script writes — by SET of the whole EXCEPT
// list where it is one left out; the other verbs do not read them.
func TestScriptTablePublications(t *testing.T) {
	const match = "WHERE pr.prrelid = $1"
	for _, tc := range []struct {
		o    pgmo.ScriptOptions
		want string
	}{
		{pgmo.ScriptOptions{Verb: pgmo.ScriptDropAndCreate, SchemaQualify: true}, "DROP TABLE app.kid;\n\nCREATE TABLE app.kid ();\n\n" +
			"ALTER PUBLICATION \"My pub\" ADD TABLE ONLY app.kid (id, \"My col\") WHERE ((id > 0));\n\nALTER PUBLICATION p ADD TABLE ONLY app.kid;\n\n" +
			"ALTER PUBLICATION x SET ALL TABLES EXCEPT (TABLE ONLY app.kid, TABLE ONLY o.\"T\"), ALL SEQUENCES;\n"},
		{pgmo.ScriptOptions{Verb: pgmo.ScriptDropAndCreate}, "DROP TABLE kid;\n\nCREATE TABLE kid ();\n\n" +
			"ALTER PUBLICATION \"My pub\" ADD TABLE ONLY kid (id, \"My col\") WHERE ((id > 0));\n\nALTER PUBLICATION p ADD TABLE ONLY kid;\n\n" +
			"ALTER PUBLICATION x SET ALL TABLES EXCEPT (TABLE ONLY kid, TABLE ONLY o.\"T\"), ALL SEQUENCES;\n"},
		{pgmo.ScriptOptions{Verb: pgmo.ScriptCreate}, "CREATE TABLE kid ();\n"},
		{pgmo.ScriptOptions{Verb: pgmo.ScriptAlter}, "CREATE TABLE kid ();\n"},
		{pgmo.ScriptOptions{Verb: pgmo.ScriptDrop}, "DROP TABLE kid;\n"},
	} {
		f := pgmotest.New(t)
		app := f.Database("app")
		app.On(sequenceMatch, rowsOf(sequenceTypes))
		app.On("FROM pg_catalog.pg_class c\nJOIN", rowsOf(tableTypes, []any{uint32(30001), "app", "kid", "own", false, "",
			"r", "p", false, "", "", nil, nil, "", nil, false, false, int64(0), true,
			nil, nil, nil, nil, "", "d", false, "", "", "heap", ""}))
		app.On(match, rowsOf(types(txt(1), repeat(2, pgtype.BoolOID), one(pgtype.TextArrayOID), txt(1)),
			[]any{"My pub", false, false, []string{"id", "My col"}, "(id > 0)"}, []any{"p", false, false, nil, ""}, []any{"x", true, true, nil, ""}))
		app.On("AND pr.prexcept", rowsOf(publicationTableTypes,
			[]any{uint32(30001), "app", "kid", nil, ""}, []any{uint32(30002), "o", "T", nil, ""}))
		app.OnFunc(func(q pgmotest.Query) bool {
			return strings.HasPrefix(q.Text, "SELECT") || strings.HasPrefix(q.Text, "WITH")
		}, rowsOf(nil))
		got, err := pgmo.NewScripter(f.Server().DatabaseRef("app"), tc.o).ScriptTable(t.Context(), "app", "kid")
		if err != nil || got != tc.want {
			t.Errorf("%s: err %v, script\n%s\nwant\n%s", tc.o.Verb, err, got, tc.want)
		}
		read := false
		for _, q := range app.Queries() {
			if strings.Contains(q.Text, match) {
				read = true
				if q.Arg(0) != pgmo.OID(30001) && q.Arg(0) != uint32(30001) {
					t.Errorf("publications not keyed by the table's OID: %v", q.Args)
				}
			}
		}
		if read != (tc.o.Verb == pgmo.ScriptDropAndCreate) {
			t.Errorf("%s: publications read: %v", tc.o.Verb, read)
		}
	}
}
