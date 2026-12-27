package pgmo

// server_log_parse.go parses the server log's three file formats into
// LogEntry values: stderr (lines led by log_line_prefix), csvlog and
// jsonlog. It reads bytes, not the server: the bytes come from
// LogFile.Read, in chunks that may end anywhere, so LogParser keeps what
// it has not finished and joins it with the next chunk. P6.4.
//
// The collector writes each entry whole (the server sends it in one piece
// over its pipe), so an entry never interleaves with another; what a parser
// cannot know is whether more continuation lines of a stderr entry follow,
// which it learns from the next entry's first line or a Flush.

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// LogEntry is one message in the server log. Which fields are set depends on
// the format: csvlog and jsonlog carry every field the server had; the
// stderr format carries Time, PID, … only as far as log_line_prefix
// writes them, and Severity, SQLState (with %e, or log_error_verbosity =
// verbose), Message and the
// continuation lines (Detail, Hint, Context, Statement, InternalQuery,
// Location) always. A field the entry did not have is zero.
type LogEntry struct {
	// Offset is the file offset of the entry's first byte.
	Offset int64

	// Time is when it was logged. Severity is the level as written —
	// "LOG", "ERROR", "DEBUG1" …, in lc_messages's language; SQLState the
	// error code when the format carries it. Stderr parsing fills SQLState only
	// from log_line_prefix's %e field; it does not infer a code from message text.
	// CSV and JSON retain their explicit SQLSTATE fields.
	Time     time.Time
	Severity string
	SQLState string

	// Message is the primary message; Detail, Hint and Context the
	// secondary ones; Statement the client's statement that caused it and
	// StatementPosition the 1-based character in it the error points at;
	// InternalQuery and InternalQueryPosition the same for a query run
	// internally (inside a function); Location the source function, file
	// and line (log_error_verbosity = verbose).
	Message, Detail, Hint, Context           string
	Statement, InternalQuery, Location       string
	StatementPosition, InternalQueryPosition int

	// PID is the process that logged it, LeaderPID its parallel group's
	// leader for a parallel worker; BackendType the kind of process
	// ("client backend", "checkpointer" …).
	PID, LeaderPID int
	BackendType    string

	// User, Database and Application are the session's role, database and
	// application_name. RemoteHost and RemotePort are the client's
	// ("[local]" and 0 for a Unix socket).
	User, Database, Application string
	RemoteHost                  string
	RemotePort                  int

	// SessionID identifies the session (as %c, "<start>.<pid>" in hex),
	// SessionLine is the entry's number within it, from 1, and SessionStart
	// when the session began. CommandTag is the statement's kind ("SELECT"
	// …); VirtualXID and TransactionID the transaction's ids (0 for none);
	// QueryID the statement's query id (compute_query_id).
	SessionID     string
	SessionLine   int64
	SessionStart  time.Time
	CommandTag    string
	VirtualXID    string
	TransactionID int64
	QueryID       int64

	// Raw is the entry as the file holds it: its lines, its CSV record or
	// its JSON object, without the final newline.
	Raw string
}

// LogParserOptions configure a LogParser. ServerLog.Parser fills them from
// the server's settings.
type LogParserOptions struct {
	// Format is the file's format.
	Format LogFormat

	// LinePrefix is log_line_prefix as it was when the file was written,
	// for the stderr format: it tells where each line's prefix ends and
	// what it says.
	LinePrefix string

	// Location is log_timezone's zone, which resolves the abbreviation the
	// times are written with ("CET" or "CEST"). Nil, a time is resolved by
	// a numeric abbreviation ("+04", "-0330") or UTC/GMT; any other is
	// taken as UTC.
	Location *time.Location
}

// LogParser turns a log file's bytes into entries. Feed it consecutive
// chunks (LogFile.Read); it returns the entries each completes, and Flush
// returns what is still held at the end. It is not safe for concurrent use.
type LogParser struct {
	opts   LogParserOptions
	prefix *linePrefix

	pending    []byte // bytes after the last complete line or record
	pendingOff int64  // the file offset of pending[0]
	skipLine   bool   // drop the line Reset started in
	resync     bool   // then drop input until an entry's first line
	held       *LogEntry
	heldField  *string
}

// NewLogParser returns a parser starting at the beginning of a file. An
// unknown format is refused with ErrInvalidRequest. In stderr logs, SQLState
// is taken only from %e in LinePrefix. A VERBOSE SQLSTATE prefix in message
// text is kept intact because log verbosity may vary between entries and
// cannot be established from the bytes reliably. CSV and JSON SQLSTATE fields
// remain authoritative.
func NewLogParser(opts LogParserOptions) (*LogParser, error) {
	if !opts.Format.valid() {
		return nil, invalidf("pgmo: parse the server log: unrecognized format %d", opts.Format)
	}
	p := &LogParser{opts: opts}
	if opts.Format == LogStderr {
		p.prefix = compileLinePrefix(opts.LinePrefix)
	}
	return p, nil
}

// Next is the file offset of the next byte Feed expects.
func (p *LogParser) Next() int64 { return p.pendingOff + int64(len(p.pending)) }

// Reset drops what the parser holds and starts it again at offset. Past
// the start of the file, offset may fall inside a line or an entry, so the
// line it falls in (up to the first newline from offset) is skipped, and
// then whatever continues an entry begun before it: the first entry
// returned is the first that begins after that newline.
func (p *LogParser) Reset(offset int64) {
	p.pending, p.pendingOff, p.held, p.heldField = nil, offset, nil, nil
	p.skipLine, p.resync = offset > 0, offset > 0
}

// Feed parses data, the bytes at Next, and returns the entries it
// completes, in file order. An entry is complete when its last line or
// record ends; for the stderr format, when the next entry begins, since
// continuation lines may follow.
func (p *LogParser) Feed(data []byte) []*LogEntry {
	p.pending = append(p.pending, data...)
	var out []*LogEntry
	for {
		n := p.recordEnd()
		if n < 0 {
			return out
		}
		rec := p.pending[:n]
		off := p.pendingOff
		p.pending, p.pendingOff = p.pending[n:], off+int64(n)
		if len(p.pending) == 0 {
			p.pending = nil // let the buffer go
		}
		if p.skipLine {
			p.skipLine = false
			continue
		}
		line := bytes.TrimRight(rec, "\r\n")
		out = p.record(out, line, rec[len(line):], off)
	}
}

// Flush returns the entry held for continuation lines and, if the file
// ends without a newline, the incomplete last line as an entry of its own.
// The parser then continues at Next as though at an entry's start.
func (p *LogParser) Flush() []*LogEntry {
	var out []*LogEntry
	if len(p.pending) > 0 && !p.resync {
		off := p.pendingOff
		rec := p.pending
		p.pending, p.pendingOff = nil, off+int64(len(rec))
		line := bytes.TrimRight(rec, "\r\n")
		out = p.record(out, line, nil, off)
	}
	if p.held != nil {
		out = append(out, p.held)
		p.held, p.heldField = nil, nil
	}
	return out
}

// recordEnd is the length of the first complete line (stderr, jsonlog) or
// CSV record in pending, its newline included, or -1. A CSV record ends at
// a newline outside double quotes; a doubled quote toggles twice.
func (p *LogParser) recordEnd() int {
	if p.opts.Format != LogCSV || p.skipLine || p.resync {
		if i := bytes.IndexByte(p.pending, '\n'); i >= 0 {
			return i + 1
		}
		return -1
	}
	quoted := false
	for i, c := range p.pending {
		switch {
		case c == '"':
			quoted = !quoted
		case c == '\n' && !quoted:
			return i + 1
		}
	}
	return -1
}

// record parses one line or record at file offset off, appending what it
// completes to out.
func (p *LogParser) record(out []*LogEntry, rec, ending []byte, off int64) []*LogEntry {
	switch p.opts.Format {
	case LogCSV:
		if p.resync {
			// Started mid-file, maybe inside a quoted field: a record
			// begins only on a line that begins with csvlog's timestamp.
			if !csvRecordStart.Match(rec) {
				return out
			}
			p.resync = false
			// rec is one line; the record may span more. Put it back and
			// split again, now outside quotes.
			p.pending = append(append(append([]byte(nil), rec...), ending...), p.pending...)
			p.pendingOff = off
			return out
		}
		if e := p.csvEntry(rec, off); e != nil {
			out = append(out, e)
		}
	case LogJSON:
		p.resync = false // an object is one line
		if len(bytes.TrimSpace(rec)) > 0 {
			out = append(out, p.jsonEntry(rec, off))
		}
	default:
		out = p.stderrLine(out, string(rec), off)
	}
	return out
}

// csvRecordStart matches the start of a csvlog record: log_time, unquoted.
var csvRecordStart = regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3} [^,]*,`)

// csvColumns are csvlog's fields in order, the same on 15–18. A record
// with more (a later release's) has them ignored; with fewer, the missing
// stay zero.
var csvColumns = [...]string{
	"log_time", "user_name", "database_name", "process_id", "connection_from",
	"session_id", "session_line_num", "command_tag", "session_start_time",
	"virtual_transaction_id", "transaction_id", "error_severity", "sql_state_code",
	"message", "detail", "hint", "internal_query", "internal_query_pos", "context",
	"query", "query_pos", "location", "application_name", "backend_type",
	"leader_pid", "query_id",
}

func (p *LogParser) csvEntry(rec []byte, off int64) *LogEntry {
	r := csv.NewReader(bytes.NewReader(rec))
	r.FieldsPerRecord = -1
	fields, err := r.Read()
	e := &LogEntry{Offset: off, Raw: string(rec)}
	if err != nil {
		e.Message = string(rec) // not a record csvlog wrote; keep it whole
		return e
	}
	for i, v := range fields {
		if i >= len(csvColumns) || v == "" {
			continue
		}
		switch csvColumns[i] {
		case "log_time":
			e.Time = parseLogTime(v, p.opts.Location)
		case "user_name":
			e.User = v
		case "database_name":
			e.Database = v
		case "process_id":
			e.PID = atoiLog(v)
		case "connection_from":
			e.RemoteHost, e.RemotePort = splitHostPort(v, ':')
		case "session_id":
			e.SessionID = v
		case "session_line_num":
			e.SessionLine = atoi64Log(v)
		case "command_tag":
			e.CommandTag = v
		case "session_start_time":
			e.SessionStart = parseLogTime(v, p.opts.Location)
		case "virtual_transaction_id":
			e.VirtualXID = v
		case "transaction_id":
			e.TransactionID = atoi64Log(v)
		case "error_severity":
			e.Severity = v
		case "sql_state_code":
			e.SQLState = v
		case "message":
			e.Message = v
		case "detail":
			e.Detail = v
		case "hint":
			e.Hint = v
		case "internal_query":
			e.InternalQuery = v
		case "internal_query_pos":
			e.InternalQueryPosition = atoiLog(v)
		case "context":
			e.Context = v
		case "query":
			e.Statement = v
		case "query_pos":
			e.StatementPosition = atoiLog(v)
		case "location":
			e.Location = v
		case "application_name":
			e.Application = v
		case "backend_type":
			e.BackendType = v
		case "leader_pid":
			e.LeaderPID = atoiLog(v)
		case "query_id":
			e.QueryID = atoi64Log(v)
		}
	}
	return e
}

// jsonEntry parses one jsonlog object. jsonlog leaves out a field the entry
// lacks and writes numbers as numbers, except where noted by the server
// as strings; both are accepted.
func (p *LogParser) jsonEntry(rec []byte, off int64) *LogEntry {
	e := &LogEntry{Offset: off, Raw: string(rec)}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(rec, &m); err != nil {
		e.Message = string(rec)
		return e
	}
	str := func(k string) string {
		var s string
		if v, ok := m[k]; ok && json.Unmarshal(v, &s) != nil {
			s = string(v) // a number
		}
		return s
	}
	e.Time = parseLogTime(str("timestamp"), p.opts.Location)
	e.User, e.Database = str("user"), str("dbname")
	e.PID, e.LeaderPID = atoiLog(str("pid")), atoiLog(str("leader_pid"))
	e.RemoteHost, e.RemotePort = str("remote_host"), atoiLog(str("remote_port"))
	e.SessionID, e.SessionLine = str("session_id"), atoi64Log(str("line_num"))
	e.CommandTag = str("ps")
	e.SessionStart = parseLogTime(str("session_start"), p.opts.Location)
	e.VirtualXID, e.TransactionID = str("vxid"), atoi64Log(str("txid"))
	e.Severity, e.SQLState = str("error_severity"), str("state_code")
	if e.SQLState == "" && e.Severity != "" {
		e.SQLState = "00000" // left out for successful completion, which csvlog writes
	}
	e.Message, e.Detail, e.Hint = str("message"), str("detail"), str("hint")
	e.InternalQuery, e.InternalQueryPosition = str("internal_query"), atoiLog(str("internal_position"))
	e.Context = str("context")
	e.Statement, e.StatementPosition = str("statement"), atoiLog(str("cursor_position"))
	if fn := str("func_name"); fn != "" {
		e.Location = fn
		if file := str("file_name"); file != "" {
			e.Location += ", " + file + ":" + str("file_line_num")
		}
	}
	e.Application, e.BackendType = str("application_name"), str("backend_type")
	e.QueryID = atoi64Log(str("query_id"))
	return e
}

// stderrLabels are the continuation lines' labels, which follow an entry's
// first line with the same prefix, and the field each fills. Their English
// names only: under another lc_messages a continuation line reads as an
// entry of its own.
var stderrLabels = map[string]func(*LogEntry) *string{
	"DETAIL":    func(e *LogEntry) *string { return &e.Detail },
	"HINT":      func(e *LogEntry) *string { return &e.Hint },
	"CONTEXT":   func(e *LogEntry) *string { return &e.Context },
	"STATEMENT": func(e *LogEntry) *string { return &e.Statement },
	"QUERY":     func(e *LogEntry) *string { return &e.InternalQuery },
	"LOCATION":  func(e *LogEntry) *string { return &e.Location },
}

// stderrLine parses one line of the stderr format. A line beginning with a
// tab continues the field before it (the server indents a multi-line
// message, detail or statement so); one with the prefix and a label is an
// entry's first line or a continuation line; any other line is output the
// server did not format (a child process's), an entry of its own.
func (p *LogParser) stderrLine(out []*LogEntry, line string, off int64) []*LogEntry {
	if strings.HasPrefix(line, "\t") {
		if p.held != nil && p.heldField != nil {
			*p.heldField += "\n" + line[1:]
			p.held.Raw += "\n" + line
		}
		return out
	}
	e, label, text, ok := p.prefix.parse(line, p.opts.Location)
	if ok {
		if field, cont := stderrLabels[label]; cont && p.held != nil && (e.PID == 0 || e.PID == p.held.PID) {
			p.heldField = field(p.held)
			*p.heldField = text
			p.held.Raw += "\n" + line
			return out
		} else if cont && p.resync {
			return out // a continuation of an entry begun before the offset
		}
	} else if p.resync {
		return out
	}
	p.resync = false
	if p.held != nil {
		out = append(out, p.held)
	}
	if ok {
		e.Offset, e.Severity, e.Message, e.Raw = off, label, text, line
		p.held, p.heldField = e, &e.Message
	} else {
		p.held = &LogEntry{Offset: off, Message: line, Raw: line}
		p.heldField = &p.held.Message
	}
	return out
}

// linePrefix is log_line_prefix compiled into a pattern matching a line's
// prefix and label, with what each capture group fills.
type linePrefix struct {
	re     *regexp.Regexp
	fields []byte // the escape letter of each capture group but the last two
}

// prefixEscapes are the patterns of log_line_prefix's escapes. A value with
// no fixed form (a name) matches lazily, so the literal text after it, and
// finally the label, decide where it ends.
var prefixEscapes = map[byte]string{
	'a': `(.*?)`, 'u': `(.*?)`, 'd': `(.*?)`, 'b': `(.*?)`, 'i': `(.*?)`,
	'r': `(.*?)`, 'h': `(.*?)`,
	'L': `(.*?)`, // the local address (18+), which no field holds
	'p': `(\d*)`, 'P': `(\d*)`, 'l': `(\d*)`, 'x': `(\d*)`,
	'v': `([\d/-]*)`, 'Q': `(-?\d*)`, 'e': `([0-9A-Z]{5})`,
	'c': `([0-9a-f]*\.?[0-9a-f]*)`,
	'm': `(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d\.\d{3} \S+)`,
	't': `(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d \S+)`,
	's': `(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d \S+)`,
	'n': `(\d+\.\d{3})`,
}

// compileLinePrefix compiles prefix as the server expands it (elog.c's
// log_line_prefix): %X an escape, with an optional padding width (%-10u,
// %10u) the server fills with spaces; %q ends the prefix for a process
// with no session (what follows it is then left out); %% a percent sign;
// an unknown escape writes nothing. The label is uppercase letters and
// digits followed by a colon and two spaces.
func compileLinePrefix(prefix string) *linePrefix {
	var b strings.Builder
	lp := &linePrefix{}
	b.WriteString(`^`)
	optional := false
	for i := 0; i < len(prefix); i++ {
		if prefix[i] != '%' {
			start := i
			for i < len(prefix) && prefix[i] != '%' {
				i++
			}
			b.WriteString(regexp.QuoteMeta(prefix[start:i]))
			i--
			continue
		}
		if i+1 >= len(prefix) {
			b.WriteString(regexp.QuoteMeta(prefix[i:]))
			continue
		}
		i++
		padded := false
		if prefix[i] == '-' || prefix[i] >= '0' && prefix[i] <= '9' {
			for i < len(prefix) && (prefix[i] == '-' || prefix[i] >= '0' && prefix[i] <= '9') {
				i++
			}
			padded = true
			if i >= len(prefix) {
				break
			}
		}
		switch esc := prefix[i]; {
		case esc == '%':
			b.WriteString(`%`)
		case esc == 'q':
			if !optional {
				b.WriteString(`(?:`)
				optional = true
			}
		case prefixEscapes[esc] != "":
			if padded {
				b.WriteString(` *`)
			}
			b.WriteString(prefixEscapes[esc])
			if padded {
				b.WriteString(` *`)
			}
			lp.fields = append(lp.fields, esc)
		}
	}
	if optional {
		b.WriteString(`)?`)
	}
	b.WriteString(`(\p{Lu}[\p{Lu}\p{N}]*):  (.*)$`)
	lp.re = regexp.MustCompile(b.String()) // every piece is quoted or fixed
	return lp
}

// parse matches line, returning the prefix's fields in an entry, the label
// and the text after it.
func (lp *linePrefix) parse(line string, loc *time.Location) (e *LogEntry, label, text string, ok bool) {
	m := lp.re.FindStringSubmatch(line)
	if m == nil {
		return nil, "", "", false
	}
	e = &LogEntry{}
	for i, esc := range lp.fields {
		v := m[i+1]
		if v == "" {
			continue
		}
		switch esc {
		case 'a':
			e.Application = v
		case 'u':
			e.User = v
		case 'd':
			e.Database = v
		case 'b':
			e.BackendType = v
		case 'i':
			e.CommandTag = v
		case 'r':
			e.RemoteHost, e.RemotePort = splitHostPort(v, '(')
		case 'h':
			e.RemoteHost = v
		case 'p':
			e.PID = atoiLog(v)
		case 'P':
			e.LeaderPID = atoiLog(v)
		case 'l':
			e.SessionLine = atoi64Log(v)
		case 'x':
			e.TransactionID = atoi64Log(v)
		case 'v':
			e.VirtualXID = v
		case 'Q':
			e.QueryID = atoi64Log(v)
		case 'e':
			e.SQLState = v
		case 'c':
			e.SessionID = v
		case 'm', 't':
			e.Time = parseLogTime(v, loc)
		case 's':
			e.SessionStart = parseLogTime(v, loc)
		case 'n':
			if sec, err := strconv.ParseFloat(v, 64); err == nil {
				e.Time = time.UnixMilli(int64(sec*1000 + 0.5)).UTC()
			}
		}
	}
	return e, m[len(m)-2], m[len(m)-1], true
}

// splitHostPort splits "host:port" (csvlog's connection_from) or
// "host(port)" (%r) at the last sep. A host with no port ("[local]") is
// returned whole.
func splitHostPort(v string, sep byte) (string, int) {
	i := strings.LastIndexByte(v, sep)
	if i < 0 {
		return v, 0
	}
	port, err := strconv.Atoi(strings.TrimSuffix(v[i+1:], ")"))
	if err != nil {
		return v, 0
	}
	return v[:i], port
}

func atoiLog(s string) int     { n, _ := strconv.Atoi(s); return n }
func atoi64Log(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }

// parseLogTime parses the server's log time, "2006-01-02 15:04:05[.000]
// ZONE", ZONE an abbreviation of log_timezone. The abbreviation is
// resolved, in order: a numeric one ("+04", "-0330"); UTC and GMT; one loc
// uses within a day of the wall time (so the repeated hour when DST ends
// reads right); otherwise loc's own offset at that wall time, or UTC with
// no loc. Text that is not such a time is the zero time.
func parseLogTime(s string, loc *time.Location) time.Time {
	sp := strings.LastIndexByte(s, ' ')
	if sp < 0 {
		return time.Time{}
	}
	wall, abbr := s[:sp], s[sp+1:]
	layout := "2006-01-02 15:04:05"
	if strings.Contains(wall, ".") {
		layout = "2006-01-02 15:04:05.000"
	}
	w, err := time.Parse(layout, wall) // in UTC: the wall clock's digits
	if err != nil {
		return time.Time{}
	}
	if off, ok := numericZone(abbr); ok {
		return w.Add(-off).In(time.FixedZone(abbr, int(off/time.Second)))
	}
	if abbr == "UTC" || abbr == "GMT" || loc == nil {
		return w
	}
	t := time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), w.Second(), w.Nanosecond(), loc)
	for _, d := range []time.Duration{0, -3 * time.Hour, 3 * time.Hour, -24 * time.Hour, 24 * time.Hour} {
		if name, off := t.Add(d).Zone(); name == abbr {
			return w.Add(-time.Duration(off) * time.Second).In(loc)
		}
	}
	return t
}

// numericZone parses "+HH", "-HH", "+HHMM" or "+HH:MM".
func numericZone(z string) (time.Duration, bool) {
	if len(z) < 3 || z[0] != '+' && z[0] != '-' {
		return 0, false
	}
	digits := strings.ReplaceAll(z[1:], ":", "")
	if len(digits) != 2 && len(digits) != 4 {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}
	h, m := n, 0
	if len(digits) == 4 {
		h, m = n/100, n%100
	}
	off := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute
	if z[0] == '-' {
		off = -off
	}
	return off, true
}
