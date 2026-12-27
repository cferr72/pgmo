package pgmo_test

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// sessionTypes are the session read's column types, in SELECT order, so a
// NULL column (a timestamp, the blockers) still has its real type.
var sessionTypes = []uint32{
	pgtype.Int4OID, pgtype.Int4OID, pgtype.OIDOID, pgtype.TextOID,
	pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID,
	pgtype.TextOID, pgtype.TextOID, pgtype.Int4OID,
	pgtype.TimestamptzOID, pgtype.TimestamptzOID, pgtype.TimestamptzOID, pgtype.TimestamptzOID,
	pgtype.TextOID, pgtype.TextOID, pgtype.TextOID,
	pgtype.Int8OID, pgtype.Int8OID, pgtype.Int8OID, pgtype.TextOID, pgtype.TextOID,
	pgtype.BoolOID, pgtype.BoolOID, pgtype.Int4ArrayOID, pgtype.TimestamptzOID,
}

// Every Session field is filled from its own column; a NULL timestamp is the
// zero time and NULL blockers a nil BlockedBy, a blocker the server names
// several times is kept once, in the server's order; the scope is sent as $1.
func TestSessionsFillEveryField(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	f := pgmotest.New(t)
	f.On("pg_stat_activity", func(pgmotest.Query) pgmotest.Result {
		return pgmotest.Result{Types: sessionTypes, Rows: [][]any{
			{int32(101), int32(0), uint32(5), "app", uint32(10), "alice", "psql",
				"10.0.0.7", "client.lan", int32(50123),
				t0, t0.Add(time.Second), t0.Add(2 * time.Second), t0.Add(3 * time.Second),
				"Lock", "relation", "active",
				int64(4000000000), int64(733), int64(-42), "UPDATE t SET a = 1", "client backend",
				false, false, []int32{100, 100, 99, 0, 100, 0}, t0.Add(4 * time.Second)},
			{int32(102), int32(0), uint32(0), "", uint32(0), "", "",
				"", "", int32(0),
				nil, nil, nil, nil,
				"", "", "",
				int64(0), int64(0), int64(0), "<insufficient privilege>", "",
				true, true, nil, t0.Add(4 * time.Second)},
		}}
	})
	s := f.Server()

	got, err := s.Sessions(t.Context(), pgmo.ClientSessions)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%d sessions, want 2", len(got))
	}
	a := got[0]
	want := pgmo.Session{
		PID: 101, DatabaseOID: 5, Database: "app", RoleOID: 10, Role: "alice", ApplicationName: "psql",
		ClientAddr: "10.0.0.7", ClientHostname: "client.lan", ClientPort: 50123,
		BackendStart: t0, XactStart: t0.Add(time.Second), QueryStart: t0.Add(2 * time.Second), StateChange: t0.Add(3 * time.Second),
		WaitEventType: "Lock", WaitEvent: "relation", State: "active",
		BackendXID: 4000000000, BackendXmin: 733, QueryID: -42, Query: "UPDATE t SET a = 1", BackendType: "client backend",
		BlockedBy: []int{100, 99, 0},
	}
	if !a.BackendStart.Equal(want.BackendStart) || !a.StateChange.Equal(want.StateChange) || !a.SampledAt.Equal(t0.Add(4*time.Second)) {
		t.Errorf("times = %v, %v, %v", a.BackendStart, a.StateChange, a.SampledAt)
	}
	a.BackendStart, a.XactStart, a.QueryStart, a.StateChange = want.BackendStart, want.XactStart, want.QueryStart, want.StateChange
	if a.PID != want.PID || a.DatabaseOID != want.DatabaseOID || a.Database != want.Database || a.RoleOID != want.RoleOID ||
		a.Role != want.Role || a.ApplicationName != want.ApplicationName || a.ClientAddr != want.ClientAddr ||
		a.ClientHostname != want.ClientHostname || a.ClientPort != want.ClientPort || a.WaitEventType != want.WaitEventType ||
		a.WaitEvent != want.WaitEvent || a.State != want.State || a.BackendXID != want.BackendXID ||
		a.BackendXmin != want.BackendXmin || a.QueryID != want.QueryID || a.Query != want.Query ||
		a.BackendType != want.BackendType || a.IsCurrent || a.DetailsHidden || !slices.Equal(a.BlockedBy, want.BlockedBy) {
		t.Errorf("session = %+v\nwant      %+v", *a, want)
	}
	if !a.IsBlocked() {
		t.Error("IsBlocked false for a session with blockers")
	}
	b := got[1]
	if !b.IsCurrent || !b.DetailsHidden || b.Query != "" || b.BlockedBy != nil || !b.BackendStart.IsZero() || b.IsBlocked() {
		t.Errorf("hidden session = %+v", *b)
	}

	if _, err := s.Sessions(t.Context(), pgmo.AllSessions); err != nil {
		t.Fatal(err)
	}
	var scopes []any
	for _, q := range f.Queries() {
		if strings.Contains(q.Text, "pg_stat_activity") {
			scopes = append(scopes, q.Arg(0))
		}
	}
	if !slices.Equal(scopes, []any{true, false}) {
		t.Errorf("scope args = %v, want [true false]", scopes)
	}
}

// No row for a PID is ErrNotFound.
func TestSessionByPIDNotFound(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_stat_activity", func(pgmotest.Query) pgmotest.Result { return pgmotest.Result{Types: sessionTypes} })
	if _, err := f.Server().SessionByPID(t.Context(), 7); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("SessionByPID of no session: %v, want ErrNotFound", err)
	}
}

// Every Lock field is filled from its own column; Database.Locks reads in
// its own database.
func TestLocksFillEveryField(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	types := []uint32{
		pgtype.Int4OID, pgtype.TextOID, pgtype.TextOID, pgtype.BoolOID, pgtype.TimestamptzOID, pgtype.BoolOID,
		pgtype.OIDOID, pgtype.TextOID, pgtype.OIDOID, pgtype.TextOID, pgtype.TextOID,
		pgtype.Int4OID, pgtype.Int2OID, pgtype.TextOID, pgtype.Int8OID,
		pgtype.OIDOID, pgtype.OIDOID, pgtype.Int2OID, pgtype.TextOID, pgtype.BoolOID,
	}
	row := []any{int32(101), "tuple", "ShareLock", false, t0, false,
		uint32(5), "app", uint32(16400), "public", "t",
		int32(3), int16(7), "", int64(3000000000),
		uint32(1259), uint32(16400), int16(2), "4/12", true}
	f := pgmotest.New(t)
	f.Database("other").On("pg_locks", func(pgmotest.Query) pgmotest.Result { return pgmotest.Result{Types: types, Rows: [][]any{row}} })
	f.On("pg_locks", func(pgmotest.Query) pgmotest.Result { return pgmotest.Result{Types: types, Rows: [][]any{row}} })
	s := f.Server()

	for name, read := range map[string]func() ([]*pgmo.Lock, error){
		"Server":   func() ([]*pgmo.Lock, error) { return s.Locks(t.Context()) },
		"Database": func() ([]*pgmo.Lock, error) { return s.DatabaseRef("other").Locks(t.Context()) },
	} {
		got, err := read()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want := pgmo.Lock{PID: 101, LockType: "tuple", Mode: "ShareLock", WaitStart: t0,
			DatabaseOID: 5, Database: "app", RelationOID: 16400, RelationSchema: "public", RelationName: "t",
			Page: 3, Tuple: 7, TransactionID: 3000000000, ClassID: 1259, ObjID: 16400, ObjSubID: 2,
			VirtualTransaction: "4/12", IsCurrent: true}
		if len(got) != 1 || !got[0].WaitStart.Equal(t0) {
			t.Fatalf("%s: %+v", name, got)
		}
		l := *got[0]
		l.WaitStart = t0
		if l != want {
			t.Errorf("%s: lock = %+v\nwant   %+v", name, l, want)
		}
	}
	if len(f.Database("other").Queries()) != 1 {
		t.Errorf("Database.Locks sent %d statements to its database, want 1", len(f.Database("other").Queries()))
	}
}

// tree renders a blocking tree as "pid(children…)" for comparison; a blocker
// not among the sessions is marked "?".
func tree(nodes []*pgmo.BlockingNode) string {
	var b strings.Builder
	for i, n := range nodes {
		if i > 0 {
			b.WriteString(" ")
		}
		if n.Session == nil {
			b.WriteString("?")
		}
		b.WriteString(strconv.Itoa(n.PID))
		if len(n.Blocked) > 0 {
			b.WriteString("(")
			b.WriteString(tree(n.Blocked))
			b.WriteString(")")
		}
	}
	return b.String()
}

func TestBlockingTree(t *testing.T) {
	ss := func(pid int, by ...int) *pgmo.Session { return &pgmo.Session{PID: pid, BlockedBy: by} }
	for _, c := range []struct {
		name     string
		sessions []*pgmo.Session
		want     string
	}{
		{"none", []*pgmo.Session{ss(1), ss(2)}, ""},
		{"chain", []*pgmo.Session{ss(3, 2), ss(1), ss(2, 1), ss(9)}, "1(2(3))"},
		{"two heads", []*pgmo.Session{ss(5, 4), ss(4), ss(2, 1), ss(1), ss(3, 1)}, "1(2 3) 4(5)"},
		{"waits on two heads", []*pgmo.Session{ss(1), ss(2), ss(3, 1, 2)}, "1(3) 2"},
		{"queue on one lock", []*pgmo.Session{ss(9), ss(1, 9), ss(2, 9, 1), ss(3, 9, 1, 2)}, "9(1 2 3)"},
		{"nearest head wins", []*pgmo.Session{ss(1), ss(2, 1), ss(9), ss(3, 2, 9)}, "1(2) 9(3)"},
		{"lowest of two as near", []*pgmo.Session{ss(1), ss(2), ss(8, 1), ss(7, 2), ss(9, 7, 8)}, "1(8) 2(7(9))"},
		{"blocker named twice", []*pgmo.Session{ss(1), ss(2, 1, 1)}, "1(2)"},
		{"prepared transaction", []*pgmo.Session{ss(3, 0)}, "?0(3)"},
		{"blocker not listed", []*pgmo.Session{ss(3, 7)}, "?7(3)"},
		{"cycle", []*pgmo.Session{ss(2, 1), ss(1, 2)}, "1(2)"},
		{"cycle with a waiter", []*pgmo.Session{ss(3, 2), ss(2, 1), ss(1, 2)}, "1(2(3))"},
		{"cycle with a lower waiter", []*pgmo.Session{ss(1, 3), ss(2, 3), ss(3, 2), ss(4, 1)}, "2(3(1(4)))"},
		{"two cycles", []*pgmo.Session{ss(5, 6), ss(6, 5), ss(2, 1), ss(1, 2), ss(3, 6)}, "1(2) 5(6(3))"},
		{"cycle feeding a cycle", []*pgmo.Session{ss(1, 2, 4), ss(2, 1), ss(3, 4), ss(4, 3)}, "3(4(1(2)))"},
		{"cycle behind a head", []*pgmo.Session{ss(9), ss(1, 2, 9), ss(2, 1)}, "9(1(2))"},
		{"nil session", []*pgmo.Session{nil, ss(2, 1), ss(1)}, "1(2)"},
	} {
		if got := tree(pgmo.BlockingTree(c.sessions)); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// A queue on one lock: pg_blocking_pids names the holder and every waiter
// ahead, so a tree repeating a process under each blocker had 2^(n-1) nodes.
func TestBlockingTreeLongQueue(t *testing.T) {
	const n = 500
	sessions := []*pgmo.Session{{PID: 1}}
	for pid := 2; pid <= n; pid++ {
		s := &pgmo.Session{PID: pid}
		for b := 1; b < pid; b++ {
			s.BlockedBy = append(s.BlockedBy, b)
		}
		sessions = append(sessions, s)
	}
	got := pgmo.BlockingTree(sessions)
	if len(got) != 1 || got[0].PID != 1 || len(got[0].Blocked) != n-1 {
		t.Fatalf("%d roots, want the holder alone with %d waiters", len(got), n-1)
	}
	for i, w := range got[0].Blocked {
		if w.PID != i+2 || len(w.Blocked) != 0 {
			t.Fatalf("waiter %d is %d with %d below, want %d with none", i, w.PID, len(w.Blocked), i+2)
		}
	}
}

// pg_wait_events is 17's: on 15 and 16 WaitEvents is refused before
// anything is sent.
func TestWaitEventsRefusedBefore17(t *testing.T) {
	for _, v := range []pgmo.ServerVersion{pgmo.PostgreSQL15, pgmo.PostgreSQL16} {
		f := pgmotest.New(t)
		f.Version = v
		if _, err := f.Server().WaitEvents(t.Context()); !errors.Is(err, pgmo.ErrUnsupportedVersion) {
			t.Errorf("WaitEvents on %s: %v, want ErrUnsupportedVersion", v, err)
		}
		for _, q := range f.Queries() {
			if strings.Contains(q.Text, "pg_wait_events") {
				t.Errorf("%s: sent %q", v, q.Text)
			}
		}
	}
}

// WaitEvents reads each row's type, name and description.
func TestWaitEventsRead(t *testing.T) {
	f := pgmotest.New(t)
	f.Version = pgmo.PostgreSQL17
	f.On("pg_wait_events", rowsOf(types(txt(3)),
		[]any{"IO", "DataFileRead", "Waiting for a read from a relation data file"}))
	got, err := f.Server().WaitEvents(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := pgmo.WaitEvent{Type: "IO", Name: "DataFileRead", Description: "Waiting for a read from a relation data file"}
	if len(got) != 1 || *got[0] != want {
		t.Errorf("rows = %+v", got)
	}
}

// Every BlockedBackend field is filled from its own column, the PIDs sent as
// $1; no PIDs sends nothing.
func TestBlockedBackends(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_blocking_pids", func(q pgmotest.Query) pgmotest.Result {
		if got, _ := q.Arg(0).([]int); !slices.Equal(got, []int{61, 70}) {
			t.Errorf("$1 = %v, want the PIDs asked for", q.Arg(0))
		}
		return pgmotest.Result{
			Types: []uint32{pgtype.Int4OID, pgtype.Int8OID, pgtype.Int4OID, pgtype.TextOID, pgtype.TextOID, pgtype.TextOID},
			Rows:  [][]any{{int32(61), int64(12400), int32(57), "bob", "psql", "10.0.0.7"}}}
	})
	s := f.Server()
	before := len(f.Queries())
	if got, err := s.BlockedBackends(t.Context(), nil); err != nil || got != nil || len(f.Queries()) != before {
		t.Errorf("no PIDs: %v, %v, %d statements", got, err, len(f.Queries())-before)
	}
	got, err := s.BlockedBackends(t.Context(), []int{61, 70})
	if err != nil {
		t.Fatal(err)
	}
	want := pgmo.BlockedBackend{PID: 61, WaitTime: 12400 * time.Millisecond, BlockerPID: 57,
		BlockerRole: "bob", BlockerApplication: "psql", BlockerClient: "10.0.0.7"}
	if len(got) != 1 || got[0] != want {
		t.Errorf("BlockedBackends = %+v, want %+v", got, want)
	}
}

// A held lock blocks an awaited one on the same object in a conflicting
// mode: the server's conflict table, which is symmetric.
func TestLockBlocks(t *testing.T) {
	modes := []string{"AccessShareLock", "RowShareLock", "RowExclusiveLock", "ShareUpdateExclusiveLock",
		"ShareLock", "ShareRowExclusiveLock", "ExclusiveLock", "AccessExclusiveLock"}
	table := []string{ // row: held; column: awaited; X: conflict
		".......X",
		"......XX",
		"....XXXX",
		"...XXXXX",
		"..XX.XXX",
		"..XXXXXX",
		".XXXXXXX",
		"XXXXXXXX",
	}
	lock := func(vxid, mode string, granted bool) *pgmo.Lock {
		return &pgmo.Lock{LockType: "relation", DatabaseOID: 5, RelationOID: 16400, Page: -1, Tuple: -1,
			VirtualTransaction: vxid, Mode: mode, Granted: granted}
	}
	for i, held := range modes {
		for j, awaited := range modes {
			if got, want := lock("3/7", held, true).Blocks(lock("4/2", awaited, false)), table[i][j] == 'X'; got != want {
				t.Errorf("held %s, awaited %s: Blocks = %v, want %v", held, awaited, got, want)
			}
		}
	}
	h, w := lock("3/7", "AccessExclusiveLock", true), lock("4/2", "AccessShareLock", false)
	if lock("4/2", "AccessExclusiveLock", true).Blocks(w) {
		t.Error("a lock blocks its own process's")
	}
	if w.Blocks(h) || h.Blocks(lock("4/2", "AccessShareLock", true)) || lock("3/7", "AccessExclusiveLock", false).Blocks(w) {
		t.Error("Blocks holds between other than a held lock and an awaited one")
	}
	if lock("3/7", "SIReadLock", true).Blocks(w) {
		t.Error("a predicate lock blocks")
	}
	for name, change := range map[string]func(*pgmo.Lock){
		"type":     func(l *pgmo.Lock) { l.LockType = "extend" },
		"database": func(l *pgmo.Lock) { l.DatabaseOID = 6 },
		"relation": func(l *pgmo.Lock) { l.RelationOID++ },
		"page":     func(l *pgmo.Lock) { l.Page = 0 },
		"tuple":    func(l *pgmo.Lock) { l.Tuple = 0 },
		"vxid":     func(l *pgmo.Lock) { l.VirtualXID = "3/7" },
		"xid":      func(l *pgmo.Lock) { l.TransactionID = 9 },
		"class":    func(l *pgmo.Lock) { l.ClassID = 1 },
		"object":   func(l *pgmo.Lock) { l.ObjID = 1 },
		"subid":    func(l *pgmo.Lock) { l.ObjSubID = 1 },
	} {
		o := *h
		change(&o)
		if o.Blocks(w) {
			t.Errorf("a lock with another %s blocks", name)
		}
	}
}
