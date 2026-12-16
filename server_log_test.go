package pgmo_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// serverLogTypes are ServerLog's column types.
var serverLogTypes = types(one(pgtype.BoolOID), txt(3), one(pgtype.BoolOID), txt(3), repeat(4, pgtype.BoolOID))

// ServerLog fills every field: the file formats of log_destination in
// LogFormat order, the current files by format (a format not written left
// out); a collector that is off is reported by Available, not by the read.
func TestServerLogSetup(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_settings c", rowsOf(serverLogTypes,
		[]any{true, "jsonlog, syslog,stderr", "log", "postgresql-%a.log", false, "%m [%p] ", "Europe/Berlin", "C",
			true, true, true, false}))
	f.On("SELECT ARRAY[", rowsOf(types(one(pgtype.TextArrayOID)), []any{[]string{"log/postgresql-Sun.log", "", "log/postgresql-Sun.json"}}))
	l, err := f.Server().ServerLog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !l.Collector || l.Destination != "jsonlog, syslog,stderr" || len(l.Formats) != 2 || l.Formats[0] != pgmo.LogJSON ||
		l.Formats[1] != pgmo.LogStderr || l.Directory != "log" || l.FileName != "postgresql-%a.log" || l.SettingsHidden ||
		l.LinePrefix != "%m [%p] " || l.TimeZone != "Europe/Berlin" || l.Messages != "C" ||
		!l.CanList || !l.CanNameCurrent || !l.CanRead || l.CanRotate || l.Server() == nil ||
		len(l.Current) != 2 || l.Current[pgmo.LogStderr] != "log/postgresql-Sun.log" || l.Current[pgmo.LogJSON] != "log/postgresql-Sun.json" {
		t.Errorf("ServerLog = %+v", *l)
	}
	if err := l.Available(); err != nil {
		t.Errorf("Available = %v", err)
	}
	if p, err := l.Parser(pgmo.LogStderr); err != nil || p == nil {
		t.Errorf("Parser = %v, %v", p, err)
	}

	// A role that may not call pg_current_logfile is not sent it: the
	// server would refuse the statement, whatever guards the call.
	off := pgmotest.New(t)
	off.On("pg_settings c", rowsOf(serverLogTypes,
		[]any{false, "stderr", "", "", true, "", "UTC", "", false, false, false, false}))
	l, err = off.Server().ServerLog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Available(); !errors.Is(err, pgmo.ErrUnsupported) || !strings.Contains(err.Error(), "logging_collector") {
		t.Errorf("collector off: Available = %v", err)
	}
	if !l.SettingsHidden || len(l.Current) != 0 {
		t.Errorf("collector off: %+v", *l)
	}
	for _, q := range off.Queries() {
		if strings.Contains(q.Text, "pg_current_logfile(") && !strings.Contains(q.Text, "has_function_privilege") {
			t.Errorf("sent to a role that may not: %s", q.Text)
		}
	}
	if err := (&pgmo.ServerLog{}).Available(); !errors.Is(err, pgmo.ErrHandleNotLoaded) {
		t.Errorf("zero ServerLog: Available = %v", err)
	}
}

// LogFiles fills every field, the format from the name; a missing log
// directory (58P01) lists nothing, any other failure is the error.
func TestLogFiles(t *testing.T) {
	t0 := time.Date(2026, 11, 29, 20, 0, 0, 0, time.UTC)
	f := pgmotest.New(t)
	f.On("has_function_privilege", rowsOf(types(one(pgtype.BoolOID)), []any{true}))
	f.On("pg_ls_logdir", rowsOf(types(txt(2), one(pgtype.Int8OID), tz(1), one(pgtype.BoolOID)),
		[]any{"a.json", "log/a.json", int64(10), t0, true},
		[]any{"a.csv", "", int64(20), t0, false},
		[]any{"a.log", "log/a.log", int64(30), t0, false}))
	files, err := f.Server().LogFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Fatalf("%d files", len(files))
	}
	if a := files[0]; a.Name != "a.json" || a.Path != "log/a.json" || a.Size != 10 || !a.Modified.Equal(t0) || !a.Current ||
		a.Format != pgmo.LogJSON || a.Server() == nil {
		t.Errorf("files[0] = %+v", *a)
	}
	if files[1].Format != pgmo.LogCSV || files[1].Path != "" || files[2].Format != pgmo.LogStderr {
		t.Errorf("files = %+v %+v", *files[1], *files[2])
	}

	if q := f.Queries(); !strings.Contains(q[len(q)-1].Text, "pg_current_logfile('jsonlog')") {
		t.Errorf("allowed, the listing does not ask: %s", q[len(q)-1].Text)
	}
	notAllowed := pgmotest.New(t)
	notAllowed.On("has_function_privilege", rowsOf(types(one(pgtype.BoolOID)), []any{false}))
	notAllowed.On("pg_ls_logdir", rowsOf(types(txt(2), one(pgtype.Int8OID), tz(1), one(pgtype.BoolOID)), []any{"a.log", "log/a.log", int64(1), t0, false}))
	if _, err := notAllowed.Server().LogFiles(t.Context()); err != nil {
		t.Fatal(err)
	}
	if q := notAllowed.Queries(); strings.Contains(q[len(q)-1].Text, "pg_current_logfile(") {
		t.Errorf("not allowed, the listing asks: %s", q[len(q)-1].Text)
	}

	missing := pgmotest.New(t)
	missing.On("has_function_privilege", rowsOf(types(one(pgtype.BoolOID)), []any{true}))
	missing.On("pg_ls_logdir", pgmotest.Fail(&pgconn.PgError{Code: "58P01", Message: `could not open directory "log"`}))
	if files, err := missing.Server().LogFiles(t.Context()); err != nil || files != nil {
		t.Errorf("no directory: %v, %v", files, err)
	}
	denied := pgmotest.New(t)
	denied.On("has_function_privilege", rowsOf(types(one(pgtype.BoolOID)), []any{false}))
	denied.On("pg_ls_logdir", pgmotest.Fail(&pgconn.PgError{Code: "42501", Message: "permission denied"}))
	if _, err := denied.Server().LogFiles(t.Context()); !pgmo.IsPermissionDenied(err) || !strings.HasPrefix(err.Error(), "pgmo: list the server log files: ") {
		t.Errorf("denied: %v", err)
	}
}

// Read binds the path, offset and length, returns the offset the server
// resolved, and reports a missing file as ErrNotFound; a handle without a
// path and a length that is not positive are refused before anything is
// sent.
func TestLogFileRead(t *testing.T) {
	f := pgmotest.New(t)
	readTypes := types(i8(2), one(pgtype.ByteaOID))
	f.On("pg_read_binary_file", func(q pgmotest.Query) pgmotest.Result {
		if q.Args[0] == "log/gone.log" {
			return pgmotest.Result{Types: readTypes, Rows: [][]any{{nil, int64(0), []byte{}}}}
		}
		return pgmotest.Result{Types: readTypes, Rows: [][]any{{int64(100), int64(90), []byte("0123456789")}}}
	})
	s := f.Server()
	file := s.LogFileRef("log/postgresql-Sun.csv")
	if file.Name != "postgresql-Sun.csv" || file.Format != pgmo.LogCSV || file.Path != "log/postgresql-Sun.csv" {
		t.Errorf("LogFileRef = %+v", *file)
	}
	if w := s.LogFileRef(`C:\pg\log\x.json`); w.Name != "x.json" || w.Format != pgmo.LogJSON {
		t.Errorf("LogFileRef(windows) = %+v", *w)
	}
	c, err := file.Read(t.Context(), -10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if c.Offset != 90 || c.FileSize != 100 || string(c.Data) != "0123456789" || c.End() != 100 {
		t.Errorf("chunk = %+v", *c)
	}
	q := f.Queries()
	q = q[len(q)-1:]
	if q[0].Args[0] != "log/postgresql-Sun.csv" || q[0].Args[1] != int64(-10) || q[0].Args[2] != int64(10) {
		t.Errorf("sent %+v", q)
	}
	if _, err := s.LogFileRef("log/gone.log").Read(t.Context(), 0, 10); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("gone: %v", err)
	}

	before := len(f.Queries())
	for name, call := range map[string]func(context.Context) error{
		"no path":     func(ctx context.Context) error { _, err := (&pgmo.LogFile{Name: "x.log"}).Read(ctx, 0, 1); return err },
		"zero length": func(ctx context.Context) error { _, err := file.Read(ctx, 0, 0); return err },
		"negative":    func(ctx context.Context) error { _, err := file.Read(ctx, 0, -5); return err },
	} {
		if err := call(t.Context()); !errors.Is(err, pgmo.ErrInvalidRequest) {
			t.Errorf("%s: %v, want ErrInvalidRequest", name, err)
		}
	}
	if q := f.Queries()[before:]; len(q) != 0 {
		t.Errorf("refusals sent %v", q)
	}
}

// The file choice: the current file by listing or by pg_current_logfile's
// path, the newest of a format no longer written, the richest format written,
// and the current files as handles.
func TestServerLogFileChoice(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_settings c", rowsOf(serverLogTypes,
		[]any{true, "stderr,jsonlog", "log", "p-%a.log", false, "%m ", "UTC", "C", false, true, true, false}))
	f.On("SELECT ARRAY[", rowsOf(types(one(pgtype.TextArrayOID)), []any{[]string{"log/p-Mon.log", "", "log/p-Mon.json"}}))
	l, err := f.Server().ServerLog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := f.Server()
	files := []*pgmo.LogFile{s.LogFileRef("log/p-Mon.json"), s.LogFileRef("log/p-Sun.csv"),
		s.LogFileRef("log/p-Mon.log"), s.LogFileRef("log/p-Sun.log"), s.LogFileRef("log/p-Sat.csv")}
	files[3].Path = "" // log_directory hidden: matched by name
	if !l.IsCurrent(files[0]) || l.IsCurrent(files[1]) || !l.IsCurrent(files[2]) || l.IsCurrent(nil) {
		t.Error("IsCurrent by path")
	}
	byName := s.LogFileRef("p-Mon.log")
	byName.Path = ""
	if !l.IsCurrent(byName) {
		t.Error("IsCurrent by name")
	}
	if got := l.CurrentFile(files, pgmo.LogStderr); got != files[2] {
		t.Errorf("CurrentFile(stderr) = %v", got)
	}
	if got := l.CurrentFile(files, pgmo.LogCSV); got != files[1] {
		t.Errorf("CurrentFile(csvlog), none current = %v, want the first listed", got)
	}
	if got := l.CurrentFile(files[2:4], pgmo.LogJSON); got != nil {
		t.Errorf("CurrentFile(jsonlog) of none = %v", got)
	}
	if got := l.PreferredFormat(files); got != pgmo.LogJSON {
		t.Errorf("PreferredFormat = %v, want jsonlog (written; csvlog is not)", got)
	}
	none := &pgmo.ServerLog{}
	if got := none.PreferredFormat(files); got != pgmo.LogCSV {
		t.Errorf("PreferredFormat, nothing written = %v, want csvlog (listed)", got)
	}
	if got := none.PreferredFormat(nil); got != pgmo.LogStderr {
		t.Errorf("PreferredFormat of nothing = %v", got)
	}
	cur := l.CurrentFiles()
	if len(cur) != 2 || cur[0].Path != "log/p-Mon.log" || cur[1].Path != "log/p-Mon.json" || !cur[0].Current || cur[1].Format != pgmo.LogJSON {
		t.Errorf("CurrentFiles = %v", cur)
	}
}

func TestLogFormatNames(t *testing.T) {
	for f, want := range map[pgmo.LogFormat]string{pgmo.LogStderr: "stderr", pgmo.LogCSV: "csvlog", pgmo.LogJSON: "jsonlog", 7: "LogFormat(7)"} {
		if got := f.String(); got != want {
			t.Errorf("%d: %q, want %q", int(f), got, want)
		}
	}
	for name, want := range map[string]pgmo.LogFormat{"a.log": pgmo.LogStderr, "a": pgmo.LogStderr, "a.csv": pgmo.LogCSV, "a.json": pgmo.LogJSON} {
		if got := pgmo.LogFormatOf(name); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}
