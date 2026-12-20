//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo/pgsql"
)

// TestLiveStderrMixedVerbosityIsLossless uses per-session log_error_verbosity
// and changes it while a parser is already active. No %e is in the prefix, so
// the parser must preserve every message and leave SQLSTATE unknown.
func TestLiveStderrMixedVerbosityIsLossless(t *testing.T) {
	_, ctx, done := liveDBTimeout(t, time.Minute)
	t.Cleanup(done)
	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	info, err := s.ServerLog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := info.Available(); err != nil {
		t.Skipf("no log files to read: %v", err)
	}
	if strings.Contains(info.LinePrefix, "%e") {
		t.Skip("stderr prefix provides authoritative SQLSTATE; this test covers prefixes without SQLSTATE")
	}
	path := info.Current[LogStderr]
	if path == "" {
		t.Skip("no current stderr log")
	}
	parser, err := info.Parser(LogStderr)
	if err != nil {
		t.Fatal(err)
	}
	verbose, err := pgx.Connect(ctx, *liveConnString)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = verbose.Close(context.Background()) })
	terse, err := pgx.Connect(ctx, *liveConnString)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terse.Close(context.Background()) })
	if _, err := verbose.Exec(ctx, "SET log_error_verbosity = verbose"); err != nil {
		t.Fatal(err)
	}
	if _, err := terse.Exec(ctx, "SET log_error_verbosity = terse"); err != nil {
		t.Fatal(err)
	}
	markers := []string{"pgmo-mixed-verbose-ABCDE", "pgmo-mixed-terse-42P01"}
	if _, err := verbose.Exec(ctx, "DO $$BEGIN RAISE WARNING 'ABCDE: "+markers[0]+"'; END$$"); err != nil {
		t.Fatal(err)
	}
	if _, err := terse.Exec(ctx, "DO $$BEGIN RAISE WARNING '42P01: "+markers[1]+"'; END$$"); err != nil {
		t.Fatal(err)
	}
	if _, err := verbose.Exec(ctx, "SET log_error_verbosity = default"); err != nil {
		t.Fatal(err)
	}
	markers = append(markers, "pgmo-mixed-runtime-ABCDE")
	if _, err := verbose.Exec(ctx, "DO $$BEGIN RAISE WARNING 'ABCDE: "+markers[2]+"'; RAISE WARNING 'pgmo-mixed-sentinel'; END$$"); err != nil {
		t.Fatal(err)
	}
	var offset int64
	var entries []*LogEntry
	waitFor := func(marker string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			f, err := s.LogFileRef(path).Read(ctx, offset, 64<<10)
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Data) > 0 {
				entries = append(entries, parser.Feed(f.Data)...)
				offset = f.End()
			}
			for _, e := range entries {
				if strings.Contains(e.Message, marker) {
					if e.SQLState != "" {
						t.Errorf("stderr inferred SQLSTATE for %q: %+v", marker, e)
					}
					return
				}
			}
		}
		t.Errorf("marker %q not found in parsed stderr", marker)
	}
	waitFor(markers[0])
	waitFor(markers[1])
	waitFor(markers[2])
}

// TestLiveServerLogUTF8LinePrefix checks the stderr bytes written by a server
// whose log_line_prefix contains UTF-8 literal text. Run against a disposable
// PostgreSQL instance configured with logging_collector and a prefix such as
// "Zürich %m [%p] %u@%d ".
func TestLiveServerLogUTF8LinePrefix(t *testing.T) {
	admin, ctx, done := liveDBTimeout(t, time.Minute)
	t.Cleanup(done)
	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	info, err := s.ServerLog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := info.Available(); err != nil {
		t.Skipf("no log files to read: %v", err)
	}
	if !strings.ContainsAny(info.LinePrefix, "üà京") {
		t.Skipf("log_line_prefix %q does not contain the UTF-8 text configured for this test", info.LinePrefix)
	}
	if !strings.Contains(info.LinePrefix, "%m") || !strings.Contains(info.LinePrefix, "%p") {
		t.Skipf("log_line_prefix %q does not expose the timestamp and process ID needed by this test", info.LinePrefix)
	}
	path := info.Current[LogStderr]
	if path == "" {
		t.Skip("no current stderr log")
	}
	marker := fmt.Sprintf("pgmo-utf8-prefix-%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "DO $$BEGIN RAISE WARNING '"+marker+"'; END$$"); err != nil {
		t.Fatal(err)
	}
	parser, err := info.Parser(LogStderr)
	if err != nil {
		t.Fatal(err)
	}
	var offset int64
	var found *LogEntry
	for deadline := time.Now().Add(10 * time.Second); found == nil && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		chunk, err := s.LogFileRef(path).Read(ctx, offset, 64<<10)
		if err != nil {
			t.Fatal(err)
		}
		if len(chunk.Data) > 0 {
			entries := parser.Feed(chunk.Data)
			if chunk.End() == chunk.FileSize {
				entries = append(entries, parser.Flush()...)
			}
			for _, entry := range entries {
				if entry.Message == marker {
					found = entry
					break
				}
			}
			offset = chunk.End()
		}
	}
	if found == nil {
		t.Fatal("UTF-8-prefixed warning was not parsed from stderr")
	}
	if found.Severity != "WARNING" || found.Time.IsZero() || found.PID <= 0 ||
		strings.Contains(info.LinePrefix, "%u") && found.User != "postgres" ||
		strings.Contains(info.LinePrefix, "%d") && found.Database != "postgres" {
		t.Errorf("parsed UTF-8-prefixed warning: %+v (prefix %q)", *found, info.LinePrefix)
	}
}

// TestLiveServerLog logs a warning of its own and finds it, parsed, in the
// current file of every format the server writes; reads a tail; checks
// what a plain role and a pg_monitor member may do; and rotates the log.
// Needs the logging collector running (skipped otherwise), and a superuser.
// P6.4.
func TestLiveServerLog(t *testing.T) {
	admin, ctx, done := liveDBTimeout(t, time.Minute)
	t.Cleanup(done)
	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, ApplicationName: "pgmo - live server log"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	l, err := s.ServerLog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Available(); err != nil {
		t.Skipf("no log files to read: %v", err)
	}
	var dir, prefix, tz, dest string
	if err := admin.QueryRow(ctx, "SELECT current_setting('log_directory'), current_setting('log_line_prefix'), "+
		"current_setting('log_timezone'), current_setting('log_destination')").Scan(&dir, &prefix, &tz, &dest); err != nil {
		t.Fatal(err)
	}
	if l.Directory != dir || l.LinePrefix != prefix || l.TimeZone != tz || l.Destination != dest || l.SettingsHidden ||
		!l.CanList || !l.CanNameCurrent || !l.CanRead || !l.CanRotate || len(l.Formats) == 0 || l.FileName == "" {
		t.Errorf("ServerLog = %+v", *l)
	}
	for _, f := range l.Formats {
		if !strings.HasPrefix(l.Current[f], dir+"/") {
			t.Errorf("current %v file %q not in %q", f, l.Current[f], dir)
		}
	}

	// A warning of a session of its own, with a detail over two lines and a
	// hint: logged at the default log_min_messages.
	marker := fmt.Sprintf("pgmo-live-log-%d", time.Now().UnixNano())
	var pid int
	err = s.InTransaction(ctx, func(ctx context.Context) error {
		if err := s.on(ctx).QueryRow(ctx, "SELECT pg_catalog.pg_backend_pid()").Scan(&pid); err != nil {
			return err
		}
		_, err := s.on(ctx).Exec(ctx, "DO $$BEGIN RAISE WARNING '"+marker+"' USING DETAIL = E'one\\ntwo', HINT = 'h'; END$$")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}

	files, err := s.LogFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range l.Formats {
		i := slices.IndexFunc(files, func(x *LogFile) bool { return x.Path == l.Current[f] })
		if i < 0 {
			t.Errorf("%v: current file %q not listed among %d", f, l.Current[f], len(files))
			continue
		}
		file := files[i]
		if !file.Current || file.Format != f || file.Size <= 0 || file.Modified.IsZero() || file.Server() != s {
			t.Errorf("%v: listed as %+v", f, *file)
		}
		// The collector writes asynchronously: read the file whole until
		// the warning is there.
		var found *LogEntry
		for deadline := time.Now().Add(10 * time.Second); found == nil && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
			p, err := l.Parser(f)
			if err != nil {
				t.Fatal(err)
			}
			var entries []*LogEntry
			for off := int64(0); ; {
				c, err := file.Read(ctx, off, 64<<10)
				if err != nil {
					t.Fatal(err)
				}
				if c.Offset != off {
					t.Fatalf("%v: read at %d returned offset %d", f, off, c.Offset)
				}
				entries = append(entries, p.Feed(c.Data)...)
				if len(c.Data) == 0 {
					break
				}
				off = c.End()
			}
			entries = append(entries, p.Flush()...)
			if i := slices.IndexFunc(entries, func(e *LogEntry) bool { return e.Message == marker }); i >= 0 {
				found = entries[i]
			}
		}
		if found == nil {
			t.Errorf("%v: the warning never appeared in %s", f, file.Path)
			continue
		}
		if found.Severity != "WARNING" || found.Detail != "one\ntwo" || found.Hint != "h" ||
			(f != LogStderr || strings.Contains(prefix, "%p")) && found.PID != pid ||
			f != LogStderr && (found.Database != s.CurrentDatabase() || found.Application != "pgmo - live server log" || found.SQLState != "01000") ||
			time.Since(found.Time) > time.Minute && (f != LogStderr || strings.Contains(prefix, "%m")) {
			t.Errorf("%v: entry %+v", f, *found)
		}

		// A tail: the last bytes, at the offset the size puts them.
		tail, err := file.Read(ctx, -100, 100)
		if err != nil {
			t.Fatal(err)
		}
		if tail.Offset != max(tail.FileSize-100, 0) || int64(len(tail.Data)) != tail.FileSize-tail.Offset {
			t.Errorf("%v: tail %d bytes at %d of %d", f, len(tail.Data), tail.Offset, tail.FileSize)
		}
	}
	if _, err := s.LogFileRef(dir+"/pgmo-no-such-file.log").Read(ctx, 0, 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing file: %v, want ErrNotFound", err)
	}

	// A plain role sees the public settings only, may not list or read; a
	// pg_monitor member may list, and name the current files from 17.
	weak := fmt.Sprintf("pgmo_live_log_%d", time.Now().UnixNano())
	monitor := weak + "_mon"
	if _, err := admin.Exec(ctx, "CREATE ROLE "+pgsql.QuoteIdent(weak)+" NOLOGIN; CREATE ROLE "+pgsql.QuoteIdent(monitor)+" NOLOGIN IN ROLE pg_monitor"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP ROLE "+pgsql.QuoteIdent(weak)+"; DROP ROLE "+pgsql.QuoteIdent(monitor)); err != nil {
			t.Errorf("drop roles: %v", err)
		}
	})
	as := func(role string, fn func(ctx context.Context)) {
		err := s.InTransaction(ctx, func(ctx context.Context) error {
			if _, err := s.on(ctx).Exec(ctx, "SET LOCAL ROLE "+pgsql.QuoteIdent(role)); err != nil {
				return err
			}
			fn(ctx)
			return errors.New("roll back")
		})
		if err == nil || err.Error() != "roll back" {
			t.Fatalf("as %s: %v", role, err)
		}
	}
	current := s.LogFileRef(l.Current[l.Formats[0]])
	as(weak, func(ctx context.Context) {
		wl, err := s.ServerLog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !wl.SettingsHidden || wl.Directory != "" || wl.CanList || wl.CanNameCurrent || wl.CanRead || wl.CanRotate ||
			len(wl.Current) != 0 || wl.LinePrefix != prefix || !wl.Collector {
			t.Errorf("as %s: %+v", weak, *wl)
		}
		if _, err := s.LogFiles(ctx); !IsPermissionDenied(err) {
			t.Errorf("LogFiles as %s: %v, want a permission error", weak, err)
		}
	})
	as(weak, func(ctx context.Context) {
		if _, err := current.Read(ctx, 0, 10); !IsPermissionDenied(err) {
			t.Errorf("Read as %s: %v, want a permission error", weak, err)
		}
	})
	as(weak, func(ctx context.Context) {
		if _, err := s.RotateLogFile(ctx); !IsPermissionDenied(err) {
			t.Errorf("RotateLogFile as %s: %v, want a permission error", weak, err)
		}
	})
	as(monitor, func(ctx context.Context) {
		ml, err := s.ServerLog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		named := s.Version() >= 170000
		if ml.SettingsHidden || ml.Directory != dir || !ml.CanList || ml.CanNameCurrent != named || ml.CanRead ||
			(len(ml.Current) > 0) != named {
			t.Errorf("as %s: %+v", monitor, *ml)
		}
		mf, err := s.LogFiles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(mf) == 0 || slices.ContainsFunc(mf, func(f *LogFile) bool { return f.Current }) != named {
			t.Errorf("as %s: %d files, current named %v", monitor, len(mf), named)
		}
	})

	// Rotation starts new files, named by the time: past the second the
	// current ones were named in.
	time.Sleep(1100 * time.Millisecond)
	if ok, err := s.RotateLogFile(ctx); err != nil || !ok {
		t.Fatalf("RotateLogFile: %v, %v", ok, err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		after, err := s.ServerLog(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if after.Current[l.Formats[0]] != l.Current[l.Formats[0]] {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still writing %s after rotating", l.Current[l.Formats[0]])
		}
	}
}
