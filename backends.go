package pgmo

// backends.go is which server processes are the Server's own (Backends,
// Server.BackendPIDs) and which session a waiting one waits on
// (Server.BlockedBackends): what a caller asks to say why its statement has
// not come back. gosmo asks for the blocked requests of a client process
// (BlockedRequests, by host_process_id); PostgreSQL does not know the
// client's process, so the connections' own PIDs stand in for it.

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Backends records the server processes behind the connections opened from
// the configurations it tracks. The zero value is ready; it is safe for
// concurrent use, and must not be copied.
//
// Every Server has one, which tracks what the Server opens. One of the
// caller's is for a pool given to NewServer (WithBackends).
type Backends struct {
	mu    sync.Mutex
	conns []*pgconn.PgConn
}

// Track makes every connection opened from cfg one of b's until it is
// closed. An AfterConnect cfg already has runs first, and a connection it
// refuses is not recorded. Call it before opening the pool cfg is for.
func (b *Backends) Track(cfg *pgconn.Config) {
	configured := cfg.AfterConnect
	cfg.AfterConnect = func(ctx context.Context, c *pgconn.PgConn) error {
		if configured != nil {
			if err := configured(ctx, c); err != nil {
				return err
			}
		}
		b.add(c)
		return nil
	}
}

func (b *Backends) add(c *pgconn.PgConn) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune()
	if !slices.Contains(b.conns, c) { // a configuration tracked twice
		b.conns = append(b.conns, c)
	}
}

// prune drops the closed connections. It asks CleanupDone, not IsClosed,
// which reads what the connection's own goroutine writes. Under b.mu.
func (b *Backends) prune() {
	b.conns = slices.DeleteFunc(b.conns, func(c *pgconn.PgConn) bool {
		select {
		case <-c.CleanupDone():
			return true
		default:
			return false
		}
	})
}

// PIDs returns the server process of each open connection, in order: what
// Session.PID and Lock.PID are compared with. Through a connection pooler
// they are the pooler's invention, and name no process of the server.
func (b *Backends) PIDs() []int {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune()
	pids := make([]int, 0, len(b.conns))
	for _, c := range b.conns {
		if pid := int(c.PID()); pid != 0 {
			pids = append(pids, pid)
		}
	}
	slices.Sort(pids)
	return slices.Compact(pids)
}

// WithBackends has the Server record its connections in b, rather than in
// one of its own. It is for NewServer over a pool: pgmo cannot see the
// connections of a pool it did not open, so the caller calls b.Track on the
// pool's pgxpool.Config.ConnConfig.Config before opening it and hands b over
// here. Without it BackendPIDs leaves that pool's connections out.
func WithBackends(b *Backends) ServerOption {
	return func(o *serverOptions) {
		if b == nil {
			o.invalidOpts = append(o.invalidOpts, "WithBackends(nil)")
			return
		}
		o.backends = b
	}
}

// BackendPIDs returns the server processes of the Server's own open
// connections, in order: its pool's, the other databases' pools' and
// OpenSession's sessions'. It reads nothing from the server. Left out are
// the connections pgmo did not open: a Querier given to NewServer (but see
// WithBackends) and a DatabaseOpener's.
func (s *Server) BackendPIDs() []int {
	if s.opts.backends == nil { // a Server not built by Connect or NewServer
		return nil
	}
	return s.opts.backends.PIDs()
}

// BlockedBackend is one process waiting for a heavyweight lock, and the
// session it waits on.
type BlockedBackend struct {
	// PID is the waiting process; WaitTime how long it has waited, on the
	// server's clock, to the millisecond: 0 in the moment before the server
	// records when the wait began.
	PID      int
	WaitTime time.Duration

	// BlockerPID is the process it waits on, 0 for a prepared transaction,
	// which has none. pg_blocking_pids names the lock's holders and every
	// waiter queued ahead; this is the first of them that waits for no lock
	// itself, or the first when all do. Session.BlockedBy has them all.
	BlockerPID int

	// BlockerRole, BlockerApplication and BlockerClient are the blocker's
	// role, application_name and client host (its name when log_hostname is
	// on, else its address): empty for none, and for a blocker that has
	// ended since. BlockerClient is empty over a Unix socket too, and when
	// the server withholds the blocker's details (Session.DetailsHidden).
	BlockerRole, BlockerApplication, BlockerClient string
}

// blockedBackendsQuery is BlockedBackends' read. pg_blocking_pids takes the
// lock manager's state exclusively for a moment, so it is called for the
// waiting processes among $1 alone.
const blockedBackendsQuery = `SELECT l.pid,
	COALESCE((GREATEST(EXTRACT(EPOCH FROM pg_catalog.statement_timestamp() - l.waitstart), 0) * 1000)::bigint, 0) AS wait_ms,
	b.pid, COALESCE(a.usename::pg_catalog.text, ''), COALESCE(a.application_name, ''),
	COALESCE(a.client_hostname, pg_catalog.host(a.client_addr), '')
FROM pg_catalog.pg_locks l
CROSS JOIN LATERAL (
	SELECT u.pid
	FROM pg_catalog.unnest(pg_catalog.pg_blocking_pids(l.pid)) WITH ORDINALITY AS u(pid, n)
	LEFT JOIN pg_catalog.pg_locks q ON q.pid = u.pid AND NOT q.granted
	ORDER BY q.pid IS NOT NULL, u.n
	LIMIT 1) b
LEFT JOIN pg_catalog.pg_stat_activity a ON a.pid = b.pid
WHERE NOT l.granted AND l.pid = ANY($1)
ORDER BY wait_ms DESC, l.pid`

// BlockedBackends returns which of the processes pids wait for a lock another
// session holds, and on whom, the longest wait first; BackendPIDs is the
// Server's own. No pids is no processes, and reads nothing. It needs no
// privilege, but see BlockedBackend.BlockerClient.
//
// The read takes a connection of the Server's pool, so it waits behind the
// statements it is asked about when they hold every one.
func (s *Server) BlockedBackends(ctx context.Context, pids []int) ([]BlockedBackend, error) {
	if len(pids) == 0 {
		return nil, nil
	}
	for _, pid := range pids {
		if pid <= 0 {
			return nil, invalidf("pgmo: list blocked backends: %d is not a PID, which is positive", pid)
		}
	}
	return scanRows(ctx, s.on(ctx), "list blocked backends", func(scan func(...any) error) (BlockedBackend, error) {
		var (
			b  BlockedBackend
			ms int64
		)
		err := scan(&b.PID, &ms, &b.BlockerPID, &b.BlockerRole, &b.BlockerApplication, &b.BlockerClient)
		b.WaitTime = time.Duration(ms) * time.Millisecond
		return b, err
	}, blockedBackendsQuery, pids)
}
