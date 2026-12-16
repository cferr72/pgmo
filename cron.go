package pgmo

// cron.go is pg_cron: the job scheduler an extension adds, PostgreSQL's
// nearest thing to SQL Server Agent (gosmo's agent_job.go and
// agent_job_history.go, whose names it follows). P14.4.
//
// pg_cron lives in one database per cluster. Its module, loaded at server
// start (shared_preload_libraries), runs a launcher connected to the
// database cron.database_name names, and CREATE EXTENSION pg_cron is
// refused in any other. The extension's objects are always in schema cron
// (its control file installs it into pg_catalog and its script creates the
// schema): the jobs in cron.job, their runs in cron.job_run_details, and the
// functions that change them — cron.schedule, cron.schedule_in_database,
// cron.alter_job, cron.unschedule. Changing a job goes through those
// functions, never DML on cron.job, so the scheduler's cache is invalidated
// and pg_cron's own checks apply.
//
// Who sees what is the extension's rule, not pgmo's:
//
//   - The cron.* settings are superuser-only (readable with
//     pg_read_all_settings): another role cannot learn cron.database_name,
//     so Server.Cron then reads the connected database.
//   - Schema cron grants USAGE to nobody by default: a role needs GRANT
//     USAGE ON SCHEMA cron before it can read or schedule anything
//     (Cron.CanRead; the server refuses otherwise, IsPermissionDenied).
//   - Row-level security keeps each role to its own jobs and runs
//     (username = current_user); a superuser, or the tables' owner, sees
//     every job.
//   - cron.schedule_in_database and cron.alter_job are revoked from PUBLIC:
//     a job in another database, under another user or created inactive,
//     and any change to a job, need EXECUTE granted (CanScheduleInDatabase,
//     CanAlterJob). Naming another user needs a superuser besides.
//
// Versions before 1.4 lack cron.alter_job and cron.schedule_in_database and
// are refused (Available); 1.4 to 1.6 share every column read here.

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// cronMinimum is the oldest pg_cron read: 1.4 added cron.alter_job and
// cron.schedule_in_database (1.3 added cron.job_run_details and job names).
const cronMinimum = "1.4"

// Cron is pg_cron as one database sees it: whether the extension is there
// (Available), the scheduler's settings, and what the connected role may do.
// Read it with Server.Cron (the database cron.database_name names) or
// Database.Cron (any one); CronRef is the lookup-free handle, enough for the
// writes and JobRef.
type Cron struct {
	db     *Database
	loaded bool

	// Installed reports the extension created in this database; Version is
	// its installed version (extversion).
	Installed bool
	Version   string

	// SettingsVisible reports the connected role may read the cron.*
	// settings: a superuser, or a member of pg_read_all_settings. Without
	// it Preloaded, DatabaseName and the settings below are zero, as the
	// server hides them.
	SettingsVisible bool

	// Preloaded reports the module loaded at server start: without it no
	// job runs, in any database. DatabaseName is cron.database_name, the
	// one database the extension can be created in and the launcher
	// connects to.
	Preloaded    bool
	DatabaseName string

	// The scheduler's settings: the time zone schedules are read in
	// (cron.timezone; "" for a module without it), how many jobs run at once
	// (cron.max_running_jobs), whether jobs run in background workers
	// rather than over libpq connections (cron.use_background_workers),
	// whether each run is recorded in cron.job_run_details (cron.log_run)
	// and each command logged (cron.log_statement), and the host the libpq
	// connections go to (cron.host).
	Timezone             string
	MaxRunningJobs       int
	UseBackgroundWorkers bool
	LogRun, LogStatement bool
	Host                 string

	// CanRead reports the connected role holds USAGE on schema cron, which
	// every read and write needs. CanScheduleInDatabase and CanAlterJob
	// report EXECUTE on cron.schedule_in_database and cron.alter_job, which
	// PUBLIC lacks. All false unless Installed.
	CanRead, CanScheduleInDatabase, CanAlterJob bool
}

// Database returns the database pg_cron was read in.
func (c *Cron) Database() *Database { return c.db }

// CronRef returns a handle for pg_cron in this database without reading
// anything: every field is zero. It is enough for the writes and JobRef;
// the reads send their query as is, and a database without the extension
// answers with the server's error. It is not interchangeable with Cron.
func (d *Database) CronRef() *Cron {
	return &Cron{db: d}
}

// Available is nil when pg_cron's jobs can be read here — the extension
// installed in this database, at 1.4 or later — and otherwise the refusal
// the reads return: ErrUnsupported for a missing extension (the message
// names the database it belongs in, when known), ErrUnsupportedVersion for
// one older than 1.4, ErrHandleNotLoaded for a CronRef. The module not being
// preloaded and the role lacking USAGE are not refusals: the jobs are still
// there to read, or the server says why not.
func (c *Cron) Available() error {
	what := fmt.Sprintf("pgmo: read pg_cron in database %q", c.db.Name)
	switch {
	case !c.loaded:
		return fmt.Errorf("%s: %w", what, ErrHandleNotLoaded)
	case !c.Installed && c.DatabaseName != "" && c.DatabaseName != c.db.Name:
		return unsupportedf("%s: the extension is not installed there; cron.database_name is %q", what, c.DatabaseName)
	case !c.Installed:
		return unsupportedf("%s: the extension is not installed there (CREATE EXTENSION pg_cron, in the database cron.database_name names)", what)
	case !extensionAtLeast(c.Version, "1.4"): // cronMinimum
		return refusalf(ErrUnsupportedVersion, "%s: version %s is older than %s (ALTER EXTENSION pg_cron UPDATE)", what, c.Version, cronMinimum)
	}
	return nil
}

// refuse is Available for a read: nil on a CronRef, which reads unchecked.
func (c *Cron) refuse() error {
	if !c.loaded {
		return nil
	}
	return c.Available()
}

// cronQuery reads the extension, the role's privileges on it and the
// module's settings. The settings are pg_settings rows only when the module
// is loaded and the role may see them; the privileges are asked by OID, as a
// name ('cron.job') is resolved under the schema's USAGE check.
const cronQuery = `SELECT x.oid IS NOT NULL, COALESCE(x.extversion, ''),
	pg_catalog.pg_has_role('pg_read_all_settings', 'USAGE'),
	dn.name IS NOT NULL, COALESCE(dn.setting, ''), COALESCE(tz.setting, ''), COALESCE(mr.setting, ''),
	COALESCE(bw.setting = 'on', false), COALESCE(lr.setting = 'on', false), COALESCE(ls.setting = 'on', false),
	COALESCE(h.setting, ''),
	COALESCE(pg_catalog.has_schema_privilege(n.oid, 'USAGE'), false),
	COALESCE((SELECT pg_catalog.bool_or(pg_catalog.has_function_privilege(f.oid, 'EXECUTE'))
		FROM pg_catalog.pg_proc f WHERE f.proname = 'schedule_in_database' AND f.pronamespace = n.oid), false),
	COALESCE((SELECT pg_catalog.bool_or(pg_catalog.has_function_privilege(f.oid, 'EXECUTE'))
		FROM pg_catalog.pg_proc f WHERE f.proname = 'alter_job' AND f.pronamespace = n.oid), false)
FROM (SELECT 1) AS one
LEFT JOIN pg_catalog.pg_extension x ON x.extname = 'pg_cron'
LEFT JOIN pg_catalog.pg_namespace n ON n.nspname = 'cron' AND x.oid IS NOT NULL
LEFT JOIN pg_catalog.pg_settings dn ON dn.name = 'cron.database_name'
LEFT JOIN pg_catalog.pg_settings tz ON tz.name = 'cron.timezone'
LEFT JOIN pg_catalog.pg_settings mr ON mr.name = 'cron.max_running_jobs'
LEFT JOIN pg_catalog.pg_settings bw ON bw.name = 'cron.use_background_workers'
LEFT JOIN pg_catalog.pg_settings lr ON lr.name = 'cron.log_run'
LEFT JOIN pg_catalog.pg_settings ls ON ls.name = 'cron.log_statement'
LEFT JOIN pg_catalog.pg_settings h ON h.name = 'cron.host'`

// Cron reads whether pg_cron is installed in this database, how the
// scheduler is set up, and what the connected role may do with it. A
// missing extension or module is not an error here: it is what the result
// reports (Available). Any role may read it.
func (d *Database) Cron(ctx context.Context) (*Cron, error) {
	what := fmt.Sprintf("read pg_cron setup in database %q", d.Name)
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	c := &Cron{db: d, loaded: true}
	var maxJobs string
	if err := queryRowScan(ctx, q, cronQuery, nil,
		&c.Installed, &c.Version, &c.SettingsVisible, &c.Preloaded, &c.DatabaseName,
		&c.Timezone, &maxJobs, &c.UseBackgroundWorkers, &c.LogRun, &c.LogStatement, &c.Host,
		&c.CanRead, &c.CanScheduleInDatabase, &c.CanAlterJob); err != nil {
		return nil, wrapRead(what, err)
	}
	if maxJobs != "" {
		if c.MaxRunningJobs, err = strconv.Atoi(maxJobs); err != nil {
			return nil, fmt.Errorf("pgmo: %s: cron.max_running_jobs %q: %w", what, maxJobs, err)
		}
	}
	return c, nil
}

// Cron reads pg_cron in the database cron.database_name names — the only
// one it can be installed in — or, when the setting cannot be read (the
// module not loaded, or the role neither a superuser nor a member of
// pg_read_all_settings), in the connected database. Reading another
// database connects to it, so inside InTransaction that database must be
// the transaction's.
func (s *Server) Cron(ctx context.Context) (*Cron, error) {
	var name string
	if err := queryRowScan(ctx, s.on(ctx), `SELECT COALESCE((SELECT c.setting FROM pg_catalog.pg_settings c
	WHERE c.name = 'cron.database_name'), '')`, nil, &name); err != nil {
		return nil, wrapRead("read cron.database_name", err)
	}
	if name == "" {
		name = s.database
	}
	return s.DatabaseRef(name).Cron(ctx)
}

// CronRunStatus is a run's status in cron.job_run_details, as pg_cron writes
// it. A status pgmo does not know is kept as the server wrote it.
type CronRunStatus string

const (
	CronRunStarting   CronRunStatus = "starting"
	CronRunConnecting CronRunStatus = "connecting"
	CronRunSending    CronRunStatus = "sending"
	CronRunRunning    CronRunStatus = "running"
	CronRunSucceeded  CronRunStatus = "succeeded"
	CronRunFailed     CronRunStatus = "failed"
)

// Running reports a run not yet finished: starting, connecting, sending or
// running. A server restart marks the runs it interrupted failed.
func (s CronRunStatus) Running() bool {
	switch s {
	case CronRunStarting, CronRunConnecting, CronRunSending, CronRunRunning:
		return true
	}
	return false
}

// CronJob is a row of cron.job together with its latest recorded run. Read
// it with Cron.Jobs, JobByID or JobByName; JobRef is the lookup-free handle.
type CronJob struct {
	cron *Cron

	// JobID is pg_cron's id, the job's identity: writes name the job by it.
	// Name is its jobname, "" for a job scheduled without one; a name is
	// unique per Username, not across users.
	JobID int64
	Name  string

	// Schedule is the cron expression ("5 4 * * *", "@daily") or the
	// interval ("30 seconds"); Command the SQL run.
	Schedule, Command string

	// Database is the database the command runs in, Username the role it
	// runs as (and the job's owner, for row-level security). NodeName and
	// NodePort are where a libpq connection goes (cron.use_background_workers
	// off).
	Database, Username string
	NodeName           string
	NodePort           int

	// Active reports the job scheduled; an inactive one is kept but not run
	// (gosmo's Job.IsEnabled).
	Active bool

	// The latest run cron.job_run_details holds, as gosmo's Job.LastRun…:
	// its id (0 for none — never run, cron.log_run off, or the rows
	// deleted), status, the server's message, and when it started and ended
	// (zero while it runs).
	LastRunID      int64
	LastRunStatus  CronRunStatus
	LastRunMessage string
	LastRunStart   time.Time
	LastRunEnd     time.Time
}

// Cron returns the pg_cron handle the job was read through.
func (j *CronJob) Cron() *Cron { return j.cron }

// Running reports the job's latest run not yet finished.
func (j *CronJob) Running() bool { return j.LastRunStatus.Running() }

// JobRef returns a handle for the job with id id, without reading anything:
// JobID is set and every other field zero. It is enough for the writes. It
// is not interchangeable with JobByID.
func (c *Cron) JobRef(id int64) *CronJob {
	return &CronJob{cron: c, JobID: id}
}

// cronJobSelect is the jobs' select list and FROM, with each job's latest
// run: the newest runid per job, joined back by its primary key. jobname
// was of type name in 1.4.
const cronJobSelect = `SELECT j.jobid, COALESCE(j.jobname::pg_catalog.text, ''), j.schedule, j.command,
	j.database, j.username, j.nodename, j.nodeport, j.active,
	COALESCE(r.runid, 0), COALESCE(r.status, ''), COALESCE(r.return_message, ''), r.start_time, r.end_time
FROM cron.job j
LEFT JOIN (SELECT d.jobid, pg_catalog.max(d.runid) AS runid FROM cron.job_run_details d GROUP BY d.jobid) l
	ON l.jobid = j.jobid
LEFT JOIN cron.job_run_details r ON r.runid = l.runid
WHERE true`

func scanCronJob(c *Cron, scan func(...any) error) (*CronJob, error) {
	j := &CronJob{cron: c}
	var status string
	var start, end pgtype.Timestamptz
	if err := scan(&j.JobID, &j.Name, &j.Schedule, &j.Command, &j.Database, &j.Username,
		&j.NodeName, &j.NodePort, &j.Active,
		&j.LastRunID, &status, &j.LastRunMessage, &start, &end); err != nil {
		return nil, err
	}
	j.LastRunStatus = CronRunStatus(status)
	j.LastRunStart, j.LastRunEnd = start.Time, end.Time
	return j, nil
}

// Jobs lists the jobs the connected role sees, by id: every job for a
// superuser, its own for any other role (row-level security). It is refused
// for what Available reports; without USAGE on schema cron the server
// refuses it (IsPermissionDenied).
func (c *Cron) Jobs(ctx context.Context) ([]*CronJob, error) {
	if err := c.refuse(); err != nil {
		return nil, err
	}
	q, err := c.db.server.onDatabase(ctx, c.db.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("list pg_cron jobs in database %q", c.db.Name), func(scan func(...any) error) (*CronJob, error) {
		return scanCronJob(c, scan)
	}, cronJobSelect+`
ORDER BY j.jobid`)
}

// JobByID reads job id, as Jobs reads it: a job the role may not see is not
// found (ErrNotFound).
func (c *Cron) JobByID(ctx context.Context, id int64) (*CronJob, error) {
	if err := c.refuse(); err != nil {
		return nil, err
	}
	q, err := c.db.server.onDatabase(ctx, c.db.Name)
	if err != nil {
		return nil, err
	}
	return readByName(ctx, q, c, scanCronJob, cronJobSelect+`
	AND j.jobid = $1::bigint`, []any{id},
		notFoundf("pgmo: pg_cron job %d not found in database %q", id, c.db.Name),
		fmt.Sprintf("read pg_cron job %d in database %q", id, c.db.Name))
}

// JobByName reads the job named name — matched exactly — as Jobs reads it.
// A name is unique per user only, so a superuser seeing two users' jobs of
// that name gets ErrAmbiguous (read it by JobByID); none is ErrNotFound.
func (c *Cron) JobByName(ctx context.Context, name string) (*CronJob, error) {
	what := fmt.Sprintf("read pg_cron job %q in database %q", name, c.db.Name)
	if err := c.refuse(); err != nil {
		return nil, err
	}
	q, err := c.db.server.onDatabase(ctx, c.db.Name)
	if err != nil {
		return nil, err
	}
	jobs, err := scanRows(ctx, q, what, func(scan func(...any) error) (*CronJob, error) {
		return scanCronJob(c, scan)
	}, cronJobSelect+`
	AND j.jobname = $1::pg_catalog.text
ORDER BY j.jobid`, name)
	switch {
	case err != nil:
		return nil, err
	case len(jobs) == 0:
		return nil, notFoundf("pgmo: pg_cron job %q not found in database %q", name, c.db.Name)
	case len(jobs) > 1:
		return nil, ambiguousf("pgmo: %s: %d jobs of different users have that name", what, len(jobs))
	}
	return jobs[0], nil
}

// CronJobRun is one row of cron.job_run_details: one run of a job.
type CronJobRun struct {
	// RunID is the run's id, increasing; JobID the job's, and JobName its
	// name now ("" for an unnamed job, or one unscheduled since).
	RunID, JobID int64
	JobName      string

	// PID is the process that ran it; Database, Username and Command what
	// it ran, where and as whom, as they were at the time.
	PID                         int
	Database, Username, Command string

	// Status is how it went; Message the server's answer — the command tag
	// on success ("SELECT 1"), the error on failure.
	Status  CronRunStatus
	Message string

	// Start and End are when it started and ended; End is zero while it
	// runs, Start before it starts.
	Start, End time.Time
}

// Duration is End less Start, or 0 for a run without both.
func (r *CronJobRun) Duration() time.Duration {
	if r.Start.IsZero() || r.End.IsZero() {
		return 0
	}
	return r.End.Sub(r.Start)
}

// CronJobHistoryFilter narrows Cron.SearchJobHistory. The zero value reads
// the newest 100 runs of every job.
type CronJobHistoryFilter struct {
	// JobID keeps one job's runs; 0 keeps every job's.
	JobID int64
	// Since and Until bound the run's start time, inclusive; zero leaves
	// that end open. A run not yet started has no start time and is kept
	// only with both zero.
	Since, Until time.Time
	// Statuses keeps runs with one of these statuses; empty keeps all.
	// {CronRunFailed} is "the runs that failed".
	Statuses []CronRunStatus
	// Max caps the runs read, newest first; 0 or less means 100.
	Max int
}

// History returns the job's runs, newest first; limit 0 or less means 100.
// It needs only JobID, so a JobRef serves.
func (j *CronJob) History(ctx context.Context, limit int) ([]*CronJobRun, error) {
	if j.JobID == 0 {
		return nil, invalidf("pgmo: read the history of pg_cron job %q: the job's id is not known (read it, or use JobRef)", j.Name)
	}
	return j.cron.SearchJobHistory(ctx, CronJobHistoryFilter{JobID: j.JobID, Max: limit})
}

// JobHistory returns the newest runs of every job the role sees, newest
// first; limit 0 or less means 100. SearchJobHistory narrows the same read.
func (c *Cron) JobHistory(ctx context.Context, limit int) ([]*CronJobRun, error) {
	return c.SearchJobHistory(ctx, CronJobHistoryFilter{Max: limit})
}

// SearchJobHistory returns cron.job_run_details rows, newest first,
// narrowed by f — every job's runs a superuser sees, the role's own runs
// otherwise (row-level security). It is refused for what Available
// reports.
func (c *Cron) SearchJobHistory(ctx context.Context, f CronJobHistoryFilter) ([]*CronJobRun, error) {
	what := fmt.Sprintf("read pg_cron job history in database %q", c.db.Name)
	if err := c.refuse(); err != nil {
		return nil, err
	}
	limit := f.Max
	if limit <= 0 {
		limit = 100
	}
	var b strings.Builder
	b.WriteString(`SELECT d.runid, COALESCE(d.jobid, 0), COALESCE(j.jobname::pg_catalog.text, ''), COALESCE(d.job_pid, 0),
	COALESCE(d.database, ''), COALESCE(d.username, ''), COALESCE(d.command, ''),
	COALESCE(d.status, ''), COALESCE(d.return_message, ''), d.start_time, d.end_time
FROM cron.job_run_details d
LEFT JOIN cron.job j ON j.jobid = d.jobid
WHERE true`)
	var args []any
	where := func(cond string, arg any) {
		args = append(args, arg)
		fmt.Fprintf(&b, "\n\tAND "+cond, len(args))
	}
	if f.JobID != 0 {
		where("d.jobid = $%d::bigint", f.JobID)
	}
	if !f.Since.IsZero() {
		where("d.start_time >= $%d::pg_catalog.timestamptz", f.Since)
	}
	if !f.Until.IsZero() {
		where("d.start_time <= $%d::pg_catalog.timestamptz", f.Until)
	}
	if len(f.Statuses) > 0 {
		statuses := make([]string, len(f.Statuses))
		for i, s := range f.Statuses {
			statuses[i] = string(s)
		}
		where("d.status = ANY ($%d::pg_catalog.text[])", statuses)
	}
	args = append(args, limit)
	fmt.Fprintf(&b, "\nORDER BY d.runid DESC\nLIMIT $%d", len(args))
	q, err := c.db.server.onDatabase(ctx, c.db.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, what, scanCronJobRun, b.String(), args...)
}

func scanCronJobRun(scan func(...any) error) (*CronJobRun, error) {
	r := &CronJobRun{}
	var status string
	var start, end pgtype.Timestamptz
	if err := scan(&r.RunID, &r.JobID, &r.JobName, &r.PID, &r.Database, &r.Username, &r.Command,
		&status, &r.Message, &start, &end); err != nil {
		return nil, err
	}
	r.Status = CronRunStatus(status)
	r.Start, r.End = start.Time, end.Time
	return r, nil
}

// ============================================================
// Writes: cron.schedule, cron.alter_job, cron.unschedule
// ============================================================

// CreateCronJobRequest describes a job for Cron.CreateJob.
type CreateCronJobRequest struct {
	// Name is the job's name; "" schedules an unnamed job, which takes none
	// of Database, Username and Inactive (pg_cron has no form for it).
	Name string
	// Schedule is a cron expression ("5 4 * * *", "@daily", "$" for the
	// month's last day) or an interval ("[1-59] seconds"); pg_cron checks
	// it (22023). Command is the SQL to run. Both are required.
	Schedule, Command string
	// Database is the database the command runs in, "" for the one pg_cron
	// is in; Username the role it runs as, "" for the connected role —
	// another needs a superuser. Inactive schedules the job switched off.
	// Any of the three sends cron.schedule_in_database, which needs EXECUTE
	// (CanScheduleInDatabase).
	Database, Username string
	Inactive           bool
}

// CreateJob schedules a job (cron.schedule, or cron.schedule_in_database
// for a job naming its database or user, or inactive) and returns it, read
// back by id. A job of the same Name and user is replaced in place, keeping
// its id — pg_cron's rule, not an error. Under WithScript the statement is
// captured and the handle returned has JobID 0.
func (c *Cron) CreateJob(ctx context.Context, req CreateCronJobRequest) (*CronJob, error) {
	what := fmt.Sprintf("add pg_cron job %q in database %q", req.Name, c.db.Name)
	switch {
	case req.Schedule == "" || req.Command == "":
		return nil, invalidf("pgmo: %s: a job needs a schedule and a command", what)
	case req.Name == "" && (req.Database != "" || req.Username != "" || req.Inactive):
		return nil, invalidf("pgmo: %s: an unnamed job takes no database, user or inactive flag; name it", what)
	}
	var stmt string
	var args []any
	switch {
	case req.Name == "":
		stmt, args = `SELECT cron.schedule($1, $2)`, []any{req.Schedule, req.Command}
	case req.Database == "" && req.Username == "" && !req.Inactive:
		stmt, args = `SELECT cron.schedule($1, $2, $3)`, []any{req.Name, req.Schedule, req.Command}
	default:
		database := req.Database
		if database == "" {
			database = c.db.Name
		}
		var username any // NULL: the connected role
		if req.Username != "" {
			username = req.Username
		}
		stmt = `SELECT cron.schedule_in_database($1, $2, $3, $4, $5::pg_catalog.text, $6::boolean)`
		args = []any{req.Name, req.Schedule, req.Command, database, username, !req.Inactive}
	}
	var id int64
	if err := c.db.server.execScanIn(ctx, c.db.Name, stmt, args, &id); err != nil {
		return nil, fmt.Errorf("pgmo: %s: %w", what, err)
	}
	handle := &CronJob{cron: c, JobID: id, Name: req.Name, Schedule: req.Schedule, Command: req.Command,
		Database: req.Database, Username: req.Username, Active: !req.Inactive}
	return createdObject(ctx, handle, func() (*CronJob, error) { return c.JobByID(ctx, id) })
}

// CronJobChanges is a partial change for CronJob.Alter (cron.alter_job). A
// nil field is left unchanged; a non-nil one is sent even when it holds the
// zero value.
type CronJobChanges struct {
	Schedule, Command  *string
	Database, Username *string
	Active             *bool
}

// Alter applies every property set on ch in one cron.alter_job call and
// mirrors them onto the handle. An empty CronJobChanges is a no-op and sends
// nothing. It needs EXECUTE on cron.alter_job (CanAlterJob), and the job to
// be the role's own unless a superuser's; pg_cron's refusal of another's job
// is SQLSTATE XX000. pg_cron has no rename: a job's name is fixed.
func (j *CronJob) Alter(ctx context.Context, ch CronJobChanges) error {
	what := fmt.Sprintf("change pg_cron job %d in database %q", j.JobID, j.cron.db.Name)
	if j.JobID == 0 {
		return invalidf("pgmo: %s: the job's id is not known (read it, or use JobRef)", what)
	}
	parts := []string{"job_id => $1::bigint"}
	args := []any{j.JobID}
	param := func(name, cast string, v any) {
		args = append(args, v)
		parts = append(parts, fmt.Sprintf("%s => $%d::%s", name, len(args), cast))
	}
	if ch.Schedule != nil {
		param("schedule", "pg_catalog.text", *ch.Schedule)
	}
	if ch.Command != nil {
		param("command", "pg_catalog.text", *ch.Command)
	}
	if ch.Database != nil {
		param("database", "pg_catalog.text", *ch.Database)
	}
	if ch.Username != nil {
		param("username", "pg_catalog.text", *ch.Username)
	}
	if ch.Active != nil {
		param("active", "boolean", *ch.Active)
	}
	if len(args) == 1 {
		return nil
	}
	if _, err := j.cron.db.server.execIn(ctx, j.cron.db.Name, `SELECT cron.alter_job(`+strings.Join(parts, ", ")+`)`, args...); err != nil {
		return fmt.Errorf("pgmo: %s: %w", what, err)
	}
	setPtrIfApplied(ctx, &j.Schedule, ch.Schedule)
	setPtrIfApplied(ctx, &j.Command, ch.Command)
	setPtrIfApplied(ctx, &j.Database, ch.Database)
	setPtrIfApplied(ctx, &j.Username, ch.Username)
	setPtrIfApplied(ctx, &j.Active, ch.Active)
	return nil
}

// SetEnabled schedules the job (on) or keeps it but stops it running —
// Alter with Active alone, gosmo's Job.SetEnabled.
func (j *CronJob) SetEnabled(ctx context.Context, on bool) error {
	return j.Alter(ctx, CronJobChanges{Active: &on})
}

// Drop unschedules the job (cron.unschedule), deleting it; its runs stay in
// cron.job_run_details. A job the role may not see, or that does not exist,
// fails with pg_cron's error (SQLSTATE XX000).
func (j *CronJob) Drop(ctx context.Context) error {
	what := fmt.Sprintf("remove pg_cron job %d in database %q", j.JobID, j.cron.db.Name)
	if j.JobID == 0 {
		return invalidf("pgmo: %s: the job's id is not known (read it, or use JobRef)", what)
	}
	if _, err := j.cron.db.server.execIn(ctx, j.cron.db.Name, `SELECT cron.unschedule($1::bigint)`, j.JobID); err != nil {
		return fmt.Errorf("pgmo: %s: %w", what, err)
	}
	return nil
}
