package pgmo

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// backendsBecome waits for s.BackendPIDs to count n: a closed connection is
// left out once its cleanup, on a goroutine of pgx's, is over.
func backendsBecome(t *testing.T, s *Server, n int) []int {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		pids := s.BackendPIDs()
		if len(pids) == n {
			return pids
		}
		if time.Now().After(deadline) {
			t.Fatalf("BackendPIDs = %v, want %d of them", pids, n)
		}
	}
}

// TestBackendPIDs: the Server's own pool, another database's and a session
// are its backends, each until it is closed.
func TestBackendPIDs(t *testing.T) {
	f := startFakeServer(t, 180001)
	ctx := testContext(t)
	s, err := Connect(ctx, f.options(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	own := backendsBecome(t, s, 1)
	currentDatabase(t, s.DatabaseQuerier("other"))
	backendsBecome(t, s, 2)
	conn, err := s.OpenSession(ctx, "third", SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	if pids := backendsBecome(t, s, 3); !slices.Contains(pids, int(conn.PgConn().PID())) || !slices.IsSorted(pids) {
		t.Errorf("BackendPIDs = %v, want the session's %d among them, in order", pids, conn.PgConn().PID())
	}
	_ = conn.Close(ctx)
	s.ReleaseDatabase(ctx, "other")
	if pids := backendsBecome(t, s, 1); !slices.Equal(pids, own) {
		t.Errorf("BackendPIDs = %v once the others closed, want the pool's %v", pids, own)
	}
}

// TestWithBackends: a pool given to NewServer is recorded when its
// configuration was tracked, and only then; what the Server opens from it is
// recorded either way, once.
func TestWithBackends(t *testing.T) {
	f := startFakeServer(t, 180001)
	ctx := testContext(t)
	server := func(b *Backends, opts ...ServerOption) *Server {
		cfg, err := f.options(t).poolConfig()
		if err != nil {
			t.Fatal(err)
		}
		if b != nil {
			b.Track(&cfg.ConnConfig.Config)
		}
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		s, err := NewServer(ctx, pool, opts...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		return s
	}
	b := &Backends{}
	tracked, plain := server(b, WithBackends(b)), server(nil)
	backendsBecome(t, tracked, 1)
	backendsBecome(t, plain, 0)
	currentDatabase(t, tracked.DatabaseQuerier("other"))
	currentDatabase(t, plain.DatabaseQuerier("other"))
	backendsBecome(t, tracked, 2)
	backendsBecome(t, plain, 1)

	if _, err := Connect(ctx, f.options(t), WithBackends(nil)); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("WithBackends(nil): %v, want ErrInvalidRequest", err)
	}
}

// TestBackendsTrackKeepsAfterConnect: the configured AfterConnect still runs,
// and a connection it refuses is not recorded.
func TestBackendsTrackKeepsAfterConnect(t *testing.T) {
	refused := errors.New("refused")
	cfg := &pgconn.Config{AfterConnect: func(context.Context, *pgconn.PgConn) error { return refused }}
	b := &Backends{}
	b.Track(cfg)
	if err := cfg.AfterConnect(t.Context(), nil); !errors.Is(err, refused) {
		t.Errorf("AfterConnect = %v, want the configured one's error", err)
	}
	if len(b.conns) != 0 {
		t.Error("a refused connection was recorded")
	}
}
