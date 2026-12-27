//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo/pgsql"
)

// TestLiveActivity builds a lock wait on a throwaway table — a holder with a
// row updated in an open transaction, two sessions updating the same row
// behind it — and checks the activity reads see it (Sessions, SessionByPID,
// Locks, BlockingTree), then cancels one waiter and terminates the other.
// Signals only the sessions it opened.
func TestLiveActivity(t *testing.T) {
	admin, ctx, done := liveDB(t)
	t.Cleanup(done)
	schema := fmt.Sprintf("pgmo_live_activity_%d", time.Now().UnixNano())
	table := pgsql.QuoteIdent(schema) + ".t"
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgsql.QuoteIdent(schema)+"; CREATE TABLE "+table+" (id integer PRIMARY KEY, v integer); INSERT INTO "+table+" VALUES (1, 0)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+pgsql.QuoteIdent(schema)+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})

	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, ApplicationName: "pgmo - live activity"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	// open dials a session of its own, named app, and reports its PID.
	open := func(app string) (*pgx.Conn, int) {
		t.Helper()
		cfg, err := pgx.ParseConfig(*liveConnString)
		if err != nil {
			t.Fatal(err)
		}
		cfg.RuntimeParams["application_name"] = app
		c, err := pgx.ConnectConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close(context.Background()) })
		var pid int
		if err := c.QueryRow(ctx, "SELECT pg_catalog.pg_backend_pid()").Scan(&pid); err != nil {
			t.Fatal(err)
		}
		return c, pid
	}
	holder, holderPID := open("pgmo-activity-holder")
	if _, err := holder.Exec(ctx, "BEGIN; UPDATE "+table+" SET v = 1 WHERE id = 1"); err != nil {
		t.Fatal(err)
	}
	waiter1, pid1 := open("pgmo-activity-waiter")
	waiter2, pid2 := open("pgmo-activity-waiter")
	errs := map[int]chan error{pid1: make(chan error, 1), pid2: make(chan error, 1)}
	for pid, c := range map[int]*pgx.Conn{pid1: waiter1, pid2: waiter2} {
		go func() {
			_, err := c.Exec(ctx, "UPDATE "+table+" SET v = 2 WHERE id = 1")
			errs[pid] <- err
		}()
	}

	// Wait for both waiters to be seen blocked.
	var sessions []*Session
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		sessions, err = s.Sessions(ctx, ClientSessions)
		if err != nil {
			t.Fatal(err)
		}
		blocked := 0
		for _, ss := range sessions {
			if (ss.PID == pid1 || ss.PID == pid2) && ss.IsBlocked() {
				blocked++
			}
		}
		if blocked == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("waiters %d and %d not both seen blocked", pid1, pid2)
		}
	}
	blocked, err := s.BlockedBackends(ctx, []int{holderPID, pid1, pid2})
	if err != nil {
		t.Fatal(err)
	}
	if len(blocked) != 2 || blocked[0].WaitTime < blocked[1].WaitTime {
		t.Errorf("BlockedBackends = %+v, want the two waiters, the longest wait first", blocked)
	}
	// One waiter awaits the holder's transaction, holding the row's tuple lock
	// meanwhile; the other awaits that tuple lock, so the first.
	blockers := map[int]string{holderPID: "pgmo-activity-holder", pid1: "pgmo-activity-waiter", pid2: "pgmo-activity-waiter"}
	byHolder := 0
	for _, b := range blocked {
		if b.BlockerPID == holderPID {
			byHolder++
		}
		if b.PID == holderPID || b.PID == b.BlockerPID || b.BlockerRole == "" || b.WaitTime > time.Minute ||
			b.BlockerApplication == "" || b.BlockerApplication != blockers[b.BlockerPID] {
			t.Errorf("BlockedBackends: %+v, want a waiter and its blocker", b)
		}
	}
	if byHolder != 1 {
		t.Errorf("BlockedBackends = %+v, want one waiter blocked by the holder %d", blocked, holderPID)
	}
	if own := s.BackendPIDs(); !slices.ContainsFunc(sessions, func(ss *Session) bool { return ss.IsCurrent && slices.Contains(own, ss.PID) }) ||
		slices.Contains(own, holderPID) {
		t.Errorf("BackendPIDs = %v, want the reading session and not the holder %d", own, holderPID)
	}

	var current int
	for _, ss := range sessions {
		if ss.BackendType != "client backend" {
			t.Errorf("ClientSessions returned a %q", ss.BackendType)
		}
		if ss.IsCurrent {
			current++
		}
		if ss.PID == pid1 || ss.PID == pid2 {
			if ss.WaitEventType != "Lock" || ss.State != "active" || ss.ApplicationName != "pgmo-activity-waiter" ||
				ss.QueryStart.IsZero() || ss.DetailsHidden {
				t.Errorf("waiter = %+v", *ss)
			}
		}
	}
	if current != 1 {
		t.Errorf("%d sessions marked IsCurrent, want 1", current)
	}

	h, err := s.SessionByPID(ctx, holderPID)
	if err != nil {
		t.Fatal(err)
	}
	if h.State != "idle in transaction" || h.ApplicationName != "pgmo-activity-holder" || h.XactStart.IsZero() ||
		h.BackendXID == 0 || h.Role == "" || h.Database != s.CurrentDatabase() || h.IsBlocked() || h.BackendStart.IsZero() {
		t.Errorf("holder = %+v", *h)
	}

	tree := BlockingTree(sessions)
	if len(tree) != 1 || tree[0].PID != holderPID || tree[0].Session == nil {
		t.Fatalf("blocking tree roots = %+v, want the holder %d alone", tree, holderPID)
	}
	var below []int
	var walk func([]*BlockingNode)
	walk = func(ns []*BlockingNode) {
		for _, n := range ns {
			below = append(below, n.PID)
			walk(n.Blocked)
		}
	}
	walk(tree[0].Blocked)
	slices.Sort(below)
	if want := []int{min(pid1, pid2), max(pid1, pid2)}; !slices.Equal(below, want) {
		t.Errorf("under the holder: %v, want each waiter once, %v", below, want)
	}

	all, err := s.Sessions(ctx, AllSessions)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(all, func(ss *Session) bool { return ss.BackendType == "checkpointer" }) {
		t.Error("AllSessions has no checkpointer")
	}

	// Locks: the holder's row lock on the table, named, and a waiter's
	// ungranted lock with its wait start.
	for name, read := range map[string]func(context.Context) ([]*Lock, error){
		"Server":   s.Locks,
		"Database": s.DatabaseRef(s.CurrentDatabase()).Locks,
	} {
		locks, err := read(ctx)
		if err != nil {
			t.Fatalf("%s.Locks: %v", name, err)
		}
		if !slices.ContainsFunc(locks, func(l *Lock) bool {
			return l.PID == holderPID && l.LockType == "relation" && l.Mode == "RowExclusiveLock" && l.Granted &&
				l.RelationSchema == schema && l.RelationName == "t" && l.Database == s.CurrentDatabase()
		}) {
			t.Errorf("%s.Locks: no RowExclusiveLock of the holder on %s.t", name, schema)
		}
		if !slices.ContainsFunc(locks, func(l *Lock) bool {
			return (l.PID == pid1 || l.PID == pid2) && !l.Granted && !l.WaitStart.IsZero()
		}) {
			t.Errorf("%s.Locks: no ungranted lock of a waiter", name)
		}
		if !slices.ContainsFunc(locks, func(h *Lock) bool {
			return h.PID == holderPID && slices.ContainsFunc(locks, func(w *Lock) bool { return w.PID != holderPID && h.Blocks(w) })
		}) {
			t.Errorf("%s.Locks: no lock of the holder Blocks a waiter's", name)
		}
		if !slices.ContainsFunc(locks, func(l *Lock) bool { return l.IsCurrent }) {
			t.Errorf("%s.Locks: none of the reading session's own", name)
		}

		// RelationNames names what a lock names: the table, a shared
		// catalog; an OID of no relation is absent.
		var tOID OID
		for _, l := range locks {
			if l.RelationName == "t" && l.RelationSchema == schema {
				tOID = l.RelationOID
			}
		}
		names, err := s.DatabaseRef(s.CurrentDatabase()).RelationNames(ctx, []OID{tOID, 1259, 4294967000})
		if err != nil {
			t.Fatalf("RelationNames: %v", err)
		}
		if len(names) != 2 || names[tOID] != (ObjectName{schema, "t"}) || names[1259] != (ObjectName{"pg_catalog", "pg_class"}) {
			t.Errorf("RelationNames = %v", names)
		}
	}

	// A role with neither pg_signal_backend nor the holder's role may not
	// signal it, and sees its details hidden.
	weak := schema + "_weak"
	if _, err := admin.Exec(ctx, "CREATE ROLE "+pgsql.QuoteIdent(weak)+" NOLOGIN"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP ROLE "+pgsql.QuoteIdent(weak)); err != nil {
			t.Errorf("drop role: %v", err)
		}
	})
	err = s.InTransaction(ctx, func(ctx context.Context) error {
		if _, err := s.on(ctx).Exec(ctx, "SET LOCAL ROLE "+pgsql.QuoteIdent(weak)); err != nil {
			return err
		}
		h, err := s.SessionByPID(ctx, holderPID)
		if err != nil {
			return err
		}
		if !h.DetailsHidden || h.Query != "" || h.State != "" || h.BackendType != "" || !h.BackendStart.IsZero() || h.Role == "" || h.BackendXID == 0 {
			t.Errorf("holder as seen by %s = %+v, want its details hidden", weak, *h)
		}
		if ok, err := s.CancelBackend(ctx, holderPID); !IsPermissionDenied(err) || ok {
			t.Errorf("CancelBackend by %s = %v, %v; want a permission error", weak, ok, err)
		}
		return errors.New("roll back")
	})
	if err == nil || err.Error() != "roll back" {
		t.Fatalf("InTransaction as %s: %v", weak, err)
	}

	// Cancel one waiter: its statement fails 57014, its session lives on.
	if ok, err := s.CancelBackend(ctx, pid1); err != nil || !ok {
		t.Fatalf("CancelBackend(%d) = %v, %v", pid1, ok, err)
	}
	if err := <-errs[pid1]; !IsQueryCanceled(err) {
		t.Errorf("the cancelled waiter's statement: %v, want query_canceled", err)
	}
	if _, err := s.SessionByPID(ctx, pid1); err != nil {
		t.Errorf("SessionByPID of the cancelled waiter: %v", err)
	}

	// Terminate the other, waiting for it to exit: gone afterwards.
	if ok, err := s.TerminateBackend(ctx, pid2, 5*time.Second); err != nil || !ok {
		t.Fatalf("TerminateBackend(%d) = %v, %v", pid2, ok, err)
	}
	if err := <-errs[pid2]; err == nil {
		t.Error("the terminated waiter's statement succeeded")
	}
	if _, err := s.SessionByPID(ctx, pid2); !errors.Is(err, ErrNotFound) {
		t.Errorf("SessionByPID of the terminated waiter: %v, want ErrNotFound", err)
	}
	// Signalling a PID that is no longer a backend is false, not an error.
	if ok, err := s.CancelBackend(ctx, pid2); err != nil || ok {
		t.Errorf("CancelBackend of an ended session = %v, %v; want false, nil", ok, err)
	}
	if _, err := holder.Exec(ctx, "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
}

// TestLiveBlockedByParallelQuery blocks a session behind a parallel query,
// whose leader and workers each hold the table's lock: pg_blocking_pids names
// the leader once for every one of them, BlockedBy once.
func TestLiveBlockedByParallelQuery(t *testing.T) {
	admin, ctx, done := liveDB(t)
	t.Cleanup(done)
	schema := fmt.Sprintf("pgmo_live_parallel_%d", time.Now().UnixNano())
	table := pgsql.QuoteIdent(schema) + ".t"
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgsql.QuoteIdent(schema)+"; CREATE TABLE "+table+
		" WITH (parallel_workers = 2) AS SELECT g FROM pg_catalog.generate_series(1, 5000) g"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+pgsql.QuoteIdent(schema)+" CASCADE"); err != nil {
			t.Errorf("drop schema: %v", err)
		}
	})
	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, ApplicationName: "pgmo - live parallel"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	// start runs sql on a session of its own until the test ends.
	queries, stop := context.WithCancel(ctx)
	var running []chan struct{}
	t.Cleanup(func() {
		stop()
		for _, r := range running {
			<-r
		}
	})
	start := func(setup, sql string) int {
		t.Helper()
		c, err := pgx.Connect(ctx, *liveConnString)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Exec(ctx, setup); err != nil {
			t.Fatal(err)
		}
		pid, ended := int(c.PgConn().PID()), make(chan struct{})
		running = append(running, ended)
		go func() {
			defer close(ended)
			defer c.Close(context.Background())
			_, _ = c.Exec(queries, sql) // ended by stop
		}()
		return pid
	}
	// wait polls until ok, for what the server does in its own time.
	wait := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("not seen in time: %s", what)
			}
		}
	}

	leader := start("SET min_parallel_table_scan_size = 0; SET parallel_setup_cost = 0; SET parallel_tuple_cost = 0; SET max_parallel_workers_per_gather = 2",
		"SELECT pg_catalog.count(pg_catalog.pg_sleep(0.05)) FROM "+table)
	wait("a parallel worker holding the table's lock", func() bool {
		var n int
		if err := admin.QueryRow(ctx, `SELECT pg_catalog.count(*) FROM pg_catalog.pg_locks l JOIN pg_catalog.pg_stat_activity a ON a.pid = l.pid
WHERE a.leader_pid = $1 AND l.granted AND l.relation = $2::pg_catalog.text::pg_catalog.regclass`, leader, table).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n > 0
	})
	waiter := start("BEGIN", "LOCK TABLE "+table+" IN ACCESS EXCLUSIVE MODE")
	wait("the waiter blocked", func() bool {
		ss, err := s.SessionByPID(ctx, waiter)
		if err != nil {
			t.Fatal(err)
		}
		return ss.IsBlocked()
	})

	var raw []int
	if err := admin.QueryRow(ctx, "SELECT pg_catalog.pg_blocking_pids($1)", waiter).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if len(raw) < 2 {
		t.Errorf("pg_blocking_pids = %v: want the leader repeated, or this tests nothing", raw)
	}
	ss, err := s.SessionByPID(ctx, waiter)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{leader}; !slices.Equal(ss.BlockedBy, want) {
		t.Errorf("BlockedBy = %v, want %v", ss.BlockedBy, want)
	}
}
