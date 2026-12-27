package pgmo

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestParseConnectionStringFields holds each form to the fields, Params and
// leftover ConnString it parses into.
func TestParseConnectionStringFields(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want ConnectionOptions
	}{
		{"", ConnectionOptions{}},
		{"host=db1 port=5433 dbname=app user=alice password=s3cret",
			ConnectionOptions{Host: "db1", Port: 5433, Database: "app", User: "alice", Password: "s3cret"}},
		{"host='db 1' user='o\\'brien' password=a\\ b",
			ConnectionOptions{Host: "db 1", User: "o'brien", Password: "a b"}},
		{"service=pg18 sslmode=verify-full sslrootcert=/etc/ca.pem application_name=x connect_timeout=7 target_session_attrs=read-write",
			ConnectionOptions{Service: "pg18", SSLMode: SSLModeVerifyFull, SSLRootCert: "/etc/ca.pem",
				ApplicationName: "x", ConnectTimeout: 7 * time.Second, TargetSessionAttrs: TargetSessionReadWrite}},
		{"host=db1 search_path=app,public statement_timeout=5s",
			ConnectionOptions{Host: "db1", Params: map[string]string{"search_path": "app,public", "statement_timeout": "5s"}}},
		{"host=db1 channel_binding=require passfile=/tmp/pass",
			ConnectionOptions{Host: "db1", ConnString: "channel_binding=require passfile=/tmp/pass"}},
		{"postgres://alice:p%40ss@db1:5433/app?sslmode=require&search_path=app",
			ConnectionOptions{Host: "db1", Port: 5433, Database: "app", User: "alice", Password: "p@ss",
				SSLMode: SSLModeRequire, Params: map[string]string{"search_path": "app"}}},
		{"postgresql://db1,db2/app", ConnectionOptions{Host: "db1,db2", Database: "app"}},
		{"postgresql://db1:5433,db2:5433/app", ConnectionOptions{Host: "db1,db2", Port: 5433, Database: "app"}},
		{"postgresql://db1:5432,db2:5433/app", ConnectionOptions{Database: "app", ConnString: "host=db1,db2 port=5432,5433"}},
		{"postgres://[::1]:5432/app?ssl=true", ConnectionOptions{Host: "::1", Port: 5432, Database: "app", SSLMode: SSLModeRequire}},
		{"postgres:///app?host=/var/run/postgresql", ConnectionOptions{Host: "/var/run/postgresql", Database: "app"}},
	} {
		got, err := ParseConnectionString(tc.in)
		if err != nil {
			t.Errorf("%q: %v", tc.in, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q:\n got %+v\nwant %+v", tc.in, got, tc.want)
		}
	}
}

// TestParseConnectionStringRefusals holds malformed text, and options
// Connect would refuse, to ErrInvalidRequest and to a message that says where
// the fault is. Each piece of a password in the text is spelled "s3cret…",
// so none may appear, however the text was split.
func TestParseConnectionStringRefusals(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"host", `keyword 1 has no "="`},
		{"host=db1 password='s3cret", "unterminated quoted string"},
		{"host=db1 password='s3cret\\", "unterminated quoted string"},
		{"ho st=db1", `keyword 1 has no "="`},
		{"=s3cret", "an empty keyword"},
		{"port=99999", "the port is not a number"},
		{"port=abc", "the port is not a number"},
		{"sslmode=sometimes", `SSLMode "sometimes"`},
		{"target_session_attrs=sometimes", `TargetSessionAttrs "sometimes"`},
		{"connect_timeout=soon", `connect_timeout "soon"`},
		{"sslcert=/a.crt", "SSLCert and SSLKey"},
		{"Host=db1", `"Host"`},
		{"host=db1\x00", "NUL"},
		{"postgres://db1\x00", "NUL"},
		{"postgres://db1/app?a=b=c", `query parameter 1 has a second "="`},

		// An unquoted password with a space.
		{"password=s3cretA s3cretB dbname=x", `keyword 2 has no "="`},
		{"password=s3cretA s3cretB", `keyword 2 has no "="`},
		{"host=db1 password=s3cretA s3cretB s3cretC user=x", `keyword 3 has no "="`},
		{"password=a s3cretA=b S3CRETa=c", "differ only in case"},

		// A password not percent-encoded in a URI's authority.
		{"postgres://alice:s3cret%zz@db1/app", "percent-encoded token in the password"},
		{"postgres://alice:s3cret%00@db1/app", "%00 in the password"},
		{"postgres://alice:s3cretA s3cretB@db1/app", "a space (write it %20) in the password"},
		{"postgres://s3cret%zz@db1/app", "in the user"},
		{"postgres://alice:s3cretA/s3cretB@db1/app", "the port is not a number"},
		{"postgres://alice:s3cretA%zz/s3cretB@db1/app", "in the port"},
		{"postgres://alice:1/s3cretB%zz@db1/app", "in the database"},
		{"postgres://alice:1?s3cretB/c@db1/app", `query parameter 1 has no "="`},
		{"postgres://alice:x@s3cret%zz@db1/app", "in the host"},
		{"postgres://alice:x@[s3cretA]s3cretB@db1/app", "after an IPv6 host address"},
		{"postgres://alice:x@[s3cret@db1/app", `no "]"`},

		// One not percent-encoded in a URI's query.
		{"postgres://db1/app?password=s3cretA&s3cretB", `query parameter 2 has no "="`},
		{"postgres://db1/app?password=s3cretA&s3cretB=s3cretC=s3cretD", `query parameter 2 has a second "="`},
		{"postgres://db1/app?password=s3cretA=s3cretB", `query parameter 1 has a second "="`},
		{"postgres://db1/app?password=s3cret%zz", "in query parameter 1"},
		{"postgres://db1/app?password=a&s3cret%zz=b", "in query parameter 2"},
		{"postgres://db1/app?password=a&b=s3cret%zz", "in query parameter 2"},
	} {
		_, err := ParseConnectionString(tc.in)
		if !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%q: err = %v, want ErrInvalidRequest", tc.in, err)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: err = %v, want it to say %q", tc.in, err, tc.want)
		}
		if strings.Contains(strings.ToLower(err.Error()), "s3cret") {
			t.Errorf("%q: the error quotes part of the password: %v", tc.in, err)
		}
	}
}

// TestConnStringKeywords: both forms give their keywords, never a piece of a
// quoted value, and only connection keywords are known ones.
func TestConnStringKeywords(t *testing.T) {
	for in, want := range map[string][]string{
		"":                                       nil,
		"sslpassword='a b=x c' passfile=/p b!=c": {"b!", "passfile", "sslpassword"},
		"postgres://u:p@h:1/db?passfile=/p":      {"dbname", "host", "passfile", "password", "port", "user"},
	} {
		got, err := ConnectionOptions{ConnString: in}.ConnStringKeywords()
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%q: %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := (ConnectionOptions{ConnString: "host"}).ConnStringKeywords(); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("malformed: %v", err)
	}
	for k, want := range map[string]bool{"host": true, "Passfile": true, "sslpassword": true, "search_path": false, "b!": false, "": false} {
		if got := IsConnectionKeyword(k); got != want {
			t.Errorf("IsConnectionKeyword(%q) = %v", k, got)
		}
	}
}

// TestConnectionStringWrites holds ConnectionString to its order, minimal
// quoting, masking, and the fields winning over ConnString.
func TestConnectionStringWrites(t *testing.T) {
	o := ConnectionOptions{
		Host: "db1", Port: 5433, Database: "my app", User: "alice", Password: "s3cret",
		SSLMode:    SSLModeRequire,
		Params:     map[string]string{"search_path": "app"},
		ConnString: "postgres://bob:old@other/olddb?channel_binding=require",
	}
	got, err := o.ConnectionString(true)
	if err != nil {
		t.Fatal(err)
	}
	want := "host=db1 port=5433 dbname='my app' user=alice password=******** sslmode=require channel_binding=require search_path=app"
	if got != want {
		t.Errorf("masked:\n got %s\nwant %s", got, want)
	}
	if got, _ := o.ConnectionString(false); !strings.Contains(got, "password=s3cret") {
		t.Errorf("unmasked: %s", got)
	}
	// A password only ConnString carries is masked too.
	o2 := ConnectionOptions{ConnString: "host=db1 password=s3cret"}
	if got, _ := o2.ConnectionString(true); strings.Contains(got, "s3cret") {
		t.Errorf("ConnString's password leaked: %s", got)
	}
	if _, err := (ConnectionOptions{Port: -1}).ConnectionString(true); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("bad port: %v", err)
	}
}

// TestConnectionStringAgreesWithPgx is the fidelity oracle: for each string,
// pgx's own ParseConfig of it, of ParseConnectionString's options resolved
// as Connect resolves them, and of ConnectionString's text all give the same
// connection — host list, port, database, user, password, TLS mode and
// runtime parameters. The libpq environment is cleared, so nothing but the
// text decides.
func TestConnectionStringAgreesWithPgx(t *testing.T) {
	clearLibpqEnv(t)
	for _, s := range []string{
		"host=db1 port=5433 dbname=app user=alice password=s3cret",
		"host='db 1' user='o\\'brien' password='it\\'s' dbname=a\\ b",
		"host=db1 user=alice sslmode=disable search_path='app, public' statement_timeout=5s",
		"host=db1,db2 port=5432,5433 user=alice sslmode=disable",
		"postgres://alice:p%40ss@db1:5433/app?sslmode=disable&search_path=app",
		"postgresql://alice@db1:5433,db2:5433/app?sslmode=disable",
		"postgresql://alice@db1,db2:5433/app?sslmode=disable",
		"postgres://alice@[::1]:5432/app?ssl=true",
		"postgres://alice@db1/app?sslmode=disable&channel_binding=disable",
	} {
		want, err := pgconn.ParseConfig(s)
		if err != nil {
			t.Fatalf("pgx refuses %q: %v", s, err)
		}
		o, err := ParseConnectionString(s)
		if err != nil {
			t.Errorf("%q: %v", s, err)
			continue
		}
		cs, err := o.connString()
		if err != nil {
			t.Errorf("%q: connString: %v", s, err)
			continue
		}
		viaFields, err := pgconn.ParseConfig(cs)
		if err != nil {
			t.Errorf("%q: pgx refuses the fields' %q: %v", s, cs, err)
			continue
		}
		if o.Password != "" {
			viaFields.Password = o.Password
		}
		text, err := o.ConnectionString(false)
		if err != nil {
			t.Errorf("%q: ConnectionString: %v", s, err)
			continue
		}
		viaText, err := pgconn.ParseConfig(text)
		if err != nil {
			t.Errorf("%q: pgx refuses ConnectionString's %q: %v", s, text, err)
			continue
		}
		for name, got := range map[string]*pgconn.Config{"fields": viaFields, "ConnectionString": viaText} {
			if d := configDiff(want, got); d != "" {
				t.Errorf("%q via %s: %s", s, name, d)
			}
		}
	}
}

// configDiff names the first connection setting where a and b differ.
func configDiff(a, b *pgconn.Config) string {
	hosts := func(c *pgconn.Config) []string {
		out := []string{c.Host + ":" + strconv.Itoa(int(c.Port))}
		for _, f := range c.Fallbacks {
			tls := f.TLSConfig != nil
			out = append(out, f.Host+":"+strconv.Itoa(int(f.Port))+map[bool]string{true: "+tls", false: ""}[tls])
		}
		return out
	}
	switch {
	case !reflect.DeepEqual(hosts(a), hosts(b)):
		return "hosts " + strings.Join(hosts(a), ",") + " vs " + strings.Join(hosts(b), ",")
	case a.Database != b.Database:
		return "database " + a.Database + " vs " + b.Database
	case a.User != b.User:
		return "user " + a.User + " vs " + b.User
	case a.Password != b.Password:
		return "the passwords differ"
	case (a.TLSConfig == nil) != (b.TLSConfig == nil):
		return "TLS differs"
	case !maps.Equal(a.RuntimeParams, b.RuntimeParams):
		return "runtime params differ"
	}
	return ""
}
