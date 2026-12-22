package pgmo

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// askedContext closes asked when its Done channel is first asked for, which
// lease does only to wait on another statement's open.
type askedContext struct {
	context.Context
	asked chan struct{}
	once  atomic.Bool
}

func (c *askedContext) Done() <-chan struct{} {
	if c.once.CompareAndSwap(false, true) {
		close(c.asked)
	}
	return c.Context.Done()
}

// TestAPanickingOpenerLeavesNoEntry: a DatabaseOpener's panic reaches its
// caller, and once recovered there the database can still be opened, by a
// statement already waiting as by a later one.
func TestAPanickingOpenerLeavesNoEntry(t *testing.T) {
	opening, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	s := &Server{opts: serverOptions{maxPools: 2, opener: func(context.Context, string) (Querier, error) {
		if calls.Add(1) == 1 {
			close(opening)
			<-release
			panic("opener")
		}
		return &blockingQuerier{}, nil
	}}}
	t.Cleanup(s.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	recovered := make(chan any, 1)
	go func() {
		defer func() { recovered <- recover() }()
		s.lease(ctx, "a")
	}()
	<-opening
	waiter := &askedContext{Context: ctx, asked: make(chan struct{})}
	errc := make(chan error, 1)
	lease := func(ctx context.Context) error {
		_, done, err := s.lease(ctx, "a")
		if err == nil {
			done()
		}
		return err
	}
	go func() { errc <- lease(waiter) }()
	<-waiter.asked
	close(release)

	if r := <-recovered; r != "opener" {
		t.Errorf("recovered %v, want the opener's panic", r)
	}
	if err := <-errc; err != nil {
		t.Errorf("a statement waiting on the open: %v", err)
	}
	if err := lease(ctx); err != nil {
		t.Errorf("a later statement: %v", err)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("%d opens, want 2: the one that panicked and one more", n)
	}
}
