package pgmo

// server_log_deadlock.go decodes a deadlock's log entry: gosmo's
// deadlock_report.go over what PostgreSQL records. There is no report but the
// entry of the statement the server ended: its DETAIL has a line per process
// in the cycle — what it waits for and which process blocks it — and then, in
// the log alone (the client's copy leaves them out), each one's query.

import (
	"regexp"
	"strconv"
	"strings"
)

// sqlStateDeadlock is deadlock_detected.
const sqlStateDeadlock = "40P01"

// deadlockMessage is its primary message, untranslated.
const deadlockMessage = "deadlock detected"

// DeadlockReport is one deadlock: the processes of the cycle, each blocked by
// the next and the last by the first.
type DeadlockReport struct {
	// Victim is the PID of the process whose statement the server ended to
	// break the cycle: the one that logged it.
	Victim    int
	Processes []DeadlockProcess
}

// Process returns the process with the given PID, and whether there is one.
func (r *DeadlockReport) Process(pid int) (*DeadlockProcess, bool) {
	for i := range r.Processes {
		if r.Processes[i].PID == pid {
			return &r.Processes[i], true
		}
	}
	return nil, false
}

// DeadlockProcess is one process of a deadlock.
type DeadlockProcess struct {
	PID    int
	Victim bool
	// LockMode is the mode it waited to acquire ("ShareLock"), on Resource;
	// BlockedBy the process holding it, or ahead of it in the lock's queue.
	LockMode  string
	Resource  DeadlockResource
	BlockedBy int
	// Query is what it was running, as pg_stat_activity had it: cut at
	// track_activity_query_size, and not the statement that took the lock it
	// holds, which the server does not record. Empty when the entry lacks it.
	Query string
}

// DeadlockResource is what a process of a deadlock waited to lock.
type DeadlockResource struct {
	// Text is the server's own wording: "transaction 745", "relation 16384
	// of database 5", "advisory lock [5,7,8,2]".
	Text string
	// Relation is the relation of a lock on one, its pages, tuples or
	// extension, and Database the database the resource is in; 0 where Text
	// names none. A wait for a row is one for the transaction that changed
	// it, so it names neither: the entry's Context has the victim's relation.
	Relation OID
	Database OID
}

// IsDeadlock reports whether the entry is a deadlock's: SQLSTATE 40P01, or
// where the stderr format carries no SQLSTATE, the server's untranslated
// message. A deadlock whose error a function caught is never logged.
func (e *LogEntry) IsDeadlock() bool {
	if e.SQLState != "" {
		return e.SQLState == sqlStateDeadlock
	}
	// log_error_verbosity = verbose writes the SQLSTATE before the message.
	return strings.TrimPrefix(e.Message, sqlStateDeadlock+": ") == deadlockMessage
}

var (
	deadlockWait = regexp.MustCompile(`^Process (\d+) waits for (.+?) on (.+); blocked by process (\d+)\.$`)
	// DescribeLockTag's forms. An advisory lock starts with its database.
	deadlockRelation = regexp.MustCompile(`(?:^| )relation (\d+) of database (\d+)$`)
	deadlockDatabase = regexp.MustCompile(` of database (\d+)$`)
	deadlockAdvisory = regexp.MustCompile(`^advisory lock \[(\d+),`)
)

// DecodeDeadlockReport reads a deadlock's log entry. An entry that is not one,
// or whose detail is not in the server's untranslated words (another
// lc_messages, log_error_verbosity = terse, an error raised with the same
// SQLSTATE), is refused with ErrInvalidRequest.
func DecodeDeadlockReport(e *LogEntry) (*DeadlockReport, error) {
	const op = "pgmo: decode a deadlock report"
	if e == nil || !e.IsDeadlock() {
		return nil, invalidf("%s: the log entry is not a deadlock's", op)
	}
	r := &DeadlockReport{}
	rest := e.Detail
	for rest != "" {
		line, after, _ := strings.Cut(rest, "\n")
		m := deadlockWait.FindStringSubmatch(line)
		if m == nil {
			break
		}
		r.Processes = append(r.Processes, DeadlockProcess{PID: atoiLog(m[1]), LockMode: m[2],
			Resource: deadlockResource(m[3]), BlockedBy: atoiLog(m[4])})
		rest = after
	}
	if len(r.Processes) == 0 {
		return nil, invalidf("%s: its detail does not say which processes waited", op)
	}
	// The queries, in the same order. One may run over lines, so it ends
	// where the next process's starts, not at a line's end.
	head := func(i int) string { return "Process " + strconv.Itoa(r.Processes[i].PID) + ": " }
	for i := range r.Processes {
		text, ok := strings.CutPrefix(rest, head(i))
		if !ok {
			break
		}
		rest = ""
		if i+1 < len(r.Processes) {
			if at := strings.Index(text, "\n"+head(i+1)); at >= 0 {
				text, rest = text[:at], text[at+1:]
			}
		}
		r.Processes[i].Query = text
	}
	// The detecting process starts the list, and is the one ended. A stderr
	// prefix without %p leaves the entry without its PID.
	r.Victim = r.Processes[0].PID
	if _, ok := r.Process(e.PID); ok {
		r.Victim = e.PID
	}
	for i := range r.Processes {
		r.Processes[i].Victim = r.Processes[i].PID == r.Victim
	}
	return r, nil
}

func deadlockResource(text string) DeadlockResource {
	oid := func(s string) OID { n, _ := strconv.ParseUint(s, 10, 32); return OID(n) }
	res := DeadlockResource{Text: text}
	if m := deadlockRelation.FindStringSubmatch(text); m != nil {
		res.Relation, res.Database = oid(m[1]), oid(m[2])
	} else if m := deadlockDatabase.FindStringSubmatch(text); m != nil {
		res.Database = oid(m[1])
	} else if m := deadlockAdvisory.FindStringSubmatch(text); m != nil {
		res.Database = oid(m[1])
	}
	return res
}
