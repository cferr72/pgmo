package pgmo

// activity.go is what the cluster's server processes are doing now: the
// sessions of pg_stat_activity with the processes blocking each
// (Server.Sessions, SessionByPID), the locks of pg_locks with the relations
// they name (Server.Locks, Database.Locks), the blocking tree built from
// them (BlockingTree), and the two signals a session can be sent
// (CancelBackend, TerminateBackend). P6.1.
//
// Every read here is one round trip returning the server's view at that
// moment; none is a snapshot of the others — a session listed by Sessions
// may have ended before Locks runs. pg_stat_activity and pg_locks have the
// same columns on 15–18 (stableColumns), so nothing is gated.

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// Session is one server process, a row of pg_stat_activity: a client
// connection, a parallel worker, or one of the server's own processes
// (checkpointer, autovacuum, …).
//
// What a role may see of another role's session is limited: unless it holds
// the privileges of that role or of pg_read_all_stats (a superuser holds
// both), the server withholds everything but the PID, database, role,
// application name and transaction ids (BackendXID, BackendXmin) —
// DetailsHidden is then set and every other field is empty; Query too, where
// the server writes "<insufficient privilege>". BlockedBy is pgmo's, from
// pg_locks, and is filled either way.
type Session struct {
	// PID is the server process's id, what CancelBackend and
	// TerminateBackend take. LeaderPID is the parallel group's leader for a
	// parallel worker (and the leader itself), 0 otherwise.
	PID, LeaderPID int

	// DatabaseOID and Database are the database the process is connected to;
	// 0 and empty for a process connected to none (the checkpointer, a WAL
	// sender for physical replication).
	DatabaseOID OID
	Database    string

	// RoleOID and Role are the session's role (usesysid, usename) — the
	// session user, not one it SET ROLE to; 0 and empty for the server's own
	// processes.
	RoleOID OID
	Role    string

	// ApplicationName is what the client set application_name to.
	ApplicationName string

	// ClientAddr is the client's IP address, ClientHostname its name when
	// log_hostname is on, ClientPort its TCP port: -1 for a connection over a
	// Unix socket (ClientAddr then empty), 0 for a process with no client.
	ClientAddr, ClientHostname string
	ClientPort                 int

	// BackendStart is when the process started — for a client, when it
	// connected. XactStart is when its current transaction started, zero
	// outside one; QueryStart when its current query started (or the last
	// one, when State is not active), zero for none; StateChange when State
	// last changed.
	BackendStart, XactStart, QueryStart, StateChange time.Time

	// WaitEventType and WaitEvent are what the process is waiting on, empty
	// when it is not waiting: "Lock" / "relation" for a heavyweight lock
	// (BlockedBy then names the holders), "Client" / "ClientRead" for an idle
	// client, … The list differs between releases; a caller must not switch
	// on an exhaustive one.
	WaitEventType, WaitEvent string

	// State is a client backend's state: "active", "idle", "idle in
	// transaction", "idle in transaction (aborted)", "fastpath function
	// call", "disabled"; empty for a process that has none.
	State string

	// BackendXID is the transaction id the session holds, 0 for none (it has
	// not written yet); BackendXmin its xmin horizon, 0 for none. An old
	// BackendXmin holds back vacuum cluster-wide.
	BackendXID, BackendXmin uint32

	// QueryID is the query's identifier (compute_query_id), 0 when not
	// computed. Query is the text of the current query, or the last one when
	// State is not active, cut at track_activity_query_size bytes.
	QueryID int64
	Query   string

	// BackendType is the kind of process: "client backend", "autovacuum
	// worker", "parallel worker", "walsender", "checkpointer", … Releases
	// add kinds (17 "slotsync worker", 18 "io worker"); empty when
	// DetailsHidden.
	BackendType string

	// IsCurrent reports that this is the session the read ran on — of a
	// pool, the one connection that answered, not every one of the caller's.
	IsCurrent bool

	// DetailsHidden reports that the server withheld this session's details
	// from the reading role (see Session). Empty fields with it set mean "not
	// shown to this role", not "none".
	DetailsHidden bool

	// BlockedBy is pg_blocking_pids(PID) for a process waiting on a
	// heavyweight lock — the processes holding or queued ahead for a lock it
	// waits for, its parallel group's members left out — and nil otherwise.
	// Each PID appears once, in the server's order: pg_blocking_pids repeats
	// a parallel query's leader for every worker in the way, and 0 for every
	// prepared transaction.
	// A PID here may be one Sessions did not return (another scope, or ended
	// since). Waits that are not lock waits (I/O, a latch, a client) are not
	// blocking in this sense and leave it nil.
	BlockedBy []int

	// SampledAt is the server's time of the read (statement_timestamp()),
	// the same for every session one read returns: what an age — how long a
	// query or transaction has run — is measured against, rather than the
	// caller's clock.
	SampledAt time.Time
}

// IsBlocked reports whether the session waits on a lock another process
// holds.
func (s *Session) IsBlocked() bool { return s != nil && len(s.BlockedBy) > 0 }

// SessionScope says which processes Server.Sessions returns.
type SessionScope int

const (
	// ClientSessions is client connections (backend_type 'client backend').
	// A session whose details are hidden from the reading role has no
	// backend type to tell; it is kept when it has a role, so a background
	// worker running as a role (pg_cron's scheduler, a logical replication
	// worker) may be among them for such a reader.
	ClientSessions SessionScope = iota

	// AllSessions adds the server's own processes: background workers,
	// autovacuum, WAL senders, the checkpointer and the rest.
	AllSessions
)

// sessionColumns and sessionFrom are the Session read, scanned by
// scanSession. A hidden row's columns are NULL, so every one is COALESCEd;
// the xids go through text, since xid has no cast to bigint.
//
// The DetailsHidden column is the server's own test
// (HAS_PGSTAT_PERMISSIONS): the privileges of pg_read_all_stats or of the
// session's role, which pg_has_role(…, 'USAGE') asks. A process with no role
// is visible to the first alone.
//
// pg_blocking_pids takes the lock manager's shared state exclusively for a
// moment on each call, so it is called only for the processes pg_locks shows
// waiting — one pg_locks read for the whole listing, joined, rather than a
// call per session. pg_locks is not filtered by the reader's privileges, so
// a hidden session's blockers are found too.
const sessionColumns = `a.pid, COALESCE(a.leader_pid, 0), COALESCE(a.datid, 0), COALESCE(a.datname::pg_catalog.text, ''),
	COALESCE(a.usesysid, 0), COALESCE(a.usename::pg_catalog.text, ''), COALESCE(a.application_name, ''),
	COALESCE(pg_catalog.host(a.client_addr), ''), COALESCE(a.client_hostname, ''), COALESCE(a.client_port, 0),
	a.backend_start, a.xact_start, a.query_start, a.state_change,
	COALESCE(a.wait_event_type, ''), COALESCE(a.wait_event, ''), COALESCE(a.state, ''),
	COALESCE(a.backend_xid::pg_catalog.text::bigint, 0), COALESCE(a.backend_xmin::pg_catalog.text::bigint, 0),
	COALESCE(a.query_id, 0), COALESCE(a.query, ''), COALESCE(a.backend_type, ''),
	a.pid = pg_catalog.pg_backend_pid(),
	NOT (COALESCE(pg_catalog.pg_has_role(a.usesysid, 'USAGE'), false) OR pg_catalog.pg_has_role('pg_read_all_stats', 'USAGE')),
	CASE WHEN w.pid IS NULL THEN NULL ELSE pg_catalog.pg_blocking_pids(a.pid) END,
	pg_catalog.statement_timestamp()`

const sessionFrom = `FROM pg_catalog.pg_stat_activity a
LEFT JOIN (SELECT DISTINCT l.pid FROM pg_catalog.pg_locks l WHERE NOT l.granted) w ON w.pid = a.pid`

// sessionsQuery is Sessions' read; $1 true keeps client backends only.
const sessionsQuery = `SELECT ` + sessionColumns + `
` + sessionFrom + `
WHERE NOT $1 OR a.backend_type = 'client backend' OR (a.backend_type IS NULL AND a.usesysid IS NOT NULL)
ORDER BY a.pid`

// sessionByPIDQuery is SessionByPID's read.
const sessionByPIDQuery = `SELECT ` + sessionColumns + `
` + sessionFrom + `
WHERE a.pid = $1`

// Sessions returns the server processes scope names, the reading session
// included (IsCurrent), ordered by PID. pg_stat_activity is cluster-wide, so
// it lists every database's sessions whichever the Server is connected to.
func (s *Server) Sessions(ctx context.Context, scope SessionScope) ([]*Session, error) {
	var clientOnly bool
	switch scope {
	case ClientSessions:
		clientOnly = true
	case AllSessions:
	default:
		return nil, invalidf("pgmo: list sessions: unrecognized session scope %d", scope)
	}
	return scanRows(ctx, s.on(ctx), "list sessions", scanSession, sessionsQuery, clientOnly)
}

// SessionByPID reads one server process, of any kind, with ErrNotFound when
// no process has that PID — it has ended, or never was one.
func (s *Server) SessionByPID(ctx context.Context, pid int) (*Session, error) {
	if pid <= 0 {
		return nil, invalidf("pgmo: read session %d: a PID is positive", pid)
	}
	return readByName(ctx, s.on(ctx), s, func(_ *Server, scan func(...any) error) (*Session, error) {
		return scanSession(scan)
	}, sessionByPIDQuery, []any{pid},
		notFoundf("pgmo: session %d not found", pid), fmt.Sprintf("read session %d", pid))
}

func scanSession(scan func(...any) error) (*Session, error) {
	var (
		ss                                          Session
		backendStart, xact, query, changed, sampled pgtype.Timestamptz
		xid, xmin                                   int64
		blockedBy                                   []int
	)
	if err := scan(&ss.PID, &ss.LeaderPID, &ss.DatabaseOID, &ss.Database,
		&ss.RoleOID, &ss.Role, &ss.ApplicationName,
		&ss.ClientAddr, &ss.ClientHostname, &ss.ClientPort,
		&backendStart, &xact, &query, &changed,
		&ss.WaitEventType, &ss.WaitEvent, &ss.State,
		&xid, &xmin, &ss.QueryID, &ss.Query, &ss.BackendType,
		&ss.IsCurrent, &ss.DetailsHidden, &blockedBy, &sampled); err != nil {
		return nil, err
	}
	ss.BackendStart, ss.XactStart, ss.QueryStart, ss.StateChange = backendStart.Time, xact.Time, query.Time, changed.Time
	ss.SampledAt = sampled.Time
	ss.BackendXID, ss.BackendXmin = uint32(xid), uint32(xmin)
	if ss.DetailsHidden {
		ss.Query = "" // the server's "<insufficient privilege>", which is no query
	}
	if len(blockedBy) > 0 {
		ss.BlockedBy = distinctPIDs(blockedBy)
	}
	return &ss, nil
}

// distinctPIDs is pids without the repeats, in the order given. It reuses
// pids' array.
func distinctPIDs(pids []int) []int {
	seen := make(map[int]bool, len(pids))
	return slices.DeleteFunc(pids, func(pid int) bool {
		repeated := seen[pid]
		seen[pid] = true
		return repeated
	})
}

// Lock is one row of pg_locks: a lock a process holds (Granted) or waits for.
// Which of the object columns are set depends on LockType, as in pg_locks:
// "relation" sets the database and relation, "page" adds Page, "tuple" adds
// Page and Tuple, "transactionid" sets TransactionID, "virtualxid"
// VirtualXID, "object" the database (0 for a shared object), ClassID, ObjID
// and ObjSubID, "advisory" the database and ClassID/ObjID/ObjSubID as the
// key's parts, and "extend", "frozenid", "spectoken" and "applytransaction"
// their own subsets.
type Lock struct {
	// PID is the process holding or awaiting the lock, 0 for a lock held by
	// a prepared transaction.
	PID int

	// LockType is the kind of object locked; Mode the lock mode
	// (AccessShareLock, RowExclusiveLock, ExclusiveLock, …).
	LockType, Mode string

	// Granted is false for a lock the process waits for; WaitStart is when
	// it began waiting, zero for a granted lock (and for a waiting one in
	// the moment before the server records it).
	Granted   bool
	WaitStart time.Time

	// FastPath reports a lock taken through the fast path, without the main
	// lock table: only weak relation locks, never one anyone waits on.
	FastPath bool

	// DatabaseOID and Database are the database of the locked object, 0 and
	// empty for a shared object or a lock on no database's object (a
	// transaction id).
	DatabaseOID OID
	Database    string

	// RelationOID is the locked relation, 0 for none. RelationSchema and
	// RelationName are its schema and name, read in the database the read
	// ran in: empty for a relation of another database, whose catalog cannot
	// be read from here — Database.Locks of that database names it.
	RelationOID                  OID
	RelationSchema, RelationName string

	// Page and Tuple are the locked page and tuple within the relation, -1
	// when the lock is not on one.
	Page, Tuple int

	// VirtualXID and TransactionID are the transaction ids a "virtualxid"
	// or "transactionid" lock is on: empty and 0 otherwise.
	VirtualXID    string
	TransactionID uint32

	// ClassID, ObjID and ObjSubID are an "object" lock's catalog, object
	// and column (0 for the whole object), or an "advisory" lock's key.
	ClassID, ObjID OID
	ObjSubID       int

	// VirtualTransaction is the holder's or waiter's virtual transaction id,
	// "-1/<xid>" for a prepared transaction.
	VirtualTransaction string

	// IsCurrent reports a lock of the session the read ran on — reading
	// pg_locks takes some itself.
	IsCurrent bool
}

// lockConflicts are the modes each lock mode conflicts with (the server's
// LockConflicts, documented in "Table-Level Locks"). SIReadLock, a
// serializable transaction's predicate lock, conflicts with none.
var lockConflicts = map[string][]string{
	"AccessShareLock":          {"AccessExclusiveLock"},
	"RowShareLock":             {"ExclusiveLock", "AccessExclusiveLock"},
	"RowExclusiveLock":         {"ShareLock", "ShareRowExclusiveLock", "ExclusiveLock", "AccessExclusiveLock"},
	"ShareUpdateExclusiveLock": {"ShareUpdateExclusiveLock", "ShareLock", "ShareRowExclusiveLock", "ExclusiveLock", "AccessExclusiveLock"},
	"ShareLock":                {"RowExclusiveLock", "ShareUpdateExclusiveLock", "ShareRowExclusiveLock", "ExclusiveLock", "AccessExclusiveLock"},
	"ShareRowExclusiveLock":    {"RowExclusiveLock", "ShareUpdateExclusiveLock", "ShareLock", "ShareRowExclusiveLock", "ExclusiveLock", "AccessExclusiveLock"},
	"ExclusiveLock":            {"RowShareLock", "RowExclusiveLock", "ShareUpdateExclusiveLock", "ShareLock", "ShareRowExclusiveLock", "ExclusiveLock", "AccessExclusiveLock"},
	"AccessExclusiveLock": {"AccessShareLock", "RowShareLock", "RowExclusiveLock", "ShareUpdateExclusiveLock", "ShareLock", "ShareRowExclusiveLock",
		"ExclusiveLock", "AccessExclusiveLock"},
}

// SameObject reports whether l and o, of one Locks read, are locks on the
// same object, whoever holds them and in whatever mode.
func (l *Lock) SameObject(o *Lock) bool {
	return l.LockType == o.LockType && l.DatabaseOID == o.DatabaseOID && l.RelationOID == o.RelationOID &&
		l.Page == o.Page && l.Tuple == o.Tuple && l.VirtualXID == o.VirtualXID && l.TransactionID == o.TransactionID &&
		l.ClassID == o.ClassID && l.ObjID == o.ObjID && l.ObjSubID == o.ObjSubID
}

// Blocks reports whether l is a held lock that waiter, an awaited one of the
// same Locks read, waits for: the same object, in a conflicting mode, held
// by another process. It pairs a waiter with the holders of its lock, not
// with the waiters queued ahead of it, which Session.BlockedBy names too.
//
// Processes of one parallel query do not block each other, which a Lock
// cannot tell (Session.LeaderPID can).
func (l *Lock) Blocks(waiter *Lock) bool {
	return l.Granted && !waiter.Granted && l.VirtualTransaction != waiter.VirtualTransaction &&
		l.SameObject(waiter) && slices.Contains(lockConflicts[waiter.Mode], l.Mode)
}

// locksQuery reads pg_locks with the relation's name where this database's
// catalog has it: a relation of the current database, or a shared catalog
// (database 0), which every database's pg_class lists. An OID of another
// database's relation would match an unrelated pg_class row here, hence the
// condition on the join.
const locksQuery = `SELECT COALESCE(l.pid, 0), l.locktype, COALESCE(l.mode, ''), l.granted, l.waitstart, l.fastpath,
	COALESCE(l.database, 0), COALESCE(d.datname::pg_catalog.text, ''),
	COALESCE(l.relation, 0), COALESCE(n.nspname::pg_catalog.text, ''), COALESCE(c.relname::pg_catalog.text, ''),
	COALESCE(l.page, -1), COALESCE(l.tuple, -1), COALESCE(l.virtualxid, ''),
	COALESCE(l.transactionid::pg_catalog.text::bigint, 0),
	COALESCE(l.classid, 0), COALESCE(l.objid, 0), COALESCE(l.objsubid, 0),
	COALESCE(l.virtualtransaction, ''), l.pid IS NOT DISTINCT FROM pg_catalog.pg_backend_pid()
FROM pg_catalog.pg_locks l
LEFT JOIN pg_catalog.pg_database d ON d.oid = l.database
LEFT JOIN pg_catalog.pg_class c ON c.oid = l.relation
	AND (l.database = 0 OR d.datname = pg_catalog.current_database())
LEFT JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
ORDER BY l.pid, l.granted DESC, l.locktype, l.mode`

// Locks returns every lock of the cluster, held or awaited, with the
// relations of the connected database (and the shared catalogs) named. Any
// role may read pg_locks.
func (s *Server) Locks(ctx context.Context) ([]*Lock, error) {
	return readLocks(ctx, s.on(ctx), "list locks")
}

// Locks returns every lock of the cluster, as Server.Locks, read in this
// database so its relations are the ones named.
func (d *Database) Locks(ctx context.Context) ([]*Lock, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readLocks(ctx, q, fmt.Sprintf("list locks in database %q", d.Name))
}

func readLocks(ctx context.Context, q Querier, what string) ([]*Lock, error) {
	return scanRows(ctx, q, what, func(scan func(...any) error) (*Lock, error) {
		var (
			l         Lock
			waitStart pgtype.Timestamptz
			xid       int64
		)
		if err := scan(&l.PID, &l.LockType, &l.Mode, &l.Granted, &waitStart, &l.FastPath,
			&l.DatabaseOID, &l.Database,
			&l.RelationOID, &l.RelationSchema, &l.RelationName,
			&l.Page, &l.Tuple, &l.VirtualXID, &xid,
			&l.ClassID, &l.ObjID, &l.ObjSubID,
			&l.VirtualTransaction, &l.IsCurrent); err != nil {
			return nil, err
		}
		l.WaitStart, l.TransactionID = waitStart.Time, uint32(xid)
		return &l, nil
	}, locksQuery)
}

// BlockingNode is one process in a blocking tree: Session is the process
// (nil for a blocker the sessions given did not include — PID alone is then
// known), Blocked the processes waiting on it that BlockingTree places here.
type BlockingNode struct {
	PID     int
	Session *Session
	Blocked []*BlockingNode
}

// BlockingTree arranges sessions by who blocks whom, from each one's
// BlockedBy: the roots are the head blockers — processes blocking others
// while not blocked themselves — each with the processes waiting on it below,
// and theirs below them. Sessions neither blocked nor blocking are left out,
// so no blocking at all is an empty tree. Roots and children are in PID
// order.
//
// Each process appears once. pg_blocking_pids names a lock's holders and
// every waiter queued ahead, so the waits are a graph whose paths double with
// each waiter; a process is placed under the blocker fewest steps from a
// root, the lowest PID of several. A queue on one lock is then its holder with
// every waiter directly below; Session.BlockedBy still names all of a
// process's blockers.
//
// A wait cycle — a deadlock in the moment before deadlock_timeout lets the
// server break it — that no head blocker holds up has the lowest PID in it
// as its root.
//
// It reads nothing: it is a derivation of a Sessions result.
func BlockingTree(sessions []*Session) []*BlockingNode {
	byPID := make(map[int]*Session, len(sessions))
	blocks := map[int][]int{} // blocker → the processes waiting on it
	for _, ss := range sessions {
		if ss == nil {
			continue
		}
		byPID[ss.PID] = ss
		for _, b := range ss.BlockedBy {
			blocks[b] = append(blocks[b], ss.PID)
		}
	}
	if len(blocks) == 0 {
		return nil
	}
	for _, w := range blocks {
		slices.Sort(w)
	}

	// Breadth first, a level at a time in PID order, so the first blocker to
	// reach a process is the one it belongs under.
	placed := map[int]bool{}
	place := func(pid int) *BlockingNode {
		placed[pid] = true
		return &BlockingNode{PID: pid, Session: byPID[pid]}
	}
	var roots []*BlockingNode
	for _, pid := range blockingRoots(byPID, blocks) {
		roots = append(roots, place(pid))
	}
	for level := roots; len(level) > 0; {
		var next []*BlockingNode
		for _, n := range level {
			for _, w := range blocks[n.PID] {
				if !placed[w] {
					n.Blocked = append(n.Blocked, place(w))
				}
			}
			next = append(next, n.Blocked...)
		}
		slices.SortFunc(next, func(a, b *BlockingNode) int { return cmp.Compare(a.PID, b.PID) })
		level = next
	}
	return roots
}

// blockingRoots is the PIDs a blocking tree starts from, in order: the head
// blockers, and the lowest PID of each cycle nothing outside it blocks. Every
// process in blocks is reached from one of them.
func blockingRoots(byPID map[int]*Session, blocks map[int][]int) []int {
	blockers := slices.Sorted(maps.Keys(blocks))
	// reach adds to seen pid and every process waiting on it, directly or not.
	reach := func(pid int, seen map[int]bool) {
		seen[pid] = true
		for stack := []int{pid}; len(stack) > 0; {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, n := range blocks[p] {
				if !seen[n] {
					seen[n] = true
					stack = append(stack, n)
				}
			}
		}
	}
	var roots []int
	reached := map[int]bool{}
	for _, b := range blockers {
		if !byPID[b].IsBlocked() {
			roots = append(roots, b)
			reach(b, reached)
		}
	}
	// What is left waits, directly or not, on a cycle no head blocker holds
	// up. The last blocker a pass over it has to start from is in such a
	// cycle, and the lowest PID in it: whatever blocks it, or a lower PID of
	// its cycle, would have reached it from an earlier start.
	for {
		root, found := 0, false
		pass := maps.Clone(reached)
		for _, b := range blockers {
			if !pass[b] {
				root, found = b, true
				reach(b, pass)
			}
		}
		if !found {
			break
		}
		roots = append(roots, root)
		reach(root, reached)
	}
	slices.Sort(roots)
	return roots
}

// cancelBackendStmt and terminateBackendStmt are the two signals.
const (
	cancelBackendStmt    = `SELECT pg_catalog.pg_cancel_backend($1)`
	terminateBackendStmt = `SELECT pg_catalog.pg_terminate_backend($1, $2)`
)

// WaitEvent is one wait event the server can report in
// pg_stat_activity's wait_event_type and wait_event, with the server's own
// description of it (pg_wait_events).
type WaitEvent struct {
	// Type is the wait_event_type (Activity, BufferPin, Client, Extension,
	// InjectionPoint, IO, IPC, Lock, LWLock, Timeout), Name the wait_event.
	Type, Name string

	// Description is what the process is waiting for, as the server words
	// it ("Waiting to read from a relation data file").
	Description string
}

// waitEventsSelect is WaitEvents' read on server num: "" before 17, which
// has no pg_wait_events.
func waitEventsSelect(num int) string {
	if !hasColumnSince(num, PostgreSQL17) {
		return ""
	}
	return `SELECT w.type, w.name, w.description
FROM pg_catalog.pg_wait_events w
ORDER BY w.type, w.name`
}

// WaitEvents returns the wait events the server can report, ordered by
// type and name. PostgreSQL 15 and 16 have no pg_wait_events: it is
// refused there with ErrUnsupportedVersion before anything is sent.
func (s *Server) WaitEvents(ctx context.Context) ([]*WaitEvent, error) {
	sql := waitEventsSelect(int(s.version))
	if sql == "" {
		return nil, refusalf(ErrUnsupportedVersion, "pgmo: read wait events: pg_wait_events needs %s or later; the server is %s", PostgreSQL17, s.version)
	}
	return scanRows(ctx, s.on(ctx), "read wait events", func(scan func(...any) error) (*WaitEvent, error) {
		var w WaitEvent
		if err := scan(&w.Type, &w.Name, &w.Description); err != nil {
			return nil, err
		}
		return &w, nil
	}, sql)
}

// CancelBackend cancels the query process pid is running
// (pg_cancel_backend); the session stays connected, and its transaction, if
// any, is left aborted. It reports false, with no error, when pid is no
// longer a server process — it ended in the meantime.
//
// A role may signal the processes of a role whose privileges it holds; a
// holder of pg_signal_backend any but a superuser's; a holder of
// pg_signal_autovacuum_worker (18) an autovacuum worker; a superuser any
// (Capabilities.InRole). Anything else fails with a permission error
// (IsPermissionDenied). Under WithScript the statement is captured and it
// reports false: nothing was signalled.
func (s *Server) CancelBackend(ctx context.Context, pid int) (bool, error) {
	if pid <= 0 {
		return false, invalidf("pgmo: cancel backend %d: a PID is positive", pid)
	}
	return s.signalBackend(ctx, fmt.Sprintf("cancel backend %d", pid), cancelBackendStmt, pid)
}

// TerminateBackend ends process pid's session (pg_terminate_backend), rolling
// back its transaction. With wait zero it returns once the signal is sent;
// with wait positive it waits up to that long (in whole milliseconds) for the
// process to exit, and reports false if it has not. It reports false, with
// no error, when pid is not a server process.
//
// The privileges are CancelBackend's. Terminating the session the call runs
// on ends it with the call: the error is then the lost connection's.
func (s *Server) TerminateBackend(ctx context.Context, pid int, wait time.Duration) (bool, error) {
	what := fmt.Sprintf("terminate backend %d", pid)
	switch {
	case pid <= 0:
		return false, invalidf("pgmo: %s: a PID is positive", what)
	case wait < 0:
		return false, invalidf("pgmo: %s: the wait %v is negative", what, wait)
	}
	return s.signalBackend(ctx, what, terminateBackendStmt, pid, wait.Milliseconds())
}

// signalBackend runs one signal statement, returning the function's boolean.
// It is a SELECT of a function with effects, so it goes through execScan,
// never retried.
func (s *Server) signalBackend(ctx context.Context, what, stmt string, args ...any) (bool, error) {
	if captured, err := s.capture(ctx, s.database, stmt, args); captured || err != nil {
		if err != nil {
			return false, fmt.Errorf("pgmo: %s: %w", what, err)
		}
		return false, nil
	}
	ctx, release := s.bound(ctx)
	defer release()
	var ok bool
	if err := execScan(ctx, s.on(ctx), stmt, args, &ok); err != nil {
		return false, fmt.Errorf("pgmo: %s: %w", what, err)
	}
	s.observe(ctx, s.database, stmt, args)
	return ok, nil
}
