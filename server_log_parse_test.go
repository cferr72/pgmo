package pgmo_test

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo"
)

// testdata/server_log holds one log written in all three formats at once by
// a scratch pg15 and pg18 (log_line_prefix '%m [%p] %q%u@%d ',
// log_timezone Europe/Berlin): the server's start, then a session's errors
// with a statement over four lines, a warning with a two-line detail, a hint
// and a context, a logged notice, an error inside a function with a
// two-line context — under log_error_verbosity = verbose, so with locations
// and the SQLSTATE in the stderr text — and a terse warning.
const samplePrefix = "%m [%p] %q%u@%d "

func berlin(t *testing.T) *time.Location {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no zone database:", err)
	}
	return loc
}

func sample(t *testing.T, version int, f pgmo.LogFormat) []byte {
	ext := map[pgmo.LogFormat]string{pgmo.LogStderr: "log", pgmo.LogCSV: "csv", pgmo.LogJSON: "json"}[f]
	b, err := os.ReadFile(fmt.Sprintf("testdata/server_log/pg%d.%s", version, ext))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func parser(t *testing.T, f pgmo.LogFormat, loc *time.Location) *pgmo.LogParser {
	p, err := pgmo.NewLogParser(pgmo.LogParserOptions{Format: f, LinePrefix: samplePrefix, Location: loc})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// parseAll parses data whole.
func parseAll(t *testing.T, f pgmo.LogFormat, loc *time.Location, data []byte) []*pgmo.LogEntry {
	p := parser(t, f, loc)
	return append(p.Feed(data), p.Flush()...)
}

// common is what all three formats say of an entry — what the stderr
// format's prefix and lines carry — with stderr's own spelling undone: the
// statement position it appends to the message, and an SQLSTATE it writes
// only under verbose.
type common struct {
	Time                                                time.Time
	PID                                                 int
	User, Database, Severity, SQLState                  string
	Message, Detail, Hint, Context, Statement, Location string
}

func commonOf(e *pgmo.LogEntry, stderr bool) common {
	c := common{e.Time, e.PID, e.User, e.Database, e.Severity, e.SQLState,
		e.Message, e.Detail, e.Hint, e.Context, e.Statement, e.Location}
	if !stderr && e.StatementPosition > 0 {
		c.Message += fmt.Sprintf(" at character %d", e.StatementPosition)
	}
	return c
}

// The three formats of one log parse to the same entries, and every field
// each format carries is read: the csvlog and jsonlog entries agree on all
// of them, stderr on what its prefix and lines say.
func TestParseServerLogSamples(t *testing.T) {
	loc := berlin(t)
	for _, v := range []int{15, 18} {
		stderr := parseAll(t, pgmo.LogStderr, loc, sample(t, v, pgmo.LogStderr))
		csv := parseAll(t, pgmo.LogCSV, loc, sample(t, v, pgmo.LogCSV))
		json := parseAll(t, pgmo.LogJSON, loc, sample(t, v, pgmo.LogJSON))
		if len(stderr) != 10 || len(csv) != 10 || len(json) != 10 {
			t.Fatalf("pg%d: %d stderr, %d csv, %d json entries, want 10", v, len(stderr), len(csv), len(json))
		}
		for i := range csv {
			c, j, s := *csv[i], *json[i], *stderr[i]
			// What only csvlog and jsonlog carry: equal but for Raw and
			// Offset, and RemotePort (none on a socket).
			c.Raw, j.Raw, c.Offset, j.Offset = "", "", 0, 0
			if !reflect.DeepEqual(c, j) {
				t.Errorf("pg%d entry %d:\ncsv  %+v\njson %+v", v, i, c, j)
			}
			want := commonOf(csv[i], false)
			want.SQLState = ""
			if c.SQLState != "" && strings.HasPrefix(s.Message, c.SQLState+": ") {
				want.Message = c.SQLState + ": " + want.Message
			}
			if got := commonOf(&s, true); got != want {
				t.Errorf("pg%d entry %d:\nstderr %+v\ncsv    %+v", v, i, got, want)
			}
		}

		// Spot checks of the values themselves.
		e := csv[5] // relation "no_such_table" does not exist
		if e.Severity != "ERROR" || e.SQLState != "42P01" || e.StatementPosition != 17 ||
			e.Statement != "SELECT *\n  FROM no_such_table\n  WHERE x = 'multi\nline';" ||
			e.User != "radu" || e.Database != "postgres" || e.Application != "p64 app" || e.RemoteHost != "[local]" ||
			e.BackendType != "client backend" || e.CommandTag != "SELECT" || e.SessionLine != 2 || e.VirtualXID == "" ||
			!strings.HasPrefix(e.Location, "parserOpenTable, parse_relation.c:") || e.SessionID == "" || e.SessionStart.IsZero() {
			t.Errorf("pg%d: %+v", v, *e)
		}
		if _, off := e.Time.Zone(); off != 3600 || e.Time.UTC().Hour() != 19 {
			t.Errorf("pg%d: time %v, want CET (UTC+1) read as 19h UTC", v, e.Time)
		}
		w := stderr[6] // the warning: detail over two lines
		if w.Severity != "WARNING" || w.SQLState != "" || w.Message != "01000: warn" || w.Detail != "two\nline detail" ||
			w.Hint != "a hint" || w.Context != "PL/pgSQL function inline_code_block line 1 at RAISE" ||
			strings.Count(w.Raw, "\n") != 5 || w.PID == 0 {
			t.Errorf("pg%d stderr warning: %+v", v, w)
		}
		if strings.Count(stderr[8].Context, "\n") != 1 || csv[0].Severity != "LOG" || csv[0].BackendType != "postmaster" {
			t.Errorf("pg%d: function context %q, first entry %+v", v, stderr[8].Context, *csv[0])
		}
		for _, entries := range [][]*pgmo.LogEntry{stderr, csv, json} {
			for i, e := range entries[1:] {
				if e.Offset <= entries[i].Offset {
					t.Errorf("pg%d: offsets not increasing at %d", v, i+1)
				}
			}
		}
	}
}

// Fed in chunks of any size — splitting lines, quoted CSV fields and UTF-8
// anywhere — a parser returns exactly the entries it returns for the whole
// file, offsets included.
func TestParseServerLogInChunks(t *testing.T) {
	loc := berlin(t)
	for _, v := range []int{15, 18} {
		for _, f := range []pgmo.LogFormat{pgmo.LogStderr, pgmo.LogCSV, pgmo.LogJSON} {
			data := sample(t, v, f)
			whole := parseAll(t, f, loc, data)
			for size := 1; size <= len(data); size += 1 + size/8 {
				p := parser(t, f, loc)
				var got []*pgmo.LogEntry
				for i := 0; i < len(data); i += size {
					got = append(got, p.Feed(data[i:min(i+size, len(data))])...)
				}
				if p.Next() != int64(len(data)) {
					t.Errorf("pg%d %v: Next %d, want %d", v, f, p.Next(), len(data))
				}
				got = append(got, p.Flush()...)
				if !reflect.DeepEqual(got, whole) {
					t.Fatalf("pg%d %v in chunks of %d: %d entries differ from the whole file's %d", v, f, size, len(got), len(whole))
				}
			}
		}
	}
}

// Started anywhere in the file, a parser skips the line it starts in and
// any continuation of an entry begun before it, and returns every entry
// that begins after: the whole file's from the first beginning past the
// first newline at or after the offset.
func TestParseServerLogFromAnOffset(t *testing.T) {
	loc := berlin(t)
	for _, v := range []int{15, 18} {
		for _, f := range []pgmo.LogFormat{pgmo.LogStderr, pgmo.LogCSV, pgmo.LogJSON} {
			data := sample(t, v, f)
			whole := parseAll(t, f, loc, data)
			for off := 1; off < len(data); off++ {
				p := parser(t, f, loc)
				p.Reset(int64(off))
				got := append(p.Feed(data[off:]), p.Flush()...)
				nl := int64(off + bytes.IndexByte(data[off:], '\n'))
				i := 0
				for i < len(whole) && whole[i].Offset <= nl {
					i++
				}
				if want := whole[i:]; !reflect.DeepEqual(got, want) && !(len(got) == 0 && len(want) == 0) {
					t.Fatalf("pg%d %v from %d: %d entries, want %d", v, f, off, len(got), len(want))
				}
			}
		}
	}
}

// log_line_prefix's escapes each fill their field, with padding, %q's
// optional tail, %% and an unknown escape; a line that is not the server's
// is an entry of its own, and a QUERY line fills InternalQuery.
func TestParseLinePrefixes(t *testing.T) {
	for _, c := range []struct {
		prefix, line string
		want         pgmo.LogEntry
	}{
		{"%t [%p]: [%l-1] user=%u,db=%d,app=%a,client=%h ",
			"2026-11-29 10:00:00 UTC [42]: [7-1] user=bob,db=app db,app=psql x,client=10.0.0.1 ERROR:  boom",
			pgmo.LogEntry{Time: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), PID: 42, SessionLine: 7, User: "bob",
				Database: "app db", Application: "psql x", RemoteHost: "10.0.0.1", Severity: "ERROR", Message: "boom"}},
		{"%-8u|%6p|%%|%Z|", "bob     |    42|%||LOG:  padded",
			pgmo.LogEntry{User: "bob", PID: 42, Severity: "LOG", Message: "padded"}},
		{"%r %c %v %x %e %Q %b|%i %P ", "10.1.2.3(5432) 6b0c7ec6.3cb98f 1/4 815 22012 -77 client backend|SELECT 9 ERROR:  x",
			pgmo.LogEntry{RemoteHost: "10.1.2.3", RemotePort: 5432, SessionID: "6b0c7ec6.3cb98f", VirtualXID: "1/4",
				TransactionID: 815, SQLState: "22012", QueryID: -77, BackendType: "client backend", CommandTag: "SELECT",
				LeaderPID: 9, Severity: "ERROR", Message: "x"}},
		{"%n %s ", "1764410400.250 2026-11-29 10:00:00 UTC FATAL:  y",
			pgmo.LogEntry{Time: time.UnixMilli(1764410400250).UTC(), SessionStart: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
				Severity: "FATAL", Message: "y"}},
		{"%m [%p] %q%u@%d ", "2026-11-29 10:00:00.000 UTC [7] LOG:  checkpoint starting: time",
			pgmo.LogEntry{Time: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), PID: 7, Severity: "LOG", Message: "checkpoint starting: time"}},
		// %L (18+): read past, for a session, a process without one, and
		// padded; an older server writes nothing for it.
		{"%m [%p] %L %q%u@%d ", "2026-11-29 10:00:00.000 UTC [7] 172.17.0.7 bob@app ERROR:  division by zero",
			pgmo.LogEntry{Time: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), PID: 7, User: "bob", Database: "app",
				Severity: "ERROR", Message: "division by zero"}},
		{"%m [%p] %L %q%u@%d ", "2026-11-29 10:00:00.000 UTC [7] [none] LOG:  checkpoint starting: time",
			pgmo.LogEntry{Time: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), PID: 7, Severity: "LOG", Message: "checkpoint starting: time"}},
		{"%-10L|%h ", "[local]   |[local] LOG:  padded", pgmo.LogEntry{RemoteHost: "[local]", Severity: "LOG", Message: "padded"}},
		{"[%p] %L ", "[7]  LOG:  before 18", pgmo.LogEntry{PID: 7, Severity: "LOG", Message: "before 18"}},
		{"", "PANIC:  no prefix at all", pgmo.LogEntry{Severity: "PANIC", Message: "no prefix at all"}},
		{"%m ", "sh: 1: archive_command: not found", pgmo.LogEntry{Message: "sh: 1: archive_command: not found"}},
	} {
		p, err := pgmo.NewLogParser(pgmo.LogParserOptions{LinePrefix: c.prefix})
		if err != nil {
			t.Fatal(err)
		}
		got := append(p.Feed([]byte(c.line+"\n")), p.Flush()...)
		if len(got) != 1 {
			t.Errorf("%q: %d entries", c.prefix, len(got))
			continue
		}
		c.want.Raw = c.line
		if !reflect.DeepEqual(*got[0], c.want) {
			t.Errorf("%q:\n got %+v\nwant %+v", c.prefix, *got[0], c.want)
		}
	}

	p := parser(t, pgmo.LogStderr, nil)
	got := append(p.Feed([]byte("2026-11-29 10:00:00.000 UTC [7] a@b ERROR:  syntax error at or near \"+\"\n"+
		"2026-11-29 10:00:00.000 UTC [7] a@b QUERY:  SELECT 1 +\n"+
		"2026-11-29 10:00:00.000 UTC [8] a@b DETAIL:  another process's\n"+
		"stray output\n")), p.Flush()...)
	if len(got) != 3 || got[0].InternalQuery != "SELECT 1 +" || got[1].Severity != "DETAIL" || got[1].PID != 8 ||
		got[2].Message != "stray output" || got[2].Severity != "" {
		t.Errorf("entries: %+v", got)
	}
}

func TestParseLinePrefixUTF8Literals(t *testing.T) {
	stamp := "2026-11-29 10:00:00.000 UTC"
	for _, c := range []struct {
		name, prefix, line string
		want               pgmo.LogEntry
	}{
		{"zuerich timestamp and pid", "Zürich %m [%p] ", "Zürich " + stamp + " [41] ERROR:  Zürich message",
			pgmo.LogEntry{Time: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), PID: 41, Severity: "ERROR", Message: "Zürich message"}},
		{"citta timestamp and pid", "Città %m [%p] ", "Città " + stamp + " [42] LOG:  città message",
			pgmo.LogEntry{Time: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), PID: 42, Severity: "LOG", Message: "città message"}},
		{"tokyo timestamp and pid", "東京 %m [%p] ", "東京 " + stamp + " [43] WARNING:  東京 message",
			pgmo.LogEntry{Time: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), PID: 43, Severity: "WARNING", Message: "東京 message"}},
		{"munich user and database", "München %u@%d ", "München alice@app ERROR:  user and database",
			pgmo.LogEntry{User: "alice", Database: "app", Severity: "ERROR", Message: "user and database"}},
		{"unicode adjacent to placeholders", "東京%u@%d ", "東京alice@app LOG:  adjacent",
			pgmo.LogEntry{User: "alice", Database: "app", Severity: "LOG", Message: "adjacent"}},
		{"unicode metacharacters percent and placeholders", "Città.[%u]+(%d) %% %m [%p] ", "Città.[alice]+(app) % " + stamp + " [47] ERROR:  literal metacharacters",
			pgmo.LogEntry{User: "alice", Database: "app", Time: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC), PID: 47, Severity: "ERROR", Message: "literal metacharacters"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := pgmo.NewLogParser(pgmo.LogParserOptions{LinePrefix: c.prefix})
			if err != nil {
				t.Fatal(err)
			}
			got := append(p.Feed([]byte(c.line+"\n")), p.Flush()...)
			if len(got) != 1 {
				t.Fatalf("%q: got %d entries, want one", c.prefix, len(got))
			}
			c.want.Raw = c.line
			if !reflect.DeepEqual(*got[0], c.want) {
				t.Errorf("%q:\n got %+v\nwant %+v", c.prefix, *got[0], c.want)
			}
		})
	}
}

// A time's zone abbreviation is resolved through log_timezone's zone — the
// repeated hour when DST ends included — or numerically, and without a zone
// is taken as UTC.
func TestParseLogTimes(t *testing.T) {
	loc := berlin(t)
	for _, c := range []struct {
		text string
		loc  *time.Location
		want time.Time
	}{
		{"2026-07-01 12:00:00.000 CEST", loc, time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)},
		{"2026-10-25 02:30:00.000 CEST", loc, time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC)},
		{"2026-10-25 02:30:00.000 CET", loc, time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC)},
		{"2026-11-29 12:00:00.000 +04", nil, time.Date(2026, 11, 29, 8, 0, 0, 0, time.UTC)},
		{"2026-11-29 12:00:00.000 -0330", loc, time.Date(2026, 11, 29, 15, 30, 0, 0, time.UTC)},
		{"2026-11-29 12:00:00 GMT", loc, time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)},
		{"2026-11-29 12:00:00 CET", nil, time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)},
		{"yesterday noon", loc, time.Time{}},
	} {
		p, _ := pgmo.NewLogParser(pgmo.LogParserOptions{Format: pgmo.LogJSON, Location: c.loc})
		got := append(p.Feed([]byte(`{"timestamp":"`+c.text+`","error_severity":"LOG"}`+"\n")), p.Flush()...)
		if len(got) != 1 || !got[0].Time.Equal(c.want) {
			t.Errorf("%q: %v, want %v", c.text, got[0].Time, c.want)
		}
	}
}

// Text that is no record of the format is kept whole as an entry's message.
func TestParseServerLogMalformed(t *testing.T) {
	for _, f := range []pgmo.LogFormat{pgmo.LogCSV, pgmo.LogJSON} {
		p := parser(t, f, nil)
		got := append(p.Feed([]byte("not \"a record\" x\n")), p.Flush()...)
		if len(got) != 1 || got[0].Message == "" || got[0].Raw == "" {
			t.Errorf("%v: %+v", f, got)
		}
	}
	if _, err := pgmo.NewLogParser(pgmo.LogParserOptions{Format: 9}); !errors.Is(err, pgmo.ErrInvalidRequest) {
		t.Errorf("unknown format: %v", err)
	}
}

func TestStderrSQLStateIsNeverInferredFromMessage(t *testing.T) {
	parse := func(prefix, line string) *pgmo.LogEntry {
		t.Helper()
		p, err := pgmo.NewLogParser(pgmo.LogParserOptions{Format: pgmo.LogStderr, LinePrefix: prefix})
		if err != nil {
			t.Fatal(err)
		}
		entries := append(p.Feed([]byte(line+"\n")), p.Flush()...)
		if len(entries) != 1 {
			t.Fatalf("entries = %d", len(entries))
		}
		return entries[0]
	}
	ordinary := parse("", "ERROR:  ABCDE: Invalid customer")
	if ordinary.SQLState != "" || ordinary.Message != "ABCDE: Invalid customer" {
		t.Fatalf("ordinary: %+v", ordinary)
	}
	for _, msg := range []string{"42P01: relation missing", "ABCDE: customer text", "ABCDE: Invalid customer"} {
		got := parse("", "ERROR:  "+msg)
		if got.SQLState != "" || got.Message != msg {
			t.Errorf("message %q: %+v", msg, got)
		}
	}
	withPrefix := parse("%e ", "42P01 ERROR:  42P01: division by zero")
	if withPrefix.SQLState != "42P01" || withPrefix.Message != "42P01: division by zero" {
		t.Errorf("prefix authority: %+v", withPrefix)
	}
	conflict := parse("%e ", "42P01 ERROR:  22012: division by zero")
	if conflict.SQLState != "42P01" || conflict.Message != "22012: division by zero" {
		t.Errorf("conflict: %+v", conflict)
	}
}

func TestCSVResyncPreservesCRLFOffsets(t *testing.T) {
	first := csvLogRecord(t, "2026-01-02 03:04:05.006 UTC", "", "", "", "", "", "", "", "", "", "", "", "", "première 東京")
	second := csvLogRecord(t, "2026-01-02 03:04:06.007 UTC", "", "", "", "", "", "", "", "", "", "", "", "", "line one\nline two – Zürich")
	third := csvLogRecord(t, "2026-01-02 03:04:07.008 UTC", "", "", "", "", "", "", "", "", "", "", "", "", "last")
	makeInput := func(prefix string, endings ...string) []byte {
		var b bytes.Buffer
		b.WriteString(prefix)
		for i, row := range [][]byte{first, second, third} {
			b.Write(row)
			b.WriteString(endings[i])
		}
		return b.Bytes()
	}

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{name: "LF", data: makeInput("broken preface\n", "\n", "\n", "\n")},
		{name: "CRLF", data: makeInput("broken preface\r\n", "\r\n", "\r\n", "\r\n")},
		{name: "mixed", data: makeInput("broken preface\r\n", "\r\n", "\n", "\r\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := bytes.IndexByte(tc.data, '\n') + 1
			want := parseAll(t, pgmo.LogCSV, nil, tc.data[prefix:])
			for _, e := range want {
				e.Offset += int64(prefix)
			}

			p := parser(t, pgmo.LogCSV, nil)
			p.Reset(1)
			var got []*pgmo.LogEntry
			for i := 1; i < len(tc.data); i++ { // includes chunks ending between CR and LF
				got = append(got, p.Feed(tc.data[i:i+1])...)
			}
			got = append(got, p.Flush()...)
			if p.Next() != int64(len(tc.data)) {
				t.Errorf("Next = %d, want input length %d", p.Next(), len(tc.data))
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("resynchronized entries differ:\ngot  %#v\nwant %#v", got, want)
			}
			if len(got) != 3 || got[1].Message != "line one\nline two – Zürich" {
				t.Fatalf("entries or quoted multiline UTF-8 message lost: %#v", got)
			}

			// Reset one byte before a reported offset to include the preceding
			// record's newline, then resume at the reported record boundary.
			resume := parser(t, pgmo.LogCSV, nil)
			resume.Reset(got[1].Offset - 1)
			resumed := append(resume.Feed(tc.data[got[1].Offset-1:]), resume.Flush()...)
			if !reflect.DeepEqual(resumed, got[1:]) {
				t.Errorf("resume at offset %d got %#v, want %#v", got[1].Offset, resumed, got[1:])
			}
		})
	}

	// Exercise a second resync after an incomplete/corrupted row: Reset
	// starts in that row, skips through its physical line, and finds the
	// next timestamp without moving its byte offset.
	bad := []byte("2026-01-02 03:04:04.005 UTC,\"unfinished\r\n")
	data := append(append(append([]byte("junk\r\n"), first...), '\r', '\n'), append(bad, append(second, '\r', '\n')...)...)
	p := parser(t, pgmo.LogCSV, nil)
	badOffset := int64(len("junk\r\n")) + int64(len(first)) + 2
	for _, offset := range []int64{1, badOffset + 7} {
		p.Reset(offset)
		got := append(p.Feed(data[offset:]), p.Flush()...)
		wantOffset := int64(len("junk\r\n"))
		wantCount := 3
		if offset > badOffset {
			wantOffset += int64(len(first)) + 2 + int64(len(bad))
			wantCount = 1
		}
		if len(got) != wantCount || got[0].Offset != wantOffset {
			t.Errorf("resync from %d: entries %#v; want count %d, first offset %d", offset, got, wantCount, wantOffset)
		}
	}
}

func csvLogRecord(t *testing.T, timestamp string, rest ...string) []byte {
	t.Helper()
	fields := append([]string{timestamp}, rest...)
	for len(fields) < 26 {
		fields = append(fields, "")
	}
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	if err := w.Write(fields); err != nil {
		t.Fatal(err)
	}
	w.Flush()
	if err := w.Error(); err != nil {
		t.Fatal(err)
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

func TestCSVResyncPostgreSQLSamplesCRLF(t *testing.T) {
	for _, version := range []int{15, 18} {
		t.Run(fmt.Sprintf("pg%d", version), func(t *testing.T) {
			// These fixtures were generated by PostgreSQL. CRLF is introduced
			// synthetically here; PostgreSQL-native CRLF output is not claimed.
			data := bytes.ReplaceAll(sample(t, version, pgmo.LogCSV), []byte("\n"), []byte("\r\n"))
			prefix := []byte("damaged first record\r\n")
			input := append(append([]byte(nil), prefix...), data...)
			want := parseAll(t, pgmo.LogCSV, nil, data)
			for _, e := range want {
				e.Offset += int64(len(prefix))
			}

			p := parser(t, pgmo.LogCSV, nil)
			p.Reset(1)
			var got []*pgmo.LogEntry
			for i := 1; i < len(input); i++ {
				got = append(got, p.Feed(input[i:i+1])...)
			}
			got = append(got, p.Flush()...)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("resync produced %d entries; want %d; first offsets got/want %d/%d", len(got), len(want), got[0].Offset, want[0].Offset)
			}
			if p.Next() != int64(len(input)) {
				t.Errorf("Next = %d, want %d", p.Next(), len(input))
			}
		})
	}
}
