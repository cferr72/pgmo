package pgmo

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

// listeningServer is a fakeServer that hands over the backend of the session
// that sent its last LISTEN or UNLISTEN, for the test to notify through while
// the session is idle. "LISTEN bad" fails.
func listeningServer(t *testing.T) (*fakeServer, *Server, chan *pgproto3.Backend) {
	t.Helper()
	f := startFakeServer(t, 170002)
	backends := make(chan *pgproto3.Backend, 8)
	f.mu.Lock()
	f.respond = func(be *pgproto3.Backend, query string) bool {
		if strings.Contains(query, `LISTEN bad`) {
			be.Send(&pgproto3.ErrorResponse{Severity: "ERROR", SeverityUnlocalized: "ERROR", Code: "25006", Message: "no"})
			return true
		}
		if !strings.Contains(query, "LISTEN ") {
			return false
		}
		be.Send(&pgproto3.CommandComplete{CommandTag: []byte("LISTEN")})
		return true
	}
	f.responded = func(be *pgproto3.Backend, _ string) { backends <- be }
	f.mu.Unlock()
	s, err := Connect(testContext(t), f.options(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return f, s, backends
}

func notify(t *testing.T, be *pgproto3.Backend, channel, payload string) {
	t.Helper()
	be.Send(&pgproto3.NotificationResponse{PID: 7, Channel: channel, Payload: payload})
	if err := be.Flush(); err != nil {
		t.Error(err)
	}
}

func receive(t *testing.T, got chan string, want string) {
	t.Helper()
	select {
	case s := <-got:
		if s != want {
			t.Errorf("received %q, want %q", s, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("%q was not received", want)
	}
}

// TestListenerReceivesWhileIdle: a notification reaches the handler with no
// statement run; a channel is added and dropped while the session waits, soon
// (not after cancelFallback) and with no cancel request.
func TestListenerReceivesWhileIdle(t *testing.T) {
	f, s, backends := listeningServer(t)
	got := make(chan string, 8)
	l, err := s.OpenListener(testContext(t), "other", func(n *pgconn.Notification) { got <- n.Channel + " " + n.Payload })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	if l.Database() != "other" || l.PID() == 0 || len(l.Channels()) != 0 {
		t.Errorf("database %q, pid %d, channels %q", l.Database(), l.PID(), l.Channels())
	}
	start := time.Now()
	if err := l.Listen(testContext(t), "a", `B "c`); err != nil {
		t.Fatal(err)
	}
	notify(t, <-backends, "a", "one")
	receive(t, got, "a one")
	if err := l.Listen(testContext(t), "a", "d"); err != nil {
		t.Fatal(err)
	}
	if ch := l.Channels(); !slices.Equal(ch, []string{"a", `B "c`, "d"}) {
		t.Errorf("channels %q", ch)
	}
	if err := l.Unlisten(testContext(t), "a"); err != nil {
		t.Fatal(err)
	}
	<-backends
	notify(t, <-backends, "d", "two")
	receive(t, got, "d two")
	if ch := l.Channels(); !slices.Equal(ch, []string{`B "c`, "d"}) {
		t.Errorf("channels %q", ch)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("breaking off the wait took %v", d)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cancelRequests) != 0 {
		t.Errorf("%d cancel requests sent", len(f.cancelRequests))
	}
	for _, want := range []string{`LISTEN a; LISTEN "B ""c"`, `LISTEN a; LISTEN d`, `UNLISTEN a`} {
		if !slices.Contains(f.queries, want) {
			t.Errorf("%s not sent: %q", want, f.queries)
		}
	}
}

// TestListenerRefusals: a bad name sends nothing, a refused LISTEN adds no
// channel and leaves the session listening.
func TestListenerRefusals(t *testing.T) {
	f, s, backends := listeningServer(t)
	if _, err := s.OpenListener(testContext(t), "", nil); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("no handler: %v", err)
	}
	got := make(chan string, 1)
	l, err := s.OpenListener(testContext(t), "", func(n *pgconn.Notification) { got <- n.Channel })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	f.mu.Lock()
	before := len(f.queries)
	f.mu.Unlock()
	for _, names := range [][]string{nil, {""}, {"ok", strings.Repeat("x", 64)}, {"a\x00"}} {
		if err := l.Listen(testContext(t), names...); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("Listen(%q) = %v, want ErrInvalidRequest", names, err)
		}
	}
	f.mu.Lock()
	if len(f.queries) != before {
		t.Errorf("a refused name was sent: %q", f.queries[before:])
	}
	f.mu.Unlock()
	if err := l.Listen(testContext(t), "a"); err != nil {
		t.Fatal(err)
	}
	<-backends
	err = l.Listen(testContext(t), "bad")
	be := <-backends // the session's again, that answer flushed
	if pe, ok := AsPgError(err); !ok || pe.Code != "25006" || !strings.HasPrefix(err.Error(), `pgmo: listen in "d": `) {
		t.Errorf("a refused LISTEN: %v", err)
	}
	if ch := l.Channels(); !slices.Equal(ch, []string{"a"}) {
		t.Errorf("channels %q", ch)
	}
	notify(t, be, "a", "")
	receive(t, got, "a")
}

// TestListenerEnds: Close and the Server's Close end the session with no
// error; a lost connection ends it with one, which a later call gives too.
func TestListenerEnds(t *testing.T) {
	ended := func(t *testing.T, l *Listener) {
		t.Helper()
		select {
		case <-l.Done():
		case <-time.After(3 * time.Second):
			t.Fatal("the listener goes on")
		}
	}
	none := func(*pgconn.Notification) {}
	t.Run("Close", func(t *testing.T) {
		f, s, _ := listeningServer(t)
		l, err := s.OpenListener(testContext(t), "", none)
		if err != nil {
			t.Fatal(err)
		}
		l.Close()
		l.Close() // a second one is harmless
		ended(t, l)
		if _, open, terminated := f.seen(t, 1); l.Err() != nil || open != 1 || terminated != 1 {
			t.Errorf("Err %v, %d open, %d terminated", l.Err(), open, terminated)
		}
		if err := l.Listen(testContext(t), "a"); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("Listen after Close: %v", err)
		}
	})
	t.Run("Server closed", func(t *testing.T) {
		_, s, _ := listeningServer(t)
		l, err := s.OpenListener(testContext(t), "", none)
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
		ended(t, l)
		if l.Err() != nil {
			t.Error(l.Err())
		}
	})
	t.Run("lost", func(t *testing.T) {
		_, s, backends := listeningServer(t)
		l, err := s.OpenListener(testContext(t), "", none)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.Listen(testContext(t), "a"); err != nil {
			t.Fatal(err)
		}
		be := <-backends
		be.Send(&pgproto3.ErrorResponse{Severity: "FATAL", SeverityUnlocalized: "FATAL", Code: "57P01", Message: "terminating"})
		if err := be.Flush(); err != nil {
			t.Fatal(err)
		}
		ended(t, l)
		if pe, ok := AsPgError(l.Err()); !ok || pe.Code != "57P01" {
			t.Errorf("Err() = %v", l.Err())
		}
		if err := l.Unlisten(testContext(t), "a"); err == nil || !strings.Contains(err.Error(), "the session was lost") {
			t.Errorf("a call after the loss: %v", err)
		}
	})
	t.Run("the caller's context", func(t *testing.T) {
		_, s, _ := listeningServer(t)
		l, err := s.OpenListener(testContext(t), "", none)
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		ctx, cancel := context.WithCancel(testContext(t))
		cancel()
		if err := l.Listen(ctx, "a"); !errors.Is(err, context.Canceled) {
			t.Errorf("Listen under an ended context: %v", err)
		}
		if err := l.Listen(testContext(t), "a"); err != nil {
			t.Errorf("the session did not survive it: %v", err)
		}
	})
}
