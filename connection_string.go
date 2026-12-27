package pgmo

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MaskedPassword is the password ConnectionString writes in place of a real
// one when asked to mask it. A caller reading the text back (an editable
// preview) takes it to mean "the password it stood for", not a password.
const MaskedPassword = "********"

// ParseConnectionString reads a libpq connection string — keyword/value
// ("host=db1 dbname=app") or URI ("postgres://alice@db1/app?sslmode=require"),
// as psql accepts — into ConnectionOptions, one field per parameter:
//
//   - each parameter a field controls goes to that field ("dbname" to
//     Database, "connect_timeout" to ConnectTimeout in whole seconds);
//   - a server runtime parameter ("search_path", "statement_timeout") goes
//     to Params;
//   - what no field holds — a connection keyword without a field
//     ("passfile", "channel_binding", "options"), or a host list whose
//     hosts have different ports — stays in ConnString, written as
//     keyword/value.
//
// Nothing is resolved: no service file, environment variable or password
// file is read, so the result is exactly what s says. It parses as pgx
// parses (libpq's rules: quoting and backslash escapes in keyword/value,
// percent-decoding and libpq's multi-host form in a URI, "ssl=true" as
// sslmode=require, the last of a repeated keyword winning), and the result
// is checked as Connect checks it. ConnectionString is the reverse.
//
// The error wraps ErrInvalidRequest and never quotes a password, nor text
// that may be a piece of one written without its quotes or percent-encoding:
// it says where such text stands instead. Only the name and value of a
// keyword a field controls are quoted.
func ParseConnectionString(s string) (ConnectionOptions, error) {
	kv, err := parseConnString(s)
	if err != nil {
		return ConnectionOptions{}, err
	}
	var o ConnectionOptions
	rest := map[string]string{}
	folded := map[string]bool{}
	if err := o.takePort(kv, rest); err != nil {
		return ConnectionOptions{}, err
	}
	for k, v := range kv {
		switch k {
		case "host":
			o.Host = v
		case "dbname":
			o.Database = v
		case "user":
			o.User = v
		case "password":
			o.Password = v
		case "service":
			o.Service = v
		case "sslmode":
			o.SSLMode = SSLMode(v)
		case "sslrootcert":
			o.SSLRootCert = v
		case "sslcert":
			o.SSLCert = v
		case "sslkey":
			o.SSLKey = v
		case "application_name":
			o.ApplicationName = v
		case "target_session_attrs":
			o.TargetSessionAttrs = TargetSessionAttrs(v)
		case "connect_timeout":
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 {
				return ConnectionOptions{}, invalidf("pgmo: connection string: connect_timeout %q is not a whole number of seconds", v)
			}
			o.ConnectTimeout = time.Duration(n) * time.Second
		default:
			if isSettingName(k) && !slices.Contains(connectionKeywords, strings.ToLower(k)) {
				// validate would name both spellings.
				if lk := strings.ToLower(k); folded[lk] {
					return ConnectionOptions{}, invalidf("pgmo: connection string: two keywords differ only in case")
				} else {
					folded[lk] = true
				}
				if o.Params == nil {
					o.Params = map[string]string{}
				}
				o.Params[k] = v
				continue
			}
			rest[k] = v
		}
	}
	if len(rest) > 0 {
		o.ConnString = renderKeywordValue(rest, false)
	}
	if err := o.validate(); err != nil {
		return ConnectionOptions{}, err
	}
	return o, nil
}

// takePort moves kv's port into o.Port. A list of ports (a URI's
// "postgres://a:5432,b:5432", or "port=5432,5432") is one value when every
// element is the same; an empty element is the default port, so ",5433"
// is two. Otherwise host and port both stay in rest, since one Port cannot
// pair a different port with each host.
func (o *ConnectionOptions) takePort(kv, rest map[string]string) error {
	v, ok := kv["port"]
	if !ok {
		return nil
	}
	delete(kv, "port")
	elems := strings.Split(v, ",")
	single := strings.TrimSpace(elems[0])
	for _, p := range elems[1:] {
		if strings.TrimSpace(p) != single {
			rest["port"] = v
			if h, ok := kv["host"]; ok {
				rest["host"] = h
				delete(kv, "host")
			}
			return nil
		}
	}
	if single == "" {
		return nil
	}
	n, err := strconv.Atoi(single)
	if err != nil || n < 1 || n > 65535 {
		return invalidf("pgmo: connection string: the port is not a number from 1 to 65535 (percent-encode a password in a URI)")
	}
	o.Port = n
	return nil
}

// ConnectionString writes o as one keyword/value connection string, the
// text psql takes: o.ConnString's parameters with every set field and
// Params entry over them, as Connect resolves them before reading the
// service file and the environment (which it does not read). Values are
// quoted only where libpq needs it. With maskPassword, a password — the
// field's, or one ConnString carries — is written as MaskedPassword.
//
// The keywords come in a fixed order — host, port, dbname, user, password,
// then the other field keywords, then the rest by name — so the same
// options always give the same text. ParseConnectionString reads it back.
//
// The error is Connect's for options it would refuse, wrapping
// ErrInvalidRequest.
func (o ConnectionOptions) ConnectionString(maskPassword bool) (string, error) {
	if err := o.validate(); err != nil {
		return "", err
	}
	kv, err := parseConnString(o.ConnString)
	if err != nil {
		return "", err
	}
	maps.Copy(kv, o.keywords())
	if o.Password != "" {
		kv["password"] = o.Password
	}
	return renderKeywordValue(kv, maskPassword), nil
}

// ConnStringKeywords is the keywords o.ConnString sets, sorted, "dbname"
// spelled as libpq spells it. One IsConnectionKeyword does not know may be a
// piece of a password written without its quotes: do not show it. The error
// wraps ErrInvalidRequest and quotes no password.
func (o ConnectionOptions) ConnStringKeywords() ([]string, error) {
	kv, err := parseConnString(o.ConnString)
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(kv)), nil
}

// IsConnectionKeyword reports whether k, in any case, is a connection
// string keyword that says how to connect: one a ConnectionOptions field
// controls, or one only ConnString holds ("passfile"). A server setting's
// name ("search_path") is not one.
func IsConnectionKeyword(k string) bool {
	k = strings.ToLower(k)
	return fieldKeywords[k] != "" || slices.Contains(connectionKeywords, k)
}

// keywordOrder is the order ConnectionString writes the field keywords in;
// any other keyword follows them, sorted.
var keywordOrder = []string{
	"host", "port", "dbname", "user", "password", "service", "sslmode",
	"sslrootcert", "sslcert", "sslkey", "application_name",
	"connect_timeout", "target_session_attrs",
}

// renderKeywordValue writes kv as keyword/value text in keywordOrder, then
// the rest sorted, each value quoted only if libpq needs it.
func renderKeywordValue(kv map[string]string, maskPassword bool) string {
	keys := slices.Sorted(maps.Keys(kv))
	slices.SortStableFunc(keys, func(a, b string) int {
		ia, ib := slices.Index(keywordOrder, a), slices.Index(keywordOrder, b)
		if ia < 0 {
			ia = len(keywordOrder)
		}
		if ib < 0 {
			ib = len(keywordOrder)
		}
		return ia - ib
	})
	var b strings.Builder
	for _, k := range keys {
		v := kv[k]
		if k == "password" && maskPassword && v != "" {
			v = MaskedPassword
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(quoteKeywordValueIfNeeded(v))
	}
	return b.String()
}

// quoteKeywordValueIfNeeded is v as a keyword/value value: bare when it is
// non-empty and holds no space, quote or backslash, else quoted as
// quoteKeywordValue quotes it.
func quoteKeywordValueIfNeeded(v string) string {
	if v != "" && !strings.ContainsAny(v, " \t\n\r\v\f'\\") {
		return v
	}
	return quoteKeywordValue(v)
}

// parseConnString parses a keyword/value or URI connection string into its
// keywords, "dbname" spelled as libpq spells it, without resolving anything.
// "" is no keywords. The error wraps ErrInvalidRequest.
func parseConnString(s string) (map[string]string, error) {
	var kv map[string]string
	var err error
	if isURI(s) {
		kv, err = parseURIConnString(s)
	} else {
		kv, err = parseKeywordValueConnString(s)
	}
	if err != nil {
		return nil, err
	}
	if v, ok := kv["database"]; ok {
		delete(kv, "database")
		kv["dbname"] = v
	}
	return kv, nil
}

// asciiSpaces is what separates keyword/value pairs, as libpq's isspace.
const asciiSpaces = " \t\n\r\v\f"

// parseKeywordValueConnString is pgx's parseKeywordValueSettings
// (pgconn/config.go, v5.13.0, MIT): libpq's keyword/value rules — a value is
// a run of non-space characters or a single-quoted string, a backslash
// takes the next character literally, an empty "user" is dropped.
func parseKeywordValueConnString(s string) (map[string]string, error) {
	kv := map[string]string{}
	if strings.IndexByte(s, 0) >= 0 {
		return nil, invalidf("pgmo: connection string: forbidden NUL byte in connection string")
	}
	s = strings.TrimLeft(s, asciiSpaces)
	for n := 1; len(s) > 0; n++ {
		eq := strings.IndexByte(s, '=')
		if eq < 0 {
			return nil, invalidf("pgmo: connection string: keyword %d has no \"=\" (a value holding a space needs single quotes)", n)
		}
		key := strings.Trim(s[:eq], asciiSpaces)
		if strings.ContainsAny(key, asciiSpaces) {
			return nil, invalidf("pgmo: connection string: keyword %d has no \"=\" (a value holding a space needs single quotes)", n)
		}
		s = strings.TrimLeft(s[eq+1:], asciiSpaces)
		var val string
		switch {
		case len(s) == 0:
		case s[0] != '\'':
			end := 0
			for ; end < len(s); end++ {
				if strings.IndexByte(asciiSpaces, s[end]) >= 0 {
					break
				}
				if s[end] == '\\' {
					end++
					if end == len(s) {
						break
					}
				}
			}
			val = unescapeKeywordValue(s[:end])
			s = strings.TrimLeft(s[end:], asciiSpaces)
		default:
			s = s[1:]
			end := 0
			for ; end < len(s); end++ {
				if s[end] == '\'' {
					break
				}
				if s[end] == '\\' {
					end++
					if end == len(s) {
						return nil, invalidf("pgmo: connection string: unterminated quoted string")
					}
				}
			}
			if end == len(s) {
				return nil, invalidf("pgmo: connection string: unterminated quoted string")
			}
			val = unescapeKeywordValue(s[:end])
			s = strings.TrimLeft(s[end+1:], asciiSpaces)
		}
		if key == "" {
			return nil, invalidf("pgmo: connection string: invalid keyword/value: an empty keyword")
		}
		if key == "user" && val == "" {
			continue
		}
		kv[key] = val
	}
	return kv, nil
}

// unescapeKeywordValue drops each backslash and keeps what follows it; one
// ending the text escapes the end and is dropped.
func unescapeKeywordValue(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			if i == len(s) {
				break
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// parseURIConnString is pgx's parseURLSettings (pgconn/parse_url.go,
// v5.13.0, MIT), itself libpq's conninfo_uri_parse_options: user and
// password before '@', a comma-separated list of host[:port] (IPv6 in
// brackets) whose hosts and ports become positionally aligned comma lists,
// the database as the path, and '&'-separated query parameters, the last of
// a repeated key winning and "ssl=true" read as sslmode=require.
func parseURIConnString(s string) (map[string]string, error) {
	kv := map[string]string{}
	if strings.IndexByte(s, 0) >= 0 {
		return nil, invalidf("pgmo: connection string: forbidden NUL byte in connection string")
	}
	p, ok := strings.CutPrefix(s, "postgresql://")
	if !ok {
		p, _ = strings.CutPrefix(s, "postgres://")
	}
	if i := strings.IndexAny(p, "@/"); i >= 0 && p[i] == '@' {
		user, password, hasPassword := strings.Cut(p[:i], ":")
		p = p[i+1:]
		if user != "" {
			v, err := uriDecode(user, "the user")
			if err != nil {
				return nil, err
			}
			kv["user"] = v
		}
		if hasPassword && password != "" {
			v, err := uriDecode(password, "the password")
			if err != nil {
				return nil, err
			}
			kv["password"] = v
		}
	}
	var hosts, ports strings.Builder
	for {
		if strings.HasPrefix(p, "[") {
			end := strings.IndexByte(p, ']')
			if end < 0 {
				return nil, invalidf(`pgmo: connection string: no "]" closing an IPv6 host address`)
			}
			if end == 1 {
				return nil, invalidf("pgmo: connection string: an empty IPv6 host address")
			}
			hosts.WriteString(p[1:end])
			p = p[end+1:]
			if p != "" && strings.IndexByte(":/?,", p[0]) < 0 {
				return nil, invalidf("pgmo: connection string: unexpected text after an IPv6 host address")
			}
		} else {
			i := strings.IndexAny(p, ":/?,")
			if i < 0 {
				i = len(p)
			}
			hosts.WriteString(p[:i])
			p = p[i:]
		}
		if strings.HasPrefix(p, ":") {
			p = p[1:]
			i := strings.IndexAny(p, "/?,")
			if i < 0 {
				i = len(p)
			}
			ports.WriteString(p[:i])
			p = p[i:]
		}
		if !strings.HasPrefix(p, ",") {
			break
		}
		p = p[1:]
		hosts.WriteByte(',')
		ports.WriteByte(',')
	}
	if hosts.Len() > 0 {
		v, err := uriDecode(hosts.String(), "the host")
		if err != nil {
			return nil, err
		}
		kv["host"] = v
	}
	if ports.Len() > 0 {
		v, err := uriDecode(ports.String(), "the port")
		if err != nil {
			return nil, err
		}
		kv["port"] = v
	}
	if strings.HasPrefix(p, "/") {
		db := p[1:]
		p = ""
		if i := strings.IndexByte(db, '?'); i >= 0 {
			db, p = db[:i], db[i:]
		}
		if db != "" {
			v, err := uriDecode(db, "the database")
			if err != nil {
				return nil, err
			}
			kv["database"] = v
		}
	}
	if strings.HasPrefix(p, "?") {
		if err := parseURIQuery(p[1:], kv); err != nil {
			return nil, err
		}
	}
	return kv, nil
}

// parseURIQuery reads a URI's query parameters into kv (libpq's
// conninfo_uri_parse_params): exactly one '=' per pair, both halves
// percent-decoded, the last occurrence winning; "ssl=true", when it comes
// after the last sslmode, is sslmode=require.
func parseURIQuery(q string, kv map[string]string) error {
	sslLast := false
	query := map[string]string{}
	for n := 1; q != ""; n++ {
		pair := q
		if i := strings.IndexByte(q, '&'); i >= 0 {
			pair, q = q[:i], q[i+1:]
		} else {
			q = ""
		}
		rawKey, rawValue, found := strings.Cut(pair, "=")
		if !found {
			return invalidf("pgmo: connection string: query parameter %d has no \"=\" (write a \"&\" inside a value as %%26)", n)
		}
		if strings.IndexByte(rawValue, '=') >= 0 {
			return invalidf("pgmo: connection string: query parameter %d has a second \"=\" (write one inside a value as %%3D)", n)
		}
		where := "query parameter " + strconv.Itoa(n)
		key, err := uriDecode(rawKey, where)
		if err != nil {
			return err
		}
		if key == "dbname" {
			key = "database"
		}
		v, err := uriDecode(rawValue, where)
		if err != nil {
			return err
		}
		switch key {
		case "ssl":
			sslLast = true
		case "sslmode":
			sslLast = false
		}
		query[key] = v
	}
	if query["ssl"] == "true" {
		delete(query, "ssl")
		if sslLast {
			query["sslmode"] = "require"
		}
	}
	maps.Copy(kv, query)
	return nil
}

// uriDecode percent-decodes one URI component as libpq does: '%' and two
// hex digits, %00 refused, leading and trailing spaces skipped, an interior
// space refused. An error names the component as where and never quotes it:
// any of them can hold a piece of a password that was not percent-encoded.
func uriDecode(raw, where string) (string, error) {
	fail := func(what string) (string, error) {
		return "", invalidf("pgmo: connection string: %s in %s", what, where)
	}
	var b strings.Builder
	i := 0
	for i < len(raw) && raw[i] == ' ' {
		i++
	}
	for i < len(raw) && raw[i] != ' ' {
		if raw[i] != '%' {
			b.WriteByte(raw[i])
			i++
			continue
		}
		if i+2 >= len(raw) || !isHex(raw[i+1]) || !isHex(raw[i+2]) {
			return fail("an invalid percent-encoded token")
		}
		c := unhex(raw[i+1])<<4 | unhex(raw[i+2])
		if c == 0 {
			return fail("a forbidden %00")
		}
		b.WriteByte(c)
		i += 3
	}
	for i < len(raw) && raw[i] == ' ' {
		i++
	}
	if i < len(raw) {
		return fail("a space (write it %20)")
	}
	return b.String(), nil
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c >= 'a':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}
