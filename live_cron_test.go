//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/radix29/pgmo/pgsql"
)

// TestLiveCron finds pg_cron's database through Server.Cron, schedules jobs
// of its own — named, unnamed, inactive in another database — reads them by
// listing, id and name, changes and disables one, lets a job run every
// second and reads its runs back through each history read, checks a plain
// role without USAGE on schema cron is refused by the server, and finally
// unschedules every job and deletes their runs: the lab's other jobs are
// never touched. Needs pg_cron preloaded and installed in the database
// cron.database_name names, as on the lab clusters. P14.4.
func TestLiveCron(t *testing.T) {
	admin, ctx, done := liveDBTimeout(t, 2*time.Minute)
	t.Cleanup(done)
	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, ApplicationName: "pgmo - live pg_cron"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	c, err := s.Cron(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Available(); err != nil {
		t.Skipf("pg_cron is not usable here: %v", err)
	}
	var version string
	if err := admin.QueryRow(ctx, "SELECT extversion FROM pg_catalog.pg_extension WHERE extname = 'pg_cron'").Scan(&version); err != nil {
		t.Logf("the -livedb database is not pg_cron's: %v", err)
	}
	if !c.Installed || c.Version == "" || (version != "" && c.Version != version) || !c.SettingsVisible || !c.Preloaded ||
		c.DatabaseName != c.Database().Name || c.MaxRunningJobs <= 0 || c.Host == "" ||
		!c.CanRead || !c.CanScheduleInDatabase || !c.CanAlterJob {
		t.Errorf("setup = %+v", *c)
	}
	cronDB := c.Database().Name

	// A database without the extension reports it, naming pg_cron's.
	if other := s.DatabaseRef("postgres"); cronDB != "postgres" {
		oc, err := other.Cron(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := oc.Available(); !errors.Is(err, ErrUnsupported) || oc.Installed || oc.DatabaseName != cronDB {
			t.Errorf("postgres: %+v, Available %v", *oc, err)
		}
	}

	prefix := fmt.Sprintf("pgmo_live_cron_%d", time.Now().UnixNano())
	var ids []int64
	t.Cleanup(func() {
		bg := context.Background()
		for _, id := range ids {
			if err := c.JobRef(id).Drop(bg); err != nil {
				t.Errorf("unschedule %d: %v", id, err)
			}
		}
		if _, err := s.DatabaseQuerier(cronDB).Exec(bg, "DELETE FROM cron.job_run_details WHERE jobid = ANY ($1::bigint[])", ids); err != nil {
			t.Errorf("delete the runs: %v", err)
		}
	})
	create := func(req CreateCronJobRequest) *CronJob {
		t.Helper()
		j, err := c.CreateJob(ctx, req)
		if err != nil {
			t.Fatalf("CreateJob(%+v): %v", req, err)
		}
		if !slices.Contains(ids, j.JobID) { // a name scheduled again keeps its id
			ids = append(ids, j.JobID)
		}
		return j
	}

	named := create(CreateCronJobRequest{Name: prefix + "_named", Schedule: "0 3 * * *", Command: "SELECT 1"})
	if named.JobID == 0 || named.Name != prefix+"_named" || named.Database != cronDB || named.Username == "" ||
		!named.Active || named.LastRunID != 0 || named.NodePort == 0 {
		t.Errorf("named = %+v", *named)
	}
	unnamed := create(CreateCronJobRequest{Schedule: "0 4 * * *", Command: "SELECT 2"})
	if unnamed.Name != "" || unnamed.Schedule != "0 4 * * *" {
		t.Errorf("unnamed = %+v", *unnamed)
	}
	elsewhere := create(CreateCronJobRequest{Name: prefix + "_elsewhere", Schedule: "@daily", Command: "SELECT 3",
		Database: "postgres", Inactive: true})
	if elsewhere.Database != "postgres" || elsewhere.Active {
		t.Errorf("elsewhere = %+v", *elsewhere)
	}
	// The same name replaces the job in place.
	again := create(CreateCronJobRequest{Name: prefix + "_named", Schedule: "0 5 * * *", Command: "SELECT 1"})
	if again.JobID != named.JobID || again.Schedule != "0 5 * * *" {
		t.Errorf("rescheduled = %+v, want job %d", *again, named.JobID)
	}
	// pg_cron checks the schedule.
	if _, err := c.CreateJob(ctx, CreateCronJobRequest{Name: prefix + "_bad", Schedule: "nonsense", Command: "SELECT 1"}); err == nil {
		t.Error("a bad schedule was accepted")
	}

	jobs, err := c.Jobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{named.JobID, unnamed.JobID, elsewhere.JobID} {
		if !slices.ContainsFunc(jobs, func(j *CronJob) bool { return j.JobID == id }) {
			t.Errorf("job %d not listed", id)
		}
	}
	if j, err := c.JobByName(ctx, prefix+"_elsewhere"); err != nil || j.JobID != elsewhere.JobID {
		t.Errorf("JobByName = %+v, %v", j, err)
	}
	if _, err := c.JobByName(ctx, prefix+"_none"); !errors.Is(err, ErrNotFound) {
		t.Errorf("JobByName(none) = %v, want ErrNotFound", err)
	}
	if _, err := c.JobByID(ctx, -1); !errors.Is(err, ErrNotFound) {
		t.Errorf("JobByID(-1) = %v, want ErrNotFound", err)
	}

	// Alter through a Ref; SetEnabled; both read back.
	ref := c.JobRef(named.JobID)
	if err := ref.Alter(ctx, CronJobChanges{Schedule: new("0 6 * * *"), Command: new("SELECT 4"), Database: new("postgres")}); err != nil {
		t.Fatal(err)
	}
	if ref.Schedule != "0 6 * * *" || ref.Command != "SELECT 4" || ref.Database != "postgres" {
		t.Errorf("Alter did not mirror: %+v", *ref)
	}
	if err := named.SetEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	if j, err := c.JobByID(ctx, named.JobID); err != nil || j.Schedule != "0 6 * * *" || j.Command != "SELECT 4" ||
		j.Database != "postgres" || j.Active || named.Active {
		t.Errorf("after Alter and SetEnabled: %+v, %v", j, err)
	}

	// A job running every second; its runs read back.
	tick := create(CreateCronJobRequest{Name: prefix + "_tick", Schedule: "1 seconds", Command: "SELECT 5"})
	var runs []*CronJobRun
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		if runs, err = tick.History(ctx, 0); err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(runs, func(r *CronJobRun) bool { return !r.Status.Running() }) {
			break
		}
	}
	if err := tick.SetEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(runs, func(r *CronJobRun) bool { return !r.Status.Running() })
	if i < 0 {
		t.Fatalf("no finished run in 30 s: %+v", runs)
	}
	r := runs[i]
	// The lab's libpq connections fail without a password; background
	// workers succeed. Either is a finished run.
	if r.JobID != tick.JobID || r.JobName != tick.Name || r.RunID == 0 || r.Command != "SELECT 5" || r.Database != cronDB ||
		r.Username == "" || r.Start.IsZero() || r.End.Before(r.Start) ||
		(r.Status != CronRunSucceeded && r.Status != CronRunFailed) || (r.Status == CronRunSucceeded && r.Message != "SELECT 1") {
		t.Errorf("run = %+v", *r)
	}
	t.Logf("run %d: %s %q in %v", r.RunID, r.Status, r.Message, r.Duration())
	for j := 1; j < len(runs); j++ {
		if runs[j].RunID >= runs[j-1].RunID {
			t.Errorf("history not newest first: %d after %d", runs[j].RunID, runs[j-1].RunID)
		}
	}
	if all, err := c.JobHistory(ctx, 1000); err != nil || !slices.ContainsFunc(all, func(x *CronJobRun) bool { return x.RunID == r.RunID }) {
		t.Errorf("JobHistory: %d runs, %v", len(all), err)
	}
	found, err := c.SearchJobHistory(ctx, CronJobHistoryFilter{JobID: tick.JobID, Since: r.Start, Until: r.Start,
		Statuses: []CronRunStatus{r.Status}, Max: 1})
	if err != nil || len(found) != 1 || found[0].RunID != r.RunID {
		t.Errorf("SearchJobHistory = %+v, %v", found, err)
	}
	if none, err := c.SearchJobHistory(ctx, CronJobHistoryFilter{JobID: tick.JobID, Since: time.Now().Add(time.Hour)}); err != nil || len(none) != 0 {
		t.Errorf("SearchJobHistory in the future = %+v, %v", none, err)
	}
	if j, err := c.JobByID(ctx, tick.JobID); err != nil || j.LastRunID < r.RunID || j.LastRunStatus == "" {
		t.Errorf("tick's latest run = %+v, %v", j, err)
	}

	// A plain role: no USAGE on schema cron, no settings — the server
	// refuses the reads; nothing hides the refusal.
	weak := prefix + "_weak"
	if _, err := admin.Exec(ctx, "CREATE ROLE "+pgsql.QuoteIdent(weak)+" NOLOGIN"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP ROLE "+pgsql.QuoteIdent(weak)); err != nil {
			t.Errorf("drop role: %v", err)
		}
	})
	if s.CurrentDatabase() != cronDB {
		t.Logf("the -livedb database is not %s: the plain role is not checked", cronDB)
		return
	}
	err = s.InTransaction(ctx, func(ctx context.Context) error {
		if _, err := s.on(ctx).Exec(ctx, "SET LOCAL ROLE "+pgsql.QuoteIdent(weak)); err != nil {
			return err
		}
		wc, err := s.Cron(ctx)
		if err != nil {
			return err
		}
		if wc.SettingsVisible || wc.Preloaded || wc.DatabaseName != "" || wc.CanRead || wc.CanScheduleInDatabase || wc.CanAlterJob ||
			!wc.Installed || wc.Available() != nil {
			t.Errorf("as %s: %+v", weak, *wc)
		}
		if _, err := wc.Jobs(ctx); !IsPermissionDenied(err) {
			t.Errorf("Jobs as %s: %v, want a permission error", weak, err)
		}
		return errors.New("roll back")
	})
	if err == nil || err.Error() != "roll back" {
		t.Fatalf("InTransaction as %s: %v", weak, err)
	}

	// Granted USAGE, the role reads — its own jobs and runs alone (row-level
	// security), none here — and still may not alter a job.
	err = s.InTransaction(ctx, func(ctx context.Context) error {
		if _, err := s.on(ctx).Exec(ctx, "GRANT USAGE ON SCHEMA cron TO "+pgsql.QuoteIdent(weak)+"; SET LOCAL ROLE "+pgsql.QuoteIdent(weak)); err != nil {
			return err
		}
		wc, err := s.Cron(ctx)
		if err != nil {
			return err
		}
		if !wc.CanRead || wc.CanAlterJob || wc.CanScheduleInDatabase {
			t.Errorf("as %s with USAGE: %+v", weak, *wc)
		}
		if jobs, err := wc.Jobs(ctx); err != nil || len(jobs) != 0 {
			t.Errorf("Jobs as %s with USAGE: %d jobs, %v; want its own, none", weak, len(jobs), err)
		}
		if runs, err := wc.JobHistory(ctx, 0); err != nil || len(runs) != 0 {
			t.Errorf("JobHistory as %s with USAGE: %d runs, %v; want its own, none", weak, len(runs), err)
		}
		if _, err := wc.JobByID(ctx, tick.JobID); !errors.Is(err, ErrNotFound) {
			t.Errorf("JobByID of another's job as %s: %v, want ErrNotFound", weak, err)
		}
		if err := wc.JobRef(tick.JobID).SetEnabled(ctx, true); !IsPermissionDenied(err) {
			t.Errorf("SetEnabled as %s: %v, want a permission error", weak, err)
		}
		return errors.New("roll back")
	})
	if err == nil || err.Error() != "roll back" {
		t.Fatalf("InTransaction as %s with USAGE: %v", weak, err)
	}
}
