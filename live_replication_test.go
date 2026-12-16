//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo/pgsql"
)

// errReplRollback rolls the plain-role transaction back.
var errReplRollback = errors.New("rollback")

// TestLiveReplication reads a primary's physical replication state: its WAL
// positions, a temporary physical slot reserving WAL held by a session of
// its own, and a logical pgoutput slot no one uses. The lab has no standby,
// so the standby half (InRecovery, WALReceiver's row, WALSenders' rows) is
// covered by the offline tests alone. P14.1.
func TestLiveReplication(t *testing.T) {
	admin, ctx, done := liveDB(t)
	t.Cleanup(done)
	stamp := time.Now().UnixNano()
	physical := fmt.Sprintf("pgmo_live_repl_phys_%d", stamp)
	logical := fmt.Sprintf("pgmo_live_repl_logical_%d", stamp)

	// The temporary slot lives as long as its session, which holds it.
	holder, err := pgx.Connect(ctx, *liveConnString)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { holder.Close(context.Background()) })
	if _, err := holder.Exec(ctx, "SELECT pg_catalog.pg_create_physical_replication_slot($1, true, true)", physical); err != nil {
		t.Fatal(err)
	}
	var holderPID int
	if err := holder.QueryRow(ctx, "SELECT pg_catalog.pg_backend_pid()").Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "SELECT pg_catalog.pg_create_logical_replication_slot($1, 'pgoutput')", logical); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "SELECT pg_catalog.pg_drop_replication_slot($1)", logical); err != nil {
			t.Errorf("drop slot: %v", err)
		}
	})

	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, ApplicationName: "pgmo - live replication"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	rec, err := s.RecoveryStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rec.InRecovery || rec.CurrentLSN == 0 || rec.InsertLSN < rec.CurrentLSN || rec.FlushLSN == 0 ||
		rec.ReceiveLSN != 0 || rec.ReplayLSN != 0 || !rec.LastReplayTime.IsZero() || rec.ReplayPauseState != "" || rec.ReplayDelay() != 0 {
		t.Errorf("RecoveryStatus = %+v: want a primary's", *rec)
	}

	slots, err := s.ReplicationSlots(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.IsSortedFunc(slots, func(a, b *ReplicationSlot) int { return strings.Compare(a.Name, b.Name) }) {
		t.Errorf("slots not in name order")
	}
	i := slices.IndexFunc(slots, func(r *ReplicationSlot) bool { return r.Name == physical })
	if i < 0 {
		t.Fatalf("no slot %q among %d", physical, len(slots))
	}
	p := slots[i]
	if p.Type != "physical" || p.Plugin != "" || p.DatabaseOID != 0 || !p.Temporary || !p.Active || p.ActivePID != holderPID ||
		p.RestartLSN == 0 || p.RestartLSN > p.CurrentLSN || p.WALStatus != "reserved" || p.ConfirmedFlushLSN != 0 ||
		p.Conflicting || p.InvalidationReason != "" || p.RetainedBytes() < 0 {
		t.Errorf("physical slot = %+v (holder %d)", *p, holderPID)
	}

	l, err := s.ReplicationSlotByName(ctx, logical)
	if err != nil {
		t.Fatal(err)
	}
	if l.Type != "logical" || l.Plugin != "pgoutput" || l.Database != s.CurrentDatabase() || l.DatabaseOID == 0 ||
		l.Temporary || l.Active || l.ActivePID != 0 || l.CatalogXmin == 0 || l.RestartLSN == 0 || l.ConfirmedFlushLSN == 0 ||
		l.WALStatus != "reserved" || l.CurrentLSN < l.ConfirmedFlushLSN || l.TwoPhase {
		t.Errorf("logical slot = %+v", *l)
	}
	if hasColumnSince(int(s.Version()), PostgreSQL17) == l.InactiveSince.IsZero() {
		t.Errorf("%s: InactiveSince = %v for a released slot", s.Version(), l.InactiveSince)
	}

	senders, err := s.WALSenders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range senders {
		if w.PID == 0 || w.CurrentLSN == 0 || w.SampledAt.IsZero() {
			t.Errorf("sender = %+v", *w)
		}
	}
	if w, err := s.WALReceiver(ctx); err != nil || w != nil {
		t.Errorf("WALReceiver on a primary = %+v, %v; want nil, nil", w, err)
	}

	// A role without pg_read_all_stats still reads the slots in full and
	// the primary's positions.
	err = s.InTransaction(ctx, func(ctx context.Context) error {
		plain := fmt.Sprintf("pgmo_live_repl_plain_%d", stamp)
		if _, err := s.on(ctx).Exec(ctx, "CREATE ROLE "+pgsql.QuoteIdent(plain)+" NOLOGIN; SET LOCAL ROLE "+pgsql.QuoteIdent(plain)); err != nil {
			return err
		}
		if _, err := s.RecoveryStatus(ctx); err != nil {
			return err
		}
		if _, err := s.WALSenders(ctx); err != nil {
			return err
		}
		if _, err := s.WALReceiver(ctx); err != nil {
			return err
		}
		r, err := s.ReplicationSlotByName(ctx, physical)
		if err == nil && r.ActivePID != holderPID {
			err = fmt.Errorf("plain role: slot %+v", *r)
		}
		if err == nil {
			err = errReplRollback
		}
		return err
	})
	if err != errReplRollback {
		t.Errorf("as a plain role: %v", err)
	}
}
