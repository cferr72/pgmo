package pgmo

import (
	"context"
	"errors"
	"net"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
)

// throughFake makes cfg dial f whatever host it names, resolving nothing,
// as a tunnel does, and counts the dials.
func throughFake(f *fakeServer, dials *atomic.Int32) func(*pgxpool.Config) {
	return func(cfg *pgxpool.Config) {
		cfg.ConnConfig.LookupFunc = func(_ context.Context, host string) ([]string, error) { return []string{host}, nil }
		cfg.ConnConfig.DialFunc = func(ctx context.Context, _, _ string) (net.Conn, error) {
			dials.Add(1)
			var d net.Dialer
			return d.DialContext(ctx, "tcp", f.ln.Addr().String())
		}
	}
}

// TestWithPoolConfigReachesEveryConnection: the Server's pool, another
// database's and a session all dial through the configured DialFunc; the
// host exists nowhere else.
func TestWithPoolConfigReachesEveryConnection(t *testing.T) {
	f := startFakeServer(t, 180001)
	opts := f.options(t)
	opts.Host = "db.invalid"
	ctx := testContext(t)
	var dials atomic.Int32
	s, err := Connect(ctx, opts, WithPoolConfig(throughFake(f, &dials)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if ep := s.Endpoint(); ep.Host != "db.invalid" {
		t.Errorf("Endpoint = %+v, want the host as given", ep)
	}
	if _, err := s.DatabaseQuerier("other").Exec(ctx, "SELECT 1"); err != nil {
		t.Fatal(err)
	}
	conn, err := s.OpenSession(ctx, "third", SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close(ctx)
	f.mu.Lock()
	databases := slices.Clone(f.databases)
	f.mu.Unlock()
	if want := []string{"d", "other", "third"}; !slices.Equal(databases, want) || dials.Load() != 3 {
		t.Errorf("databases %q over %d dials, want %q over 3", databases, dials.Load(), want)
	}
}

// TestPasswordRetryKeepsPoolConfig: a refused password is tried once more as
// SASLprep prepares it, through the configured DialFunc too; one that
// SASLprep leaves alone is not.
func TestPasswordRetryKeepsPoolConfig(t *testing.T) {
	f := startFakeServer(t, 180001)
	opts := f.options(t)
	opts.Host = "db.invalid"
	connect := func(password string) (tried []string, err error) {
		var dials atomic.Int32
		opts.Password = password
		s, err := Connect(testContext(t), opts, WithPoolConfig(func(cfg *pgxpool.Config) {
			throughFake(f, &dials)(cfg)
			tried = append(tried, cfg.ConnConfig.Password)
			if cfg.ConnConfig.Password != "Afi" {
				cfg.ConnConfig.DialFunc = refusePassword
			}
		}))
		if err == nil {
			s.Close()
		}
		return tried, err
	}
	const typed = "\uff21\ufb01" // full-width A, the fi ligature
	if tried, err := connect(typed); err != nil || !slices.Equal(tried, []string{typed, "Afi"}) {
		t.Errorf("tried %+q, err %v, want the password then its prepared form", tried, err)
	}
	if tried, err := connect("plain"); err == nil || len(tried) != 1 {
		t.Errorf("tried %+q, err %v, want one refused try", tried, err)
	}
}

// refusePassword dials a server that answers any login with 28P01.
func refusePassword(context.Context, string, string) (net.Conn, error) {
	near, far := net.Pipe()
	go func() {
		defer far.Close()
		be := pgproto3.NewBackend(far, far)
		if _, err := be.ReceiveStartupMessage(); err != nil {
			return
		}
		be.Send(&pgproto3.ErrorResponse{Severity: "FATAL", Code: "28P01", Message: "password authentication failed"})
		_ = be.Flush()
	}()
	return near, nil
}

func TestWithPoolConfigRefusals(t *testing.T) {
	f := startFakeServer(t, 180001)
	if _, err := Connect(testContext(t), f.options(t), WithPoolConfig(nil)); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("a nil func: %v, want ErrInvalidRequest", err)
	}
	cfg, err := f.options(t).poolConfig()
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.NewWithConfig(testContext(t), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := NewServer(testContext(t), pool, WithPoolConfig(func(*pgxpool.Config) {})); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("NewServer: %v, want ErrInvalidRequest", err)
	}
}
