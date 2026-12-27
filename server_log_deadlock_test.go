package pgmo_test

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// testdata/server_log/deadlock.* are the entries of three deadlocks pg15
// logged in all three formats at once: three processes over rows, a relation
// against an advisory lock, and two over rows whose queries run over lines.
// The clients and names are changed.
func deadlocks(t *testing.T, f pgmo.LogFormat, ext string) []*pgmo.DeadlockReport {
	t.Helper()
	b, err := os.ReadFile("testdata/server_log/deadlock." + ext)
	if err != nil {
		t.Fatal(err)
	}
	var out []*pgmo.DeadlockReport
	for _, e := range parseAll(t, f, time.UTC, b) {
		if !e.IsDeadlock() {
			t.Errorf("%s: not a deadlock: %+v", ext, e)
			continue
		}
		r, err := pgmo.DecodeDeadlockReport(e)
		if err != nil {
			t.Fatal(err)
		}
		if r.Victim != e.PID {
			t.Errorf("%s: victim %d, logged by %d", ext, r.Victim, e.PID)
		}
		out = append(out, r)
	}
	return out
}

func TestDecodeDeadlockReport(t *testing.T) {
	got := deadlocks(t, pgmo.LogStderr, "log")
	if len(got) != 3 {
		t.Fatalf("%d deadlocks, want 3", len(got))
	}
	for f, ext := range map[pgmo.LogFormat]string{pgmo.LogCSV: "csv", pgmo.LogJSON: "json"} {
		if other := deadlocks(t, f, ext); !reflect.DeepEqual(other, got) {
			t.Errorf("%s reads otherwise than stderr:\n%+v\n%+v", ext, other, got)
		}
	}
	ring := got[0].Processes
	if len(ring) != 3 || ring[0].BlockedBy != ring[1].PID || ring[1].BlockedBy != ring[2].PID || ring[2].BlockedBy != ring[0].PID {
		t.Errorf("the cycle: %+v", ring)
	}
	if p := ring[2]; p.Victim || p.LockMode != "ShareLock" || p.Resource != (pgmo.DeadlockResource{Text: "transaction 251721"}) ||
		p.Query != `begin; update "Acc t" set v=9 where id=6; select pg_sleep(1); update "Acc t" set v=9 where id=4; commit` {
		t.Errorf("the last process: %+v", p)
	}
	locks := got[1].Processes
	if r := locks[0].Resource; r != (pgmo.DeadlockResource{Text: "advisory lock [1393446,7,8,2]", Database: 1393446}) {
		t.Errorf("advisory lock: %+v", r)
	}
	if r := locks[1].Resource; r.Relation != 1393452 || r.Database != 1393446 || locks[1].LockMode != "AccessExclusiveLock" {
		t.Errorf("relation: %+v", locks[1])
	}
	lines := got[2].Processes
	if lines[0].Query != "update \"Acc t\"\n   set v = 1 -- first\n where id=2;" || lines[1].Query != "update \"Acc t\" set v=2\n where id=1;" {
		t.Errorf("queries over lines: %q, %q", lines[0].Query, lines[1].Query)
	}
}

func TestDecodeDeadlockReportEdges(t *testing.T) {
	const waits = "Process 1 waits for ExclusiveLock on tuple (0,5) of relation 16384 of database 5; blocked by process 2.\n" +
		"Process 2 waits for ExclusiveLock on object 9 of class 1259 of database 5; blocked by process 1."
	r, err := pgmo.DecodeDeadlockReport(&pgmo.LogEntry{SQLState: "40P01", Detail: waits})
	if err != nil {
		t.Fatal(err)
	}
	// No PID in the prefix, no queries: the first process is the victim.
	if r.Victim != 1 || !r.Processes[0].Victim || r.Processes[1].Victim || r.Processes[0].Query != "" ||
		r.Processes[0].Resource.Relation != 16384 || r.Processes[0].Resource.Database != 5 ||
		r.Processes[1].Resource.Relation != 0 || r.Processes[1].Resource.Database != 5 {
		t.Errorf("%+v", r)
	}
	// A query holding a line that looks like the next process's wait.
	r, err = pgmo.DecodeDeadlockReport(&pgmo.LogEntry{SQLState: "40P01", PID: 2,
		Detail: waits + "\nProcess 1: a\nProcess 9: b\n\nProcess 2: "})
	if err != nil || r.Victim != 2 || r.Processes[0].Query != "a\nProcess 9: b\n" || r.Processes[1].Query != "" {
		t.Errorf("%+v, %v", r, err)
	}
	for _, e := range []*pgmo.LogEntry{nil, {Message: "something else"}, {SQLState: "40P01", Detail: "Prozess 1 wartet"},
		{SQLState: "40001", Message: "deadlock detected", Detail: waits}} {
		if _, err := pgmo.DecodeDeadlockReport(e); !errors.Is(err, pgmo.ErrInvalidRequest) || !strings.HasPrefix(err.Error(), "pgmo: decode") {
			t.Errorf("DecodeDeadlockReport(%+v) = %v", e, err)
		}
	}
	for msg, want := range map[string]bool{"deadlock detected": true, "40P01: deadlock detected": true, "deadlock detected!": false} {
		if got := (&pgmo.LogEntry{Message: msg}).IsDeadlock(); got != want {
			t.Errorf("IsDeadlock(%q) = %v", msg, got)
		}
	}
}
