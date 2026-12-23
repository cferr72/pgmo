package pgmo

import (
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

// startSilentServer accepts connections and never answers one, as a hung
// server or a dropping proxy does: only connect_timeout ends the login.
func startSilentServer(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(io.Discard, c)
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// timesOut runs dial, whose context has no deadline near, and checks
// ConnectTimeout (1 s) ended it, once: an expired login is not retried.
func timesOut(t *testing.T, what string, dial func(context.Context) error) {
	t.Helper()
	start := time.Now()
	err := dial(testContext(t))
	if err == nil || !pgconn.Timeout(err) {
		t.Errorf("%s: err = %v, want a timeout", what, err)
	}
	if took := time.Since(start); took < 900*time.Millisecond || took > 2500*time.Millisecond {
		t.Errorf("%s: ended after %v, want about the 1 s ConnectTimeout", what, took)
	}
}

// TestConnectTimeoutBoundsASilentLogin: ConnectTimeout covers the login, not
// only the TCP dial, on every kind of connection pgmo opens (gosmo a95f5e3's
// bound, which pgx applies through the connect context).
func TestConnectTimeoutBoundsASilentLogin(t *testing.T) {
	silent := startSilentServer(t)
	for _, mode := range []SSLMode{SSLModeDisable, SSLModePrefer, SSLModeRequire} {
		clearLibpqEnv(t)
		timesOut(t, "Connect, sslmode="+string(mode), func(ctx context.Context) error {
			s, err := Connect(ctx, ConnectionOptions{
				Host: "127.0.0.1", Port: silent, User: "u", Database: "d",
				SSLMode: mode, ConnectTimeout: 500 * time.Millisecond, // rounded up to 1 s
			})
			if err == nil {
				s.Close()
			}
			return err
		})
	}

	f := startFakeServer(t, 170002)
	opts := f.options(t)
	opts.ConnectTimeout = time.Second
	s, err := Connect(testContext(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	s.connectOpts.Port, s.endpoint.Port = silent, silent // what the Server opens from now on
	timesOut(t, "DatabaseQuerier", func(ctx context.Context) error {
		var n int
		return queryRowScan(ctx, s.DatabaseQuerier("other"), "x", nil, &n)
	})
	timesOut(t, "OpenSession", func(ctx context.Context) error {
		conn, err := s.OpenSession(ctx, "", SessionHandlers{})
		if err == nil {
			conn.Close(ctx)
		}
		return err
	})
}

// TestConnectTimeoutDoesNotBoundAStatement: once connected, nothing of
// ConnectTimeout is left on the socket — a statement quiet for longer than
// it still answers.
func TestConnectTimeoutDoesNotBoundAStatement(t *testing.T) {
	f := startFakeServer(t, 170002)
	f.respond = func(be *pgproto3.Backend, query string) bool {
		if !strings.HasPrefix(query, "quiet") {
			return false
		}
		time.Sleep(1500 * time.Millisecond)
		be.Send(&pgproto3.CommandComplete{CommandTag: []byte("DO")})
		return true
	}
	opts := f.options(t)
	opts.ConnectTimeout = time.Second
	s, err := Connect(testContext(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	conn, err := s.OpenSession(testContext(t), "", SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	for name, q := range map[string]Querier{"pool": s.Querier(), "session": conn} {
		if _, err := q.Exec(testContext(t), "quiet"); err != nil {
			t.Errorf("%s: a statement longer than ConnectTimeout: %v", name, err)
		}
	}
}
