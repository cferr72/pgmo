package pgmo_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// The signals (activity.go, P6.1): a PID binds as $1, the wait as whole
// milliseconds in $2. Nothing in them is a name, so there is nothing to quote.
// RotateLogFile (server_log.go, P6.4) signals the logging collector.
func TestScriptActivityWrites(t *testing.T) {
	f := pgmotest.New(t)
	s := f.Server()

	runScriptCases(t, f, []scriptCase{
		{"cancel", func(ctx context.Context) error {
			ok, err := s.CancelBackend(ctx, 4242)
			if ok {
				t.Error("CancelBackend under WithScript reported a signal sent")
			}
			return err
		}, `SELECT pg_catalog.pg_cancel_backend(4242)`},
		{"terminate", func(ctx context.Context) error {
			_, err := s.TerminateBackend(ctx, 4242, 0)
			return err
		}, `SELECT pg_catalog.pg_terminate_backend(4242, 0)`},
		{"terminate and wait", func(ctx context.Context) error {
			ok, err := s.TerminateBackend(ctx, 4242, 2500*time.Millisecond)
			if ok {
				t.Error("TerminateBackend under WithScript reported a signal sent")
			}
			return err
		}, `SELECT pg_catalog.pg_terminate_backend(4242, 2500)`},
		{"rotate the log file", func(ctx context.Context) error {
			ok, err := s.RotateLogFile(ctx)
			if ok {
				t.Error("RotateLogFile under WithScript reported a rotation")
			}
			return err
		}, `SELECT pg_catalog.pg_rotate_logfile()`},
	})
}

// A PID that cannot be one and a negative wait are refused before anything
// is sent, scripting or not.
func TestSignalRefusals(t *testing.T) {
	f := pgmotest.New(t)
	s := f.Server()
	for name, call := range map[string]func(context.Context) error{
		"cancel 0":         func(ctx context.Context) error { _, err := s.CancelBackend(ctx, 0); return err },
		"terminate -1":     func(ctx context.Context) error { _, err := s.TerminateBackend(ctx, -1, 0); return err },
		"negative wait":    func(ctx context.Context) error { _, err := s.TerminateBackend(ctx, 1, -time.Second); return err },
		"session by PID 0": func(ctx context.Context) error { _, err := s.SessionByPID(ctx, 0); return err },
		"blocked PID 0":    func(ctx context.Context) error { _, err := s.BlockedBackends(ctx, []int{4, 0}); return err },
		"unknown scope":    func(ctx context.Context) error { _, err := s.Sessions(ctx, pgmo.SessionScope(9)); return err },
	} {
		before := len(f.Queries())
		if err := call(t.Context()); !errors.Is(err, pgmo.ErrInvalidRequest) {
			t.Errorf("%s: %v, want ErrInvalidRequest", name, err)
		}
		if q := f.Queries()[before:]; len(q) != 0 {
			t.Errorf("%s: sent %v", name, q)
		}
	}
}
