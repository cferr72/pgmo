package pgmotest

import (
	"context"
	"testing"
)

// TestReopenOvertakesTheClose: a Server closes an evicted database's Querier
// outside its lock, so the database can be opened again before the old
// handle is closed. Closing the old handle must not close the new one
// (TestDatabasePoolsUnderConcurrency failed with "closed pool" when the
// opener returned the shared Fake).
func TestReopenOvertakesTheClose(t *testing.T) {
	f := New(t)
	f.Database("a").On("SELECT", Rows([]any{"in a"}))
	ctx := context.Background()
	old, _ := f.open(ctx, "a")
	cur, _ := f.open(ctx, "a")
	old.(*handle).Close()
	a := f.Database("a")
	if a.Closed() {
		t.Error("closing the evicted handle closed the database's Fake")
	}
	var s string
	if err := cur.QueryRow(ctx, "SELECT").Scan(&s); err != nil || s != "in a" {
		t.Errorf("the current handle answered %q, %v", s, err)
	}
	if err := old.QueryRow(ctx, "SELECT").Scan(&s); err != errClosed {
		t.Errorf("the closed handle: err = %v, want %v", err, errClosed)
	}
	cur.(*handle).Close()
	cur.(*handle).Close() // twice is once
	if !a.Closed() || a.Opens() != 2 {
		t.Errorf("after both closes: closed %v, opens %d; want true, 2", a.Closed(), a.Opens())
	}
}
