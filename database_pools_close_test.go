package pgmo

import (
	"context"
	"errors"
	"testing"
	"time"
)

// closeFuncQuerier runs a func when it is closed.
type closeFuncQuerier struct {
	Querier // nil: no statement is sent
	close   func()
}

func (q closeFuncQuerier) Close() { q.close() }

// TestAnOpenEndingAfterCloseReleasesOutsideTheLock: an open still in flight
// when the Server is closed closes its own Querier, once, without holding
// Server.mu: a Close that is slow, or uses the Server, blocks nobody.
func TestAnOpenEndingAfterCloseReleasesOutsideTheLock(t *testing.T) {
	opening, release := make(chan struct{}), make(chan struct{})
	closed := make(chan bool, 2) // whether Server.mu was free, per Close
	var s *Server
	s = &Server{opts: serverOptions{maxPools: 2, opener: func(context.Context, string) (Querier, error) {
		close(opening)
		<-release
		return closeFuncQuerier{close: func() {
			free := s.mu.TryLock()
			if free {
				s.mu.Unlock()
			}
			closed <- free
		}}, nil
	}}}
	errc := make(chan error, 1)
	go func() {
		_, _, err := s.lease(context.Background(), "a")
		errc <- err
	}()
	<-opening
	s.Close()
	close(release)
	select {
	case err := <-errc:
		if !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("the statement that opened: %v, want ErrInvalidRequest", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the statement that opened did not return")
	}
	if len(closed) != 1 {
		t.Fatalf("the Querier was closed %d times, want once", len(closed))
	}
	if !<-closed {
		t.Error("the Querier was closed under Server.mu")
	}
}
