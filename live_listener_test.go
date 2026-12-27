//go:build livedb

package pgmo

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// TestLiveListener listens on -livedb: a notification sent by another session
// arrives while the listener is idle, one on a dropped channel does not, and
// pg_terminate_backend is reported as the loss it is.
func TestLiveListener(t *testing.T) {
	_, ctx, done := liveDBTimeout(t, time.Minute)
	t.Cleanup(done)
	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	got := make(chan string, 8)
	l, err := s.OpenListener(ctx, "", func(n *pgconn.Notification) { got <- n.Channel + " " + n.Payload })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(l.Close)
	if err := l.Listen(ctx, "pgmo_test_One", "pgmo_test_two"); err != nil {
		t.Fatal(err)
	}
	send := func(channel, payload string) {
		t.Helper()
		if _, err := s.Pool().Exec(ctx, "SELECT pg_catalog.pg_notify($1, $2)", channel, payload); err != nil {
			t.Fatal(err)
		}
	}
	send("pgmo_test_One", "a")
	receive(t, got, "pgmo_test_One a")
	start := time.Now()
	if err := l.Unlisten(ctx, "pgmo_test_One"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("UNLISTEN took %v", d)
	}
	send("pgmo_test_One", "dropped")
	send("pgmo_test_two", "b")
	receive(t, got, "pgmo_test_two b")

	if _, err := s.Pool().Exec(context.WithoutCancel(ctx), "SELECT pg_catalog.pg_terminate_backend($1)", l.PID()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-l.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the loss was not noticed")
	}
	if pe, ok := AsPgError(l.Err()); !ok || pe.Code != "57P01" {
		t.Errorf("Err() = %v, want 57P01", l.Err())
	}
}
