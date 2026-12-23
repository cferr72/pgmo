package pgmo

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// port is the loopback port f listens on.
func (f *fakeServer) port() int { return f.ln.Addr().(*net.TCPAddr).Port }

// deadPort is a loopback port nothing listens on.
func deadPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// multiHost is f's options with the hosts 127.0.0.1 on each port instead.
func multiHost(t *testing.T, f *fakeServer, ports ...int) ConnectionOptions {
	t.Helper()
	o := f.options(t)
	o.Host, o.Port = "", 0
	hosts, list := "", ""
	for i, p := range ports {
		if i > 0 {
			hosts, list = hosts+",", list+","
		}
		hosts, list = hosts+"127.0.0.1", list+strconv.Itoa(p)
	}
	o.ConnString += " host=" + hosts + " port=" + list
	return o
}

// TestMultiHostStaysOnTheServerThatAnswered: with the first host down, the
// Server names the second, and stays on it — own pool, another database's,
// a session — once the first is back.
func TestMultiHostStaysOnTheServerThatAnswered(t *testing.T) {
	first, second := startFakeServer(t, 170002), startFakeServer(t, 170002)
	addr := first.ln.Addr().String()
	first.ln.Close()

	s, err := Connect(testContext(t), multiHost(t, second, first.port(), second.port()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	want := Endpoint{"127.0.0.1", second.port()}
	if got := s.Endpoint(); got != want {
		t.Errorf("Endpoint() = %v, want %v", got, want)
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("the first host's port was taken meanwhile: %v", err)
	}
	back := &fakeServer{ln: ln, version: 170002, sleeping: map[uint32]chan struct{}{}, done: make(chan struct{})}
	t.Cleanup(func() { close(back.done); ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go back.serve(c)
		}
	}()

	before := second.sessions()
	s.Pool().Reset()
	if _, err := s.Pool().Exec(testContext(t), "x"); err != nil {
		t.Errorf("own pool: %v", err)
	}
	if _, err := s.DatabaseQuerier("other").Exec(testContext(t), "x"); err != nil {
		t.Errorf("another database: %v", err)
	}
	conn, err := s.OpenSession(testContext(t), "", SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close(context.Background())
	if got := second.sessions() - before; got != 3 || back.sessions() != 0 {
		t.Errorf("%d new sessions on the server that answered, %d on the first host; want 3 and 0", got, back.sessions())
	}
}

func TestMultiHostTakesTheFirstThatAnswers(t *testing.T) {
	a, b := startFakeServer(t, 170002), startFakeServer(t, 170002)
	s, err := Connect(testContext(t), multiHost(t, a, a.port(), b.port()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if got := s.Endpoint(); got != (Endpoint{"127.0.0.1", a.port()}) || b.sessions() != 0 {
		t.Errorf("Endpoint() = %v, %d sessions on the second host", got, b.sessions())
	}
}

func TestMultiHostNoneAnswers(t *testing.T) {
	f := startFakeServer(t, 170002)
	s, err := Connect(testContext(t), multiHost(t, f, deadPort(t), deadPort(t)))
	if err == nil {
		s.Close()
		t.Fatal("connected")
	}
}

// TestAnsweringEndpointNamesTheHost: the Endpoint has the host as given, not
// the address it resolved to.
func TestAnsweringEndpointNamesTheHost(t *testing.T) {
	f := startFakeServer(t, 170002)
	o := f.options(t)
	o.Host = "down.test,up.test"
	cfg, err := o.poolConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.LookupFunc = func(_ context.Context, host string) ([]string, error) {
		if host == "up.test" {
			return []string{"127.0.0.2", "127.0.0.1"}, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	dial := cfg.ConnConfig.DialFunc
	cfg.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if host, _, _ := net.SplitHostPort(addr); host == "127.0.0.2" {
			return nil, &net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}
		}
		return dial(ctx, network, addr)
	}
	ep, err := answeringEndpoint(testContext(t), cfg.ConnConfig)
	if err != nil || ep != (Endpoint{"up.test", f.port()}) {
		t.Errorf("answeringEndpoint = %v, %v", ep, err)
	}
}

func TestNewServerEndpoint(t *testing.T) {
	f := startFakeServer(t, 170002)
	open := func(o ConnectionOptions) *pgxpool.Pool {
		cfg, err := o.poolConfig()
		if err != nil {
			t.Fatal(err)
		}
		p, err := pgxpool.NewWithConfig(testContext(t), cfg)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	one := f.options(t)
	cfg, err := one.poolConfig()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.ConnectConfig(testContext(t), cfg.ConnConfig)
	if err != nil {
		t.Fatal(err)
	}
	want := Endpoint{"127.0.0.1", f.port()}
	for _, c := range []struct {
		name string
		q    Querier
		want Endpoint
	}{
		{"pool", open(one), want},
		{"conn", conn, want},
		{"multi-host pool", open(multiHost(t, f, f.port(), deadPort(t))), Endpoint{}},
	} {
		s, err := NewServer(testContext(t), c.q)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := s.Endpoint(); got != c.want {
			t.Errorf("%s: Endpoint() = %v, want %v", c.name, got, c.want)
		}
		s.Close()
	}
}

func TestPinnedTo(t *testing.T) {
	clearLibpqEnv(t)
	passfile := filepath.Join(t.TempDir(), "pgpass")
	if err := os.WriteFile(passfile, []byte("a:*:*:u:pa\nb:*:db2:u:pb\nc:*:*:u:pa\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PGPASSFILE", passfile)
	for _, c := range []struct {
		name string
		o    ConnectionOptions
		ep   Endpoint
		want ConnectionOptions
	}{
		{"already the only one", ConnectionOptions{Host: "a", User: "u"}, Endpoint{"a", 5432},
			ConnectionOptions{Host: "a", User: "u"}},
		{"no entry for the host", ConnectionOptions{Host: "a,b", User: "u", Database: "d"}, Endpoint{"b", 5432},
			ConnectionOptions{Host: "b", Port: 5432, User: "u", Database: "d", Password: "pa"}},
		{"another entry for the host", ConnectionOptions{Host: "a,b", User: "u", Database: "db2"}, Endpoint{"b", 5432},
			ConnectionOptions{Host: "b", Port: 5432, User: "u", Database: "db2", Password: "pa"}},
		{"the same password", ConnectionOptions{Host: "a,c", User: "u", Database: "d"}, Endpoint{"c", 5432},
			ConnectionOptions{Host: "c", Port: 5432, User: "u", Database: "d"}},
		{"over a URI", ConnectionOptions{ConnString: "postgres://u:x@a:1,b:2/d"}, Endpoint{"b", 2},
			ConnectionOptions{ConnString: "postgres://u:x@a:1,b:2/d", Host: "b", Port: 2}},
	} {
		got, err := c.o.PinnedTo(c.ep)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got.Host != c.want.Host || got.Port != c.want.Port || got.Password != c.want.Password ||
			got.User != c.want.User || got.Database != c.want.Database || got.ConnString != c.want.ConnString {
			t.Errorf("%s: pinned to %s:%d, password %q; want %s:%d, %q", c.name,
				got.Host, got.Port, got.Password, c.want.Host, c.want.Port, c.want.Password)
		}
		cfg, err := got.poolConfig()
		if err != nil {
			t.Fatal(err)
		}
		if ep, ok := onlyEndpoint(&cfg.ConnConfig.Config); !ok || ep != c.ep {
			t.Errorf("%s: resolves to %v, %v", c.name, ep, ok)
		}
	}
	if _, err := (ConnectionOptions{Port: 70000}).PinnedTo(Endpoint{"a", 1}); err == nil {
		t.Error("an invalid Port was accepted")
	}
}
