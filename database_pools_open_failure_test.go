package pgmo

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// waitSignalContext signals the first time its Done channel is asked for.
// lease does so only once it has found another statement's open in progress,
// so a test knows the statement waits on that open without sleeping.
type waitSignalContext struct {
	context.Context
	waiting chan<- struct{}
	asked   atomic.Bool
}

func (c *waitSignalContext) Done() <-chan struct{} {
	if c.asked.CompareAndSwap(false, true) {
		c.waiting <- struct{}{}
	}
	return c.Context.Done()
}

// recv fails the test rather than hang when nothing arrives on c.
func recv[T any](t *testing.T, c <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// openWithWaiters starts a statement whose open blocks, then waiters more on
// the same database, and returns once all of them wait on that open. Each
// statement's error arrives on the channels.
func openWithWaiters(t *testing.T, s *Server, ctx context.Context, opening <-chan struct{}, waiters int) (first, rest <-chan error) {
	t.Helper()
	lease := func(ctx context.Context, errc chan<- error) {
		_, done, err := s.lease(ctx, "a")
		if err == nil {
			done()
		}
		errc <- err
	}
	firstc, restc := make(chan error, 1), make(chan error, waiters)
	go lease(ctx, firstc)
	recv(t, opening, "the first open")
	waiting := make(chan struct{}, waiters)
	for range waiters {
		go lease(&waitSignalContext{Context: context.Background(), waiting: waiting}, restc)
	}
	for range waiters {
		recv(t, waiting, "a statement to wait on the open")
	}
	return firstc, restc
}

// TestAFailedOpenIsSharedByItsWaiters: statements waiting on an open that
// fails get its error rather than each opening again in turn; the failure is
// not cached, so a later statement opens afresh.
func TestAFailedOpenIsSharedByItsWaiters(t *testing.T) {
	const waiters = 5
	openErr := errors.New("no such tenant")
	opening, release := make(chan struct{}, 1), make(chan struct{})
	var calls atomic.Int32
	s := &Server{opts: serverOptions{maxPools: 2, opener: func(context.Context, string) (Querier, error) {
		if calls.Add(1) == 1 {
			opening <- struct{}{}
			<-release
		}
		return nil, openErr
	}}}
	first, rest := openWithWaiters(t, s, context.Background(), opening, waiters)
	close(release)
	if err := recv(t, first, "the first statement"); !errors.Is(err, openErr) {
		t.Errorf("the statement that opened: %v, want the opener's error", err)
	}
	for range waiters {
		if err := recv(t, rest, "a waiting statement"); !errors.Is(err, openErr) {
			t.Errorf("a waiting statement: %v, want the opener's error", err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("%d opens for %d concurrent statements, want 1", n, waiters+1)
	}
	if _, _, err := s.lease(context.Background(), "a"); !errors.Is(err, openErr) || calls.Load() != 2 {
		t.Errorf("a later statement: %v after %d opens, want a second open", err, calls.Load())
	}
}

// TestACancelledOpenIsRetriedByItsWaiters: when the open fails because the
// context of the statement that started it ended, the statements waiting on
// it do not inherit that: one of them opens again, for all.
func TestACancelledOpenIsRetriedByItsWaiters(t *testing.T) {
	const waiters = 5
	opening := make(chan struct{}, 1)
	var calls atomic.Int32
	s := &Server{opts: serverOptions{maxPools: 2, opener: func(ctx context.Context, _ string) (Querier, error) {
		if calls.Add(1) == 1 {
			opening <- struct{}{}
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return &blockingQuerier{}, nil
	}}}
	t.Cleanup(s.Close)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first, rest := openWithWaiters(t, s, ctx, opening, waiters)
	cancel()
	if err := recv(t, first, "the first statement"); !errors.Is(err, context.Canceled) {
		t.Errorf("the cancelled statement: %v, want context.Canceled", err)
	}
	for range waiters {
		if err := recv(t, rest, "a waiting statement"); err != nil {
			t.Errorf("a waiting statement: %v, want it to open again", err)
		}
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("%d opens, want 2: the cancelled one and one retry", n)
	}
}
