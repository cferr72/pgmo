//go:build livedb

package pgmo

import (
	"context"
	"testing"
	"time"
)

// TestLiveLateCancelSparesTheNextStatement cancels short statements at about
// the moment they end, on one session, and checks a cancel request that
// came too late never reaches the statement after.
func TestLiveLateCancelSparesTheNextStatement(t *testing.T) {
	_, ctx, done := liveDB(t)
	defer done()
	s, err := Connect(ctx, ConnectionOptions{
		ConnString: *liveConnString + " pool_max_conns=1", ApplicationName: "pgmo - live late cancel",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	conn, err := s.OpenSession(ctx, "", SessionHandlers{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(context.Background()) })
	finished := 0
	for i := range 40 {
		cctx, cancel := context.WithTimeout(ctx, time.Duration(2+i%20)*time.Millisecond)
		_, err := conn.Exec(cctx, `SELECT pg_catalog.pg_sleep(0.02)`)
		cancel()
		switch {
		case err == nil:
			finished++
		case !IsQueryCanceled(err):
			t.Fatalf("round %d: %v", i, err)
		}
		if _, err := conn.Exec(ctx, `SELECT pg_catalog.pg_sleep(0.01)`); err != nil {
			t.Fatalf("round %d: the next statement: %v", i, err)
		}
	}
	t.Logf("%d of 40 statements finished before their cancel", finished)
}
