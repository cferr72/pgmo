package pgmo

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ============================================================
// A write's notices, on the Server's pooled connections
// ============================================================

// noticesCtxKey carries the NoticeHandler WithNotices installs.
type noticesCtxKey struct{}

// WithNotices returns a derived context under which fn receives the notices
// the server sends while a pgmo write method invoked with it executes a
// statement. The server reports some writes that did nothing, or less than was
// asked, as a WARNING and no error: a GRANT by a role holding other grant
// options than the one it gives ("no privileges were granted for …").
//
// fn is called as a NoticeHandler is, before the write returns; a caller
// writing from several goroutines at once synchronises fn itself. A notice is
// reported as it arrives, inside InTransaction too, whatever becomes of the
// transaction. Reads report none, nor does a write that reads a value back. A
// handler already on ctx keeps receiving, before fn. Under WithScript nothing
// is executed, so nothing is reported.
//
// The connection must have been built with UseNoticeRouting, as every one of a
// Server from Connect is; over any other nothing is reported.
func WithNotices(ctx context.Context, fn NoticeHandler) context.Context {
	if fn == nil {
		return ctx
	}
	if parent := noticesFrom(ctx); parent != nil {
		own := fn
		fn = func(n *pgconn.Notice) {
			parent(n)
			own(n)
		}
	}
	return context.WithValue(ctx, noticesCtxKey{}, fn)
}

func noticesFrom(ctx context.Context) NoticeHandler {
	fn, _ := ctx.Value(noticesCtxKey{}).(NoticeHandler)
	return fn
}

// noticeRoutes is the handler of each connection executing a write under
// WithNotices (*pgconn.PgConn → NoticeHandler). pgx fixes a connection's notice
// hook when it is dialled and hands it the connection alone, so the hook looks
// the write's handler up here.
var noticeRoutes sync.Map

// UseNoticeRouting makes a connection built from cfg deliver notices to
// WithNotices. A handler cfg already has still receives each one, first.
//
// Connect sets it on the configuration it builds. A pool given to NewServer
// keeps its own configuration, and so does what pgmo opens from it; call
// UseNoticeRouting on its pgxpool.Config.ConnConfig.Config before opening it to
// get the same behaviour, as with UseCancelRequests.
func UseNoticeRouting(cfg *pgconn.Config) {
	configured := cfg.OnNotice
	cfg.OnNotice = func(c *pgconn.PgConn, n *pgconn.Notice) {
		if configured != nil {
			configured(c, n)
		}
		if fn, ok := noticeRoutes.Load(c); ok {
			fn.(NoticeHandler)(n)
		}
	}
}

// execNoticed is q.Exec with the notices of ctx's WithNotices, if any,
// delivered to it.
func execNoticed(ctx context.Context, q Querier, stmt string, args []any) (pgconn.CommandTag, error) {
	fn := noticesFrom(ctx)
	if fn == nil {
		return q.Exec(ctx, stmt, args...)
	}
	if pool, ok := q.(*pgxpool.Pool); ok {
		// The connection must be known before the statement runs on it.
		conn, err := pool.Acquire(ctx)
		if err != nil {
			return pgconn.CommandTag{}, err
		}
		defer conn.Release()
		q = conn
	}
	var conn *pgx.Conn
	switch c := q.(type) {
	case *pgx.Conn:
		conn = c
	case interface{ Conn() *pgx.Conn }: // a *pgxpool.Conn or a pgx.Tx
		conn = c.Conn()
	}
	if conn != nil {
		noticeRoutes.Store(conn.PgConn(), fn)
		defer noticeRoutes.Delete(conn.PgConn())
	}
	return q.Exec(ctx, stmt, args...)
}
