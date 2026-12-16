package pgmo_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// cronSetupTypes are Database.Cron's column types, in SELECT order.
var cronSetupTypes = types(one(pgtype.BoolOID), txt(1), repeat(2, pgtype.BoolOID), txt(3),
	repeat(3, pgtype.BoolOID), txt(1), repeat(3, pgtype.BoolOID))

// cronJobTypes are a job row's, with its latest run.
var cronJobTypes = types(i8(1), txt(5), txt(1), one(pgtype.Int4OID), one(pgtype.BoolOID), i8(1), txt(2), tz(2))

// cronRunTypes are a history row's.
var cronRunTypes = types(i8(2), txt(1), one(pgtype.Int4OID), txt(5), tz(2))

// cronReady is the setup of the lab's cron database, seen by a superuser.
var cronReady = []any{true, "1.6", true, true, "crondb", "GMT", "5", true, true, false, "localhost", true, true, true}

// cronFake answers the setup read in database crondb with row.
func cronFake(t *testing.T, row []any) (*pgmotest.Fake, *pgmotest.Fake) {
	f := pgmotest.New(t)
	other := f.Database("crondb")
	other.On("pg_catalog.pg_extension x", rowsOf(cronSetupTypes, row))
	return f, other
}

// The setup read fills every field; Available names what is missing, and a
// missing piece is no error of the read.
func TestCronSetup(t *testing.T) {
	f, _ := cronFake(t, cronReady)
	c, err := f.Server().DatabaseRef("crondb").Cron(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := pgmo.Cron{Installed: true, Version: "1.6", SettingsVisible: true, Preloaded: true, DatabaseName: "crondb",
		Timezone: "GMT", MaxRunningJobs: 5, UseBackgroundWorkers: true, LogRun: true, Host: "localhost",
		CanRead: true, CanScheduleInDatabase: true, CanAlterJob: true}
	got := *c
	got = withDB(got, want)
	if got != want || c.Available() != nil || c.Database().Name != "crondb" {
		t.Errorf("setup = %+v, available %v", *c, c.Available())
	}

	for _, tc := range []struct {
		name string
		row  []any
		is   error
		says string
	}{
		{"elsewhere", []any{false, "", true, true, "other", "GMT", "5", true, true, false, "", false, false, false},
			pgmo.ErrUnsupported, `cron.database_name is "other"`},
		{"not installed", []any{false, "", false, false, "", "", "", false, false, false, "", false, false, false},
			pgmo.ErrUnsupported, "CREATE EXTENSION"},
		{"too old", []any{true, "1.3", true, true, "crondb", "", "5", false, true, true, "", true, false, false},
			pgmo.ErrUnsupportedVersion, "UPDATE"},
	} {
		f, other := cronFake(t, tc.row)
		c, err := f.Server().DatabaseRef("crondb").Cron(t.Context())
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := c.Available(); !errors.Is(err, tc.is) || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: Available = %v", tc.name, err)
		}
		for what, read := range map[string]func() error{
			"Jobs":       func() error { _, err := c.Jobs(t.Context()); return err },
			"JobByID":    func() error { _, err := c.JobByID(t.Context(), 1); return err },
			"JobByName":  func() error { _, err := c.JobByName(t.Context(), "j"); return err },
			"JobHistory": func() error { _, err := c.JobHistory(t.Context(), 0); return err },
		} {
			if err := read(); !errors.Is(err, tc.is) {
				t.Errorf("%s: %s = %v", tc.name, what, err)
			}
		}
		if n := len(other.Queries()); n != 1 {
			t.Errorf("%s: %d statements, want the setup read alone", tc.name, n)
		}
	}
	if err := f.Server().DatabaseRef("crondb").CronRef().Available(); !errors.Is(err, pgmo.ErrHandleNotLoaded) {
		t.Errorf("a Ref's Available = %v", err)
	}
}

// withDB returns got with nothing to compare but the exported fields: the
// unexported handle state differs by construction.
func withDB(got, want pgmo.Cron) pgmo.Cron {
	w := want
	w.Installed, w.Version, w.SettingsVisible, w.Preloaded, w.DatabaseName = got.Installed, got.Version, got.SettingsVisible, got.Preloaded, got.DatabaseName
	w.Timezone, w.MaxRunningJobs, w.UseBackgroundWorkers, w.LogRun, w.LogStatement, w.Host = got.Timezone, got.MaxRunningJobs, got.UseBackgroundWorkers, got.LogRun, got.LogStatement, got.Host
	w.CanRead, w.CanScheduleInDatabase, w.CanAlterJob = got.CanRead, got.CanScheduleInDatabase, got.CanAlterJob
	return w
}

// Server.Cron reads the database cron.database_name names; when the setting
// is hidden or absent, the connected one.
func TestServerCron(t *testing.T) {
	f := pgmotest.New(t)
	f.On("cron.database_name'), ''", rowsOf(txt(1), []any{"crondb"}))
	f.Database("crondb").On("pg_catalog.pg_extension x", rowsOf(cronSetupTypes, cronReady))
	c, err := f.Server().Cron(t.Context())
	if err != nil || c.Database().Name != "crondb" || !c.Installed {
		t.Fatalf("Cron = %+v, %v", c, err)
	}

	f = pgmotest.New(t)
	f.On("cron.database_name'), ''", rowsOf(txt(1), []any{""}))
	f.On("pg_catalog.pg_extension x", rowsOf(cronSetupTypes,
		[]any{false, "", false, false, "", "", "", false, false, false, "", false, false, false}))
	c, err = f.Server().Cron(t.Context())
	if err != nil || c.Database().Name != pgmotest.DefaultDatabase || c.Installed || c.SettingsVisible {
		t.Fatalf("hidden setting: Cron = %+v, %v", c, err)
	}
}

// Jobs fills every field, the latest run's included, and a job never run
// has zero run fields; a Ref reads unchecked.
func TestCronJobs(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 9, 0, 0, 0, time.Local)
	f := pgmotest.New(t)
	other := f.Database("crondb")
	other.On("FROM cron.job j", rowsOf(cronJobTypes,
		[]any{int64(3), "nightly", "0 3 * * *", "VACUUM", "app", "alice", "localhost", int32(5432), true,
			int64(41), "running", "", t0, nil},
		[]any{int64(4), "", "30 seconds", "SELECT 1", "crondb", "bob", "localhost", int32(5432), false,
			int64(0), "", "", nil, nil}))
	c := f.Server().DatabaseRef("crondb").CronRef()
	jobs, err := c.Jobs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 {
		t.Fatalf("%d jobs", len(jobs))
	}
	j := jobs[0]
	if j.JobID != 3 || j.Name != "nightly" || j.Schedule != "0 3 * * *" || j.Command != "VACUUM" || j.Database != "app" ||
		j.Username != "alice" || j.NodeName != "localhost" || j.NodePort != 5432 || !j.Active || j.LastRunID != 41 ||
		j.LastRunStatus != pgmo.CronRunRunning || !j.LastRunStart.Equal(t0) || !j.LastRunEnd.IsZero() || !j.Running() || j.Cron() != c {
		t.Errorf("job = %+v", *j)
	}
	if j := jobs[1]; j.Name != "" || j.Active || j.LastRunID != 0 || j.LastRunStatus != "" || !j.LastRunStart.IsZero() || j.Running() {
		t.Errorf("unnamed, never run = %+v", *j)
	}
	q := other.Queries()
	if len(q) != 1 || !strings.Contains(q[0].Text, "pg_catalog.max(d.runid)") || !strings.HasSuffix(q[0].Text, "ORDER BY j.jobid") {
		t.Errorf("statements: %v", q)
	}
}

// JobByID binds the id; JobByName binds the name and tells none, one and
// two users' jobs of that name apart.
func TestCronJobByIDAndName(t *testing.T) {
	row := func(id int64, user string) []any {
		return []any{id, "j", "@daily", "SELECT 1", "crondb", user, "localhost", int32(5432), true, int64(0), "", "", nil, nil}
	}
	f := pgmotest.New(t)
	other := f.Database("crondb")
	other.On("j.jobid = $1", func(q pgmotest.Query) pgmotest.Result {
		if q.Arg(0) == int64(3) {
			return pgmotest.Result{Types: cronJobTypes, Rows: [][]any{row(3, "alice")}}
		}
		return pgmotest.Result{Types: cronJobTypes}
	})
	other.On("j.jobname = $1", func(q pgmotest.Query) pgmotest.Result {
		switch q.Arg(0) {
		case "one":
			return pgmotest.Result{Types: cronJobTypes, Rows: [][]any{row(3, "alice")}}
		case "two":
			return pgmotest.Result{Types: cronJobTypes, Rows: [][]any{row(3, "alice"), row(5, "bob")}}
		}
		return pgmotest.Result{Types: cronJobTypes}
	})
	c := f.Server().DatabaseRef("crondb").CronRef()
	ctx := t.Context()
	if j, err := c.JobByID(ctx, 3); err != nil || j.JobID != 3 || j.Username != "alice" {
		t.Errorf("JobByID(3) = %+v, %v", j, err)
	}
	if _, err := c.JobByID(ctx, 9); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("JobByID(9) = %v, want ErrNotFound", err)
	}
	if j, err := c.JobByName(ctx, "one"); err != nil || j.JobID != 3 {
		t.Errorf("JobByName(one) = %+v, %v", j, err)
	}
	if _, err := c.JobByName(ctx, "two"); !errors.Is(err, pgmo.ErrAmbiguous) {
		t.Errorf("JobByName(two) = %v, want ErrAmbiguous", err)
	}
	if _, err := c.JobByName(ctx, "none"); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("JobByName(none) = %v, want ErrNotFound", err)
	}
}

// The history reads fill every field, bind every filter, default the limit
// to 100 and read newest first; History needs the job's id.
func TestCronJobHistory(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 9, 0, 0, 0, time.Local)
	f := pgmotest.New(t)
	other := f.Database("crondb")
	other.On("FROM cron.job_run_details d", rowsOf(cronRunTypes,
		[]any{int64(42), int64(3), "nightly", int32(777), "app", "alice", "VACUUM", "failed", "ERROR: boom", t0, t0.Add(1500 * time.Millisecond)},
		[]any{int64(41), int64(0), "", int32(0), "", "", "", "starting", "", nil, nil}))
	c := f.Server().DatabaseRef("crondb").CronRef()
	ctx := t.Context()

	runs, err := c.JobHistory(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 2 {
		t.Fatalf("%d runs", len(runs))
	}
	want := pgmo.CronJobRun{RunID: 42, JobID: 3, JobName: "nightly", PID: 777, Database: "app", Username: "alice",
		Command: "VACUUM", Status: pgmo.CronRunFailed, Message: "ERROR: boom", Start: t0, End: t0.Add(1500 * time.Millisecond)}
	if *runs[0] != want || runs[0].Duration() != 1500*time.Millisecond {
		t.Errorf("run = %+v\nwant  %+v", *runs[0], want)
	}
	if r := runs[1]; r.Status != pgmo.CronRunStarting || !r.Status.Running() || r.Duration() != 0 || !r.Start.IsZero() {
		t.Errorf("starting run = %+v", *r)
	}
	q := other.Queries()
	if len(q) != 1 || !strings.HasSuffix(q[0].Text, "ORDER BY d.runid DESC\nLIMIT $1") || !slices.Equal(q[0].Args, []any{100}) {
		t.Errorf("JobHistory: %q %v", q[0].Text, q[0].Args)
	}

	since, until := t0.Add(-time.Hour), t0
	if _, err := c.SearchJobHistory(ctx, pgmo.CronJobHistoryFilter{JobID: 3, Since: since, Until: until,
		Statuses: []pgmo.CronRunStatus{pgmo.CronRunFailed}, Max: 7}); err != nil {
		t.Fatal(err)
	}
	q = other.Queries()
	last := q[len(q)-1]
	for _, frag := range []string{"d.jobid = $1::bigint", "d.start_time >= $2::pg_catalog.timestamptz",
		"d.start_time <= $3::pg_catalog.timestamptz", "d.status = ANY ($4::pg_catalog.text[])", "LIMIT $5"} {
		if !strings.Contains(last.Text, frag) {
			t.Errorf("search: %q lacks %q", last.Text, frag)
		}
	}
	if len(last.Args) != 5 || last.Args[0] != int64(3) || last.Args[1] != since || last.Args[2] != until ||
		!slices.Equal(last.Args[3].([]string), []string{"failed"}) || last.Args[4] != 7 {
		t.Errorf("search args = %v", last.Args)
	}

	if _, err := c.JobRef(3).History(ctx, 2); err != nil {
		t.Fatal(err)
	}
	q = other.Queries()
	if last := q[len(q)-1]; last.Args[0] != int64(3) || last.Args[1] != 2 {
		t.Errorf("History args = %v", last.Args)
	}
	if _, err := c.JobRef(0).History(ctx, 0); !errors.Is(err, pgmo.ErrInvalidRequest) {
		t.Errorf("History without an id = %v, want ErrInvalidRequest", err)
	}
}

// CreateJob reads the job back by the id cron.schedule returns, and runs in
// the cron database, never retried.
func TestCronCreateJobReadsBack(t *testing.T) {
	f := pgmotest.New(t)
	other := f.Database("crondb")
	other.On("SELECT cron.schedule(", rowsOf(i8(1), []any{int64(12)}))
	other.On("j.jobid = $1", rowsOf(cronJobTypes,
		[]any{int64(12), "nj", "@daily", "SELECT 1", "crondb", "radu", "localhost", int32(5432), true, int64(0), "", "", nil, nil}))
	c := f.Server().DatabaseRef("crondb").CronRef()
	before := len(f.Queries()) // the connect's own
	j, err := c.CreateJob(t.Context(), pgmo.CreateCronJobRequest{Name: "nj", Schedule: "@daily", Command: "SELECT 1"})
	if err != nil || j.JobID != 12 || j.Username != "radu" {
		t.Fatalf("CreateJob = %+v, %v", j, err)
	}
	if q := other.Queries(); len(q) != 2 || q[0].Arg(0) != "nj" || q[1].Arg(0) != int64(12) {
		t.Errorf("statements: %v", q)
	}
	if n := len(f.Queries()) - before; n != 0 {
		t.Errorf("%d statements on the connected database", n)
	}
}

// Every pg_cron write binds its values and names the job by id; nothing is
// quoted by hand.
func TestScriptCronWrites(t *testing.T) {
	f := pgmotest.New(t)
	c := f.Server().DatabaseRef("crondb").CronRef()
	job := c.JobRef(7)
	runScriptCasesIn(t, f, "crondb", []scriptCase{
		{"unnamed", func(ctx context.Context) error {
			_, err := c.CreateJob(ctx, pgmo.CreateCronJobRequest{Schedule: "*/5 * * * *", Command: "SELECT 'x'"})
			return err
		}, `SELECT cron.schedule('*/5 * * * *', 'SELECT ''x''')`},
		{"named", func(ctx context.Context) error {
			_, err := c.CreateJob(ctx, pgmo.CreateCronJobRequest{Name: "Nightly", Schedule: "@daily", Command: "VACUUM"})
			return err
		}, `SELECT cron.schedule('Nightly', '@daily', 'VACUUM')`},
		{"in another database", func(ctx context.Context) error {
			_, err := c.CreateJob(ctx, pgmo.CreateCronJobRequest{Name: "n", Schedule: "@daily", Command: "VACUUM", Database: "app"})
			return err
		}, `SELECT cron.schedule_in_database('n', '@daily', 'VACUUM', 'app', NULL::pg_catalog.text, true::boolean)`},
		{"inactive, as another user", func(ctx context.Context) error {
			_, err := c.CreateJob(ctx, pgmo.CreateCronJobRequest{Name: "n", Schedule: "@daily", Command: "VACUUM", Username: "bob", Inactive: true})
			return err
		}, `SELECT cron.schedule_in_database('n', '@daily', 'VACUUM', 'crondb', 'bob'::pg_catalog.text, false::boolean)`},
		{"alter all", func(ctx context.Context) error {
			return job.Alter(ctx, pgmo.CronJobChanges{Schedule: new("@hourly"), Command: new("SELECT 2"),
				Database: new("app"), Username: new("bob"), Active: new(false)})
		}, `SELECT cron.alter_job(job_id => 7::bigint, schedule => '@hourly'::pg_catalog.text, command => 'SELECT 2'::pg_catalog.text, ` +
			`database => 'app'::pg_catalog.text, username => 'bob'::pg_catalog.text, active => false::boolean)`},
		{"enable", func(ctx context.Context) error { return job.SetEnabled(ctx, true) },
			`SELECT cron.alter_job(job_id => 7::bigint, active => true::boolean)`},
		{"unschedule", func(ctx context.Context) error { return job.Drop(ctx) }, `SELECT cron.unschedule(7::bigint)`},
	})
}

// Requests pg_cron cannot take, and writes on a handle without an id, are
// refused before anything is sent; an empty change sends nothing.
func TestCronWriteRefusals(t *testing.T) {
	f := pgmotest.New(t)
	other := f.Database("crondb")
	c := f.Server().DatabaseRef("crondb").CronRef()
	before := len(f.Queries()) // the connect's own
	ctx := t.Context()
	for name, call := range map[string]func() error{
		"no schedule": func() error {
			_, err := c.CreateJob(ctx, pgmo.CreateCronJobRequest{Name: "n", Command: "SELECT 1"})
			return err
		},
		"no command": func() error {
			_, err := c.CreateJob(ctx, pgmo.CreateCronJobRequest{Name: "n", Schedule: "@daily"})
			return err
		},
		"unnamed elsewhere": func() error {
			_, err := c.CreateJob(ctx, pgmo.CreateCronJobRequest{Schedule: "@daily", Command: "SELECT 1", Database: "app"})
			return err
		},
		"unnamed inactive": func() error {
			_, err := c.CreateJob(ctx, pgmo.CreateCronJobRequest{Schedule: "@daily", Command: "SELECT 1", Inactive: true})
			return err
		},
		"alter without id":   func() error { return c.JobRef(0).Alter(ctx, pgmo.CronJobChanges{Active: new(true)}) },
		"enable without id":  func() error { return c.JobRef(0).SetEnabled(ctx, true) },
		"drop without id":    func() error { return c.JobRef(0).Drop(ctx) },
		"history without id": func() error { _, err := c.JobRef(0).History(ctx, 0); return err },
	} {
		if err := call(); !errors.Is(err, pgmo.ErrInvalidRequest) {
			t.Errorf("%s: %v, want ErrInvalidRequest", name, err)
		}
	}
	if err := c.JobRef(7).Alter(ctx, pgmo.CronJobChanges{}); err != nil {
		t.Errorf("empty Alter: %v", err)
	}
	if n := len(other.Queries()) + len(f.Queries()) - before; n != 0 {
		t.Errorf("%d statements sent", n)
	}
}
