package pgmo

// server_log.go is the server's log as SQL can reach it: where it goes and
// how it is written (ServerLog), the files in its directory (LogFiles), a
// byte range of one (LogFile.Read) and starting a new one (RotateLogFile) —
// PostgreSQL's counterpart of gosmo's error log (EnumErrorLogs, ReadLog,
// CycleErrorLog). The entries are parsed by LogParser
// (server_log_parse.go). P6.4.
//
// Only the logging collector writes files SQL can list and read
// (logging_collector, set at server start): without it the log goes to the
// server's stderr — a terminal, a service manager, a file the packaging
// chose — that no SQL function reaches. pgmo reads the server's files only
// through the functions the server offers, never otherwise.
//
// The privileges are the server's: listing the directory (pg_ls_logdir)
// is for superusers and pg_monitor; naming the current files
// (pg_current_logfile) for superusers, and pg_monitor from 17; reading one
// (pg_read_binary_file) for superusers, or a role granted EXECUTE on it,
// which then also needs pg_read_server_files when log_directory is an
// absolute path outside the data directory. ServerLog reports which the
// role holds, so a caller can say why before it tries.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// LogFormat is one of the file formats the logging collector writes, the
// file-writing destinations of log_destination.
type LogFormat int

const (
	// LogStderr is the plain text format: each entry's lines begin with
	// log_line_prefix, which decides what else each line says.
	LogStderr LogFormat = iota
	// LogCSV is csvlog: one comma-separated record per entry, every field
	// present (a .csv file).
	LogCSV
	// LogJSON is jsonlog: one JSON object per line per entry (a .json file).
	LogJSON
)

// logFormatNames are the formats' log_destination and pg_current_logfile
// names.
var logFormatNames = [...]string{LogStderr: "stderr", LogCSV: "csvlog", LogJSON: "jsonlog"}

// String returns the format's name in log_destination: "stderr", "csvlog"
// or "jsonlog".
func (f LogFormat) String() string {
	if f >= 0 && int(f) < len(logFormatNames) {
		return logFormatNames[f]
	}
	return fmt.Sprintf("LogFormat(%d)", int(f))
}

func (f LogFormat) valid() bool { return f >= 0 && int(f) < len(logFormatNames) }

// LogFormatOf returns the format of a log file by its name, as the
// collector names them: log_filename for stderr, with its ".log" suffix
// replaced by ".csv" for csvlog and ".json" for jsonlog (or those appended,
// when log_filename has no ".log").
func LogFormatOf(name string) LogFormat {
	switch {
	case strings.HasSuffix(name, ".csv"):
		return LogCSV
	case strings.HasSuffix(name, ".json"):
		return LogJSON
	}
	return LogStderr
}

// ServerLog is how the server logs, read by Server.ServerLog: whether it
// writes files SQL can read (Collector, Available), in which formats, and
// what a parser needs to read them (LinePrefix, TimeZone; Parser).
type ServerLog struct {
	server *Server
	loaded bool

	// Collector reports the logging collector running (logging_collector,
	// set at server start): only then does the log go to files SQL can
	// read.
	Collector bool

	// Destination is log_destination as set: a comma-separated list of
	// "stderr", "csvlog", "jsonlog", "syslog", "eventlog". Formats are its
	// file formats, in LogFormat order; syslog and eventlog go elsewhere.
	Destination string
	Formats     []LogFormat

	// Directory is log_directory — relative to the data directory unless
	// absolute — and FileName log_filename, the strftime pattern a file is
	// named by. Both are empty when SettingsHidden: they are readable only
	// by superusers and pg_read_all_settings (pg_monitor holds it).
	Directory, FileName string
	SettingsHidden      bool

	// LinePrefix is log_line_prefix, which begins every line of the stderr
	// format; TimeZone is log_timezone, the zone its times are written in;
	// Messages is lc_messages, the language of severities and messages
	// (LogParser recognizes the English ones; "C" or empty is English).
	LinePrefix, TimeZone, Messages string

	// Current are the files the collector is writing now, by format, as
	// pg_current_logfile names them (Directory/name; LogFile.Path). Empty
	// for a format not written, or when !CanNameCurrent.
	Current map[LogFormat]string

	// CanList, CanNameCurrent, CanRead and CanRotate report the role
	// allowed to call pg_ls_logdir (LogFiles), pg_current_logfile,
	// pg_read_binary_file (LogFile.Read) and pg_rotate_logfile
	// (RotateLogFile). CanRead says nothing of where: a non-superuser also
	// needs pg_read_server_files for an absolute Directory.
	CanList, CanNameCurrent, CanRead, CanRotate bool
}

// Server returns the server the log was read from.
func (l *ServerLog) Server() *Server { return l.server }

// Available is nil when the server writes its log to files — the logging
// collector running — and otherwise ErrUnsupported naming what to change,
// or ErrHandleNotLoaded for a zero ServerLog. It does not judge the role's
// privileges, which the Can… fields report.
func (l *ServerLog) Available() error {
	const what = "pgmo: read the server log"
	switch {
	case !l.loaded:
		return fmt.Errorf("%s: %w", what, ErrHandleNotLoaded)
	case !l.Collector:
		return unsupportedf("%s: logging_collector is off, so the log goes to the server's stderr, which SQL cannot read (set logging_collector = on and restart the server)", what)
	}
	return nil
}

// Parser returns a parser for files of format f written under these
// settings: LinePrefix for the stderr format, and TimeZone, loaded with
// time.LoadLocation (nil, so times are resolved by their abbreviation
// alone, when this system has no zone database — import time/tzdata to
// embed one).
func (l *ServerLog) Parser(f LogFormat) (*LogParser, error) {
	loc, err := time.LoadLocation(l.TimeZone)
	if err != nil || l.TimeZone == "" {
		loc = nil
	}
	return NewLogParser(LogParserOptions{Format: f, LinePrefix: l.LinePrefix, Location: loc})
}

// serverLogQuery reads the settings and the privileges. A setting the role
// may not read has no pg_settings row, so the read never fails on
// privileges.
const serverLogQuery = `SELECT COALESCE(c.setting = 'on', false), COALESCE(d.setting, ''),
	COALESCE(dir.setting, ''), COALESCE(fn.setting, ''), dir.name IS NULL,
	COALESCE(p.setting, ''), COALESCE(tz.setting, ''), COALESCE(m.setting, ''),
	pg_catalog.has_function_privilege('pg_catalog.pg_ls_logdir()', 'EXECUTE'),
	pg_catalog.has_function_privilege('pg_catalog.pg_current_logfile(pg_catalog.text)', 'EXECUTE'),
	pg_catalog.has_function_privilege('pg_catalog.pg_read_binary_file(pg_catalog.text, bigint, bigint, boolean)', 'EXECUTE')
		AND pg_catalog.has_function_privilege('pg_catalog.pg_stat_file(pg_catalog.text, boolean)', 'EXECUTE'),
	pg_catalog.has_function_privilege('pg_catalog.pg_rotate_logfile()', 'EXECUTE')
FROM (SELECT 1) AS one
LEFT JOIN pg_catalog.pg_settings c ON c.name = 'logging_collector'
LEFT JOIN pg_catalog.pg_settings d ON d.name = 'log_destination'
LEFT JOIN pg_catalog.pg_settings dir ON dir.name = 'log_directory'
LEFT JOIN pg_catalog.pg_settings fn ON fn.name = 'log_filename'
LEFT JOIN pg_catalog.pg_settings p ON p.name = 'log_line_prefix'
LEFT JOIN pg_catalog.pg_settings tz ON tz.name = 'log_timezone'
LEFT JOIN pg_catalog.pg_settings m ON m.name = 'lc_messages'`

// currentLogFilesQuery names the current file of each format, in LogFormat
// order. It is sent only to a role allowed to call pg_current_logfile: the
// server checks EXECUTE when it prepares an expression, not when it
// evaluates it, so no CASE in one statement can leave the call out.
const currentLogFilesQuery = `SELECT ARRAY[COALESCE(pg_catalog.pg_current_logfile('stderr'), ''),
	COALESCE(pg_catalog.pg_current_logfile('csvlog'), ''),
	COALESCE(pg_catalog.pg_current_logfile('jsonlog'), '')]`

// ServerLog reads how the server logs and what the role may do with the
// log. A collector that is off is not an error here: it is what the result
// reports (Available). Any role may read it.
func (s *Server) ServerLog(ctx context.Context) (*ServerLog, error) {
	const what = "read the server log settings"
	l := &ServerLog{server: s, loaded: true}
	q := s.on(ctx)
	if err := queryRowScan(ctx, q, serverLogQuery, nil,
		&l.Collector, &l.Destination, &l.Directory, &l.FileName, &l.SettingsHidden,
		&l.LinePrefix, &l.TimeZone, &l.Messages,
		&l.CanList, &l.CanNameCurrent, &l.CanRead, &l.CanRotate); err != nil {
		return nil, wrapRead(what, err)
	}
	var current []string
	if l.CanNameCurrent {
		if err := queryRowScan(ctx, q, currentLogFilesQuery, nil, &current); err != nil {
			return nil, wrapRead(what, err)
		}
	}
	for _, d := range strings.Split(l.Destination, ",") {
		for f, name := range logFormatNames {
			if strings.TrimSpace(d) == name {
				l.Formats = append(l.Formats, LogFormat(f))
			}
		}
	}
	l.Current = map[LogFormat]string{}
	for f, path := range current {
		if path != "" && f < len(logFormatNames) {
			l.Current[LogFormat(f)] = path
		}
	}
	return l, nil
}

// LogFile is one file in the log directory, listed by Server.LogFiles.
type LogFile struct {
	server *Server

	// Name is the file's name; Path the name LogFile.Read passes the server
	// — log_directory/Name, the form pg_current_logfile returns — or empty
	// when the role may not read log_directory (ServerLog.SettingsHidden).
	Name, Path string

	// Size is its size in bytes and Modified its last write, when listed.
	Size     int64
	Modified time.Time

	// Format is what the name says it holds (LogFormatOf). Current reports
	// the file the collector is writing now in that format; false when the
	// role may not ask (ServerLog.CanNameCurrent).
	Format  LogFormat
	Current bool
}

// Server returns the server whose log the file is.
func (f *LogFile) Server() *Server { return f.server }

// LogFileRef returns a handle for the log file at path — as the server
// takes it: relative to the data directory unless absolute, as
// pg_current_logfile and ServerLog.Current name it — without reading
// anything: Name is path's last element, Format what that says, Size,
// Modified and Current zero. It is enough for Read. It is not
// interchangeable with a listed LogFile.
func (s *Server) LogFileRef(path string) *LogFile {
	name := path[strings.LastIndexAny(path, `/\`)+1:]
	return &LogFile{server: s, Name: name, Path: path, Format: LogFormatOf(name)}
}

// logFilesQuery lists the log directory, newest first, with current the
// expression telling a current file. A file is current when its path is one
// pg_current_logfile names (the collector writes it as log_directory/name);
// a role not allowed to ask is sent false instead (see
// currentLogFilesQuery).
func logFilesQuery(current bool) string {
	cur := "false"
	if current {
		cur = `COALESCE(d.setting || '/' || l.name IN (pg_catalog.pg_current_logfile('stderr'),
		pg_catalog.pg_current_logfile('csvlog'), pg_catalog.pg_current_logfile('jsonlog')), false)`
	}
	return `SELECT l.name, COALESCE(d.setting || '/' || l.name, ''), l.size, l.modification,
	` + cur + `
FROM pg_catalog.pg_ls_logdir() l
LEFT JOIN pg_catalog.pg_settings d ON d.name = 'log_directory'
ORDER BY l.modification DESC, l.name DESC`
}

// LogFiles lists the files in the log directory (pg_ls_logdir), the most
// recently written first: every regular file there, whichever process
// wrote it. A directory that does not exist — the collector never ran —
// lists nothing.
//
// It needs superuser or pg_monitor (IsPermissionDenied otherwise).
func (s *Server) LogFiles(ctx context.Context) ([]*LogFile, error) {
	const what = "list the server log files"
	q := s.on(ctx)
	var current bool
	if err := queryRowScan(ctx, q, `SELECT pg_catalog.has_function_privilege('pg_catalog.pg_current_logfile(pg_catalog.text)', 'EXECUTE')`,
		nil, &current); err != nil {
		return nil, wrapRead(what, err)
	}
	files, err := scanRows(ctx, q, "", func(scan func(...any) error) (*LogFile, error) {
		f := &LogFile{server: s}
		var mod pgtype.Timestamptz
		if err := scan(&f.Name, &f.Path, &f.Size, &mod, &f.Current); err != nil {
			return nil, err
		}
		f.Modified, f.Format = mod.Time, LogFormatOf(f.Name)
		return f, nil
	}, logFilesQuery(current))
	if hasSQLState(err, "58P01") { // undefined_file: no log directory
		return nil, nil
	}
	return files, wrapRead(what, err)
}

// richestLogFormats are the formats by how much an entry carries: csvlog
// and jsonlog every field the server had, stderr only what log_line_prefix
// writes.
var richestLogFormats = [...]LogFormat{LogCSV, LogJSON, LogStderr}

// IsCurrent reports f as the file the collector writes now in its format:
// as listed (LogFile.Current), or as pg_current_logfile names it (Current).
func (l *ServerLog) IsCurrent(f *LogFile) bool {
	if f == nil {
		return false
	}
	if f.Current {
		return true
	}
	cur := l.Current[f.Format]
	return cur != "" && (cur == f.Path || cur[strings.LastIndexAny(cur, `/\`)+1:] == f.Name)
}

// CurrentFiles returns a handle (LogFileRef, Current set) for each file the
// collector writes now, in LogFormat order: the files a role that may name
// them (CanNameCurrent) but not list the directory (CanList) can still read.
func (l *ServerLog) CurrentFiles() []*LogFile {
	var out []*LogFile
	for f := range logFormatNames {
		if p := l.Current[LogFormat(f)]; p != "" {
			lf := l.server.LogFileRef(p)
			lf.Current = true
			out = append(out, lf)
		}
	}
	return out
}

// PreferredFormat is the format to read when the caller names none: the
// richest (csvlog, jsonlog, then stderr) the collector writes now, else the
// richest any of files has, else stderr.
func (l *ServerLog) PreferredFormat(files []*LogFile) LogFormat {
	for _, f := range richestLogFormats {
		if l.Current[f] != "" {
			return f
		}
	}
	for _, f := range richestLogFormats {
		for _, lf := range files {
			if lf.Format == f {
				return f
			}
		}
	}
	return LogStderr
}

// CurrentFile is the file of format among files that the collector writes
// now, or the first of format when it names none (the format is no longer
// written, or the role may not ask) — the newest, files being in LogFiles'
// order; nil when files hold none of format.
func (l *ServerLog) CurrentFile(files []*LogFile, format LogFormat) *LogFile {
	var first *LogFile
	for _, f := range files {
		if f.Format != format {
			continue
		}
		if l.IsCurrent(f) {
			return f
		}
		if first == nil {
			first = f
		}
	}
	return first
}

// LogChunk is a byte range of a log file, read by LogFile.Read.
type LogChunk struct {
	// Offset is where Data begins in the file; FileSize the file's size
	// when it was read. Data may end mid-line, and mid-character: a
	// LogParser fed consecutive chunks joins them.
	Offset   int64
	Data     []byte
	FileSize int64
}

// End is the offset just past Data: where the next consecutive read
// begins.
func (c *LogChunk) End() int64 { return c.Offset + int64(len(c.Data)) }

// readLogQuery reads up to $3 bytes at offset $2 of file $1 — a negative
// offset counting back from the end, clamped to the start — with the
// file's size, in one statement so the two agree. A missing file reads as
// a NULL size.
const readLogQuery = `SELECT s.size, COALESCE(o.off, 0), COALESCE(pg_catalog.pg_read_binary_file($1, o.off, $3::bigint, true), '\x'::pg_catalog.bytea)
FROM pg_catalog.pg_stat_file($1, true) s,
	LATERAL (SELECT CASE WHEN $2::bigint < 0 THEN GREATEST(s.size + $2::bigint, 0) ELSE $2::bigint END AS off) o`

// Read reads up to length bytes of the file from offset
// (pg_read_binary_file): a negative offset counts back from the end, so
// Read(ctx, -n, n) is the last n bytes, a tail. Reading at or past the end
// returns no data. A file that has shrunk below an offset the caller held —
// truncated on rotation (log_truncate_on_rotation) — reads FileSize
// smaller than that offset. Bytes are returned as written; a log mixing
// encodings is the server's to write and the caller's to decode.
//
// A file that does not exist (removed since it was listed) is ErrNotFound;
// a length that is not positive, or a handle with no Path, is refused with
// ErrInvalidRequest before anything is sent. It needs superuser, or EXECUTE
// on pg_read_binary_file and pg_stat_file granted (and pg_read_server_files
// for a path outside the data directory) — IsPermissionDenied otherwise.
func (f *LogFile) Read(ctx context.Context, offset, length int64) (*LogChunk, error) {
	what := fmt.Sprintf("read log file %q", f.Path)
	switch {
	case f.Path == "":
		return nil, invalidf("pgmo: read log file %q: its path is not known (log_directory is hidden from the role; name it in LogFileRef)", f.Name)
	case length <= 0:
		return nil, invalidf("pgmo: %s: the length %d is not positive", what, length)
	}
	c := &LogChunk{}
	var size *int64
	if err := queryRowScan(ctx, f.server.on(ctx), readLogQuery, []any{f.Path, offset, length}, &size, &c.Offset, &c.Data); err != nil {
		return nil, wrapRead(what, err)
	}
	if size == nil {
		return nil, notFoundf("pgmo: %s: no such file", what)
	}
	c.FileSize = *size
	return c, nil
}

const rotateLogFileStmt = `SELECT pg_catalog.pg_rotate_logfile()`

// RotateLogFile tells the logging collector to close its files and start
// new ones (pg_rotate_logfile), as gosmo's CycleErrorLog. It reports false
// when there is no collector to tell (the server warns, and nothing
// changes). The new files appear once the collector gets to it, not
// necessarily when the call returns.
//
// Only a superuser may, unless EXECUTE on the function was granted
// (IsPermissionDenied otherwise). Under WithScript the statement is
// captured and it reports false.
func (s *Server) RotateLogFile(ctx context.Context) (bool, error) {
	return s.signalBackend(ctx, "rotate the server log file", rotateLogFileStmt)
}
