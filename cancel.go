package pgmo

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
)

// ============================================================
// Cancel: a context ending mid-statement
// ============================================================

// A statement's context can end while the server is still running it — a
// user pressing Cancel, a deadline. pgx's default answer (its
// DeadlineContextWatcherHandler) returns at once and closes the session,
// sending the server a cancel request on the way out: the statement stops,
// but the session goes with it, and with it everything a query window keeps
// in its session (SET, temporary tables, prepared statements, an open
// transaction), and a pool has to dial again.
//
// pgmo answers it as psql does: a cancel request to the server on a separate
// connection (encrypted as the session is), then the session waits for the
// server's own answer — 57014 query_canceled, IsQueryCanceled — and is left
// in place, idle, or in a failed transaction when the statement was in one.
// Only when the server has not answered within cancelFallback is the session
// closed as pgx would have closed it, so a dead network still ends the call.
// The request itself is waited for too, even when the statement finished
// first, so it cannot reach the session's next statement (cancelHandler).

// cancelFallback is how long a cancelled statement waits for the server to
// answer its cancel request before the session is closed instead. A server
// checks for a cancel between rows and inside every wait, so it normally
// answers in milliseconds; this is for one that cannot answer at all. A var
// so the offline tests can shorten it.
var cancelFallback = 5 * time.Second

// UseCancelRequests makes a context ending mid-statement on a connection
// built from cfg send the server a cancel request and wait for the
// statement to fail with 57014 query_canceled (IsQueryCanceled), keeping
// the session, rather than closing the session as pgx does by default. A
// server that does not answer the cancel within a few seconds has the
// session closed after all.
//
// Connect sets it on the configuration it builds, so every connection pgmo
// opens from ConnectionOptions — the Server's pool, another database's
// pool, a session from OpenSession — cancels this way. A pool given to
// NewServer keeps its own configuration, and so does what pgmo opens from
// it; call UseCancelRequests on its pgxpool.Config.ConnConfig.Config (or a
// pgx.ConnConfig's Config) before opening it to get the same behaviour.
func UseCancelRequests(cfg *pgconn.Config) {
	cfg.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
		return &cancelHandler{conn: c}
	}
}

// cancelSettle is the pause after a cancel request is acknowledged, before
// the session is used again: the server has signalled the session's backend
// by then, but the signal is delivered asynchronously. pgx's own figure.
const cancelSettle = 100 * time.Millisecond

// cancelHandler is pgx's CancelRequestContextWatcherHandler, but for one
// thing: a request once begun is waited for until the server acknowledges
// it (closes its connection, having signalled the backend), as psql's
// PQcancel does. pgx abandons it as soon as the statement ends and pauses
// 100 ms, so a request for a statement that finished on its own, which the
// server was slower than that to act on, cancelled the session's next
// statement. cancelFallback bounds the wait.
//
// The calls are serialized by pgx: HandleCancel returns before
// HandleUnwatchAfterCancel is called, once, when the statement has ended.
type cancelHandler struct {
	conn     *pgconn.PgConn
	finished chan struct{} // closed when the request is over
}

// HandleCancel sends the cancel request, and has the statement's read end at
// cancelFallback should the server not answer it.
func (h *cancelHandler) HandleCancel(context.Context) {
	deadline := time.Now().Add(cancelFallback)
	_ = h.conn.Conn().SetDeadline(deadline)
	finished := make(chan struct{})
	h.finished = finished
	go func() {
		defer close(finished)
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		// A failed request leaves the statement to the deadline above.
		_ = h.conn.CancelRequest(ctx)
		time.Sleep(cancelSettle)
	}()
}

// HandleUnwatchAfterCancel waits the request out, then makes the session
// usable again.
func (h *cancelHandler) HandleUnwatchAfterCancel() {
	<-h.finished
	_ = h.conn.Conn().SetDeadline(time.Time{})
}

// cancelCause is err with ctx's error joined to it when ctx ended the
// statement: the server reports a cancel as 57014 alone, and pgmo's callers
// tell a cancel they asked for by errors.Is(err, context.Canceled) (or
// DeadlineExceeded), as they would had pgx closed the session. A 57014 with
// ctx still live (statement_timeout, another session's pg_cancel_backend)
// is left as it is; so is an error that already carries ctx's.
func cancelCause(ctx context.Context, err error) error {
	if err == nil || ctx.Err() == nil || !IsQueryCanceled(err) || errors.Is(err, ctx.Err()) {
		return err
	}
	return errors.Join(ctx.Err(), err)
}
