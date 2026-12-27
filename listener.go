package pgmo

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Listener: LISTEN/NOTIFY as it arrives
// ============================================================

// listenerCloseTimeout bounds the goodbye to the server when a Listener ends.
const listenerCloseTimeout = 2 * time.Second

// maxChannelLen is the longest channel name in bytes: an identifier's. The
// server cuts a longer one in LISTEN with a notice, and so listens to another
// channel than the one named; pg_notify refuses it.
const maxChannelLen = 63

// Listener is a session that only listens: it hands over each notification of
// its channels as the server sends it, where a session of OpenSession, which
// nothing reads while it is idle, has them with its next statement.
//
// LISTEN is per database: a Listener receives what sessions of its own
// database notify. The server keeps nothing for a session that is gone, so
// what is sent between the loss of a Listener and the next one's LISTEN is
// not delivered. A standby in recovery refuses LISTEN.
//
// Its methods are safe for concurrent use, but for a call made by its own
// handler, which would wait for itself.
type Listener struct {
	conn     *pgx.Conn
	database string
	pid      uint32
	ctx      context.Context
	cancel   context.CancelFunc
	calls    chan *listenerCall
	done     chan struct{}

	mu       sync.Mutex
	channels []string
	err      error
}

// listenerCall is a statement for the goroutine that owns the session.
type listenerCall struct {
	ctx context.Context
	run func(ctx context.Context) error
	err chan error
}

// OpenListener opens a session of its own on database — the Server's
// CurrentDatabase when it is "" — that calls handler with every notification
// it receives, one at a time, in the order the server sent them. It listens to
// nothing until Listen. handler must return quickly and must not call the
// Listener.
//
// The session is opened as OpenSession opens one, with its errors. It lasts
// until Close, until the Server is closed, or until its connection is lost.
func (s *Server) OpenListener(ctx context.Context, database string, handler NotificationHandler) (*Listener, error) {
	if database == "" {
		database = s.database
	}
	if handler == nil {
		return nil, invalidf("pgmo: open listener on %q: no handler", database)
	}
	conn, err := s.OpenSession(ctx, database, SessionHandlers{OnNotification: handler})
	if err != nil {
		return nil, err
	}
	l := &Listener{conn: conn, database: database, pid: conn.PgConn().PID(),
		calls: make(chan *listenerCall), done: make(chan struct{})}
	l.ctx, l.cancel = context.WithCancel(s.Context())
	go l.loop()
	return l, nil
}

// Database is the database listened in.
func (l *Listener) Database() string { return l.database }

// PID is the session's server process.
func (l *Listener) PID() int { return int(l.pid) }

// Channels are the channels listened to, in the order they were added.
func (l *Listener) Channels() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.channels)
}

// Done is closed when the session has ended; Err then says why.
func (l *Listener) Done() <-chan struct{} { return l.done }

// Err is why the session was lost: nil while it lives, and after Close or the
// Server's.
func (l *Listener) Err() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.err
}

// Listen adds channels, all of them or, on an error, none. A name is taken
// exactly, as pg_notify takes it: pass typed text through pgsql.FoldIdent
// first. One already listened to is no error.
func (l *Listener) Listen(ctx context.Context, channels ...string) error {
	return l.change(ctx, "LISTEN", "listen", channels, func(have []string, ch string) []string {
		if slices.Contains(have, ch) {
			return have
		}
		return append(have, ch)
	})
}

// Unlisten drops channels. One not listened to is no error.
func (l *Listener) Unlisten(ctx context.Context, channels ...string) error {
	return l.change(ctx, "UNLISTEN", "unlisten", channels, func(have []string, ch string) []string {
		return slices.DeleteFunc(have, func(h string) bool { return h == ch })
	})
}

// change runs verb on each channel in one message, which the server takes as
// one transaction, and then mirrors it.
func (l *Listener) change(ctx context.Context, verb, op string, channels []string, apply func([]string, string) []string) error {
	op = fmt.Sprintf("%s in %q", op, l.database)
	if len(channels) == 0 {
		return invalidf("pgmo: %s: no channel", op)
	}
	stmts := make([]string, len(channels))
	for i, ch := range channels {
		switch {
		case ch == "" || strings.ContainsRune(ch, 0):
			return invalidf("pgmo: %s: %q is not a channel name", op, ch)
		case len(ch) > maxChannelLen:
			return invalidf("pgmo: %s: channel name %q is longer than %d bytes", op, ch, maxChannelLen)
		}
		stmts[i] = verb + " " + pgsql.QuoteIdent(ch)
	}
	err := l.do(ctx, func(ctx context.Context) error {
		if err := l.conn.PgConn().Exec(ctx, strings.Join(stmts, "; ")).Close(); err != nil {
			return cancelCause(ctx, err)
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, ch := range channels {
			l.channels = apply(l.channels, ch)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

// Close ends the session and waits for it to have ended: the handler is not
// called after it.
func (l *Listener) Close() {
	l.cancel()
	<-l.done
}

// do has the session's goroutine run a statement, and waits for it.
func (l *Listener) do(ctx context.Context, run func(ctx context.Context) error) error {
	c := &listenerCall{ctx: ctx, run: run, err: make(chan error, 1)}
	select {
	case l.calls <- c:
		return <-c.err
	case <-ctx.Done():
		return ctx.Err()
	case <-l.done:
		if err := l.Err(); err != nil {
			return fmt.Errorf("the session was lost: %w", err)
		}
		return invalidf("the listener is closed")
	}
}

// loop owns the session: it waits for notifications, and breaks off to run
// what do sends.
func (l *Listener) loop() {
	defer close(l.done)
	defer l.cancel()
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), listenerCloseTimeout)
		defer cancel()
		_ = l.conn.Close(ctx)
	}()
	for l.ctx.Err() == nil {
		c, err := l.wait()
		if err != nil {
			l.mu.Lock()
			l.err = err
			l.mu.Unlock()
		}
		if c != nil {
			// Answered whatever became of the session: do waits for it.
			ctx, cancel := context.WithCancel(c.ctx)
			stop := context.AfterFunc(l.ctx, cancel)
			c.err <- c.run(ctx)
			stop()
			cancel()
		}
		if err != nil {
			return
		}
	}
}

// wait reads one notification, or returns the call that broke the read off.
// The read is ended by a read deadline rather than its context: a context
// ending is a cancel request here (UseCancelRequests), sent to a server with
// nothing to cancel, and the read would go on until cancelFallback. pgconn
// keeps a session whose read timed out, with what it had read of a message.
func (l *Listener) wait() (*listenerCall, error) {
	conn := l.conn.PgConn().Conn()
	var call *listenerCall
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case call = <-l.calls:
		case <-l.ctx.Done():
		case <-stop:
			return
		}
		_ = conn.SetReadDeadline(time.Unix(1, 0))
	}()
	_, err := l.conn.WaitForNotification(context.Background())
	close(stop)
	<-stopped
	_ = conn.SetReadDeadline(time.Time{})
	if err == nil || !l.conn.IsClosed() && pgconn.Timeout(err) {
		return call, nil
	}
	if l.ctx.Err() != nil {
		err = nil // ended, not lost
	}
	return call, err
}
