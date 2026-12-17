package apicheck

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo"
)

func connect(t *testing.T, env string) *pgmo.Server {
	t.Helper()
	dsn := os.Getenv(env)
	if dsn == "" {
		t.Skipf("%s is unset", env)
	}
	s, err := pgmo.Connect(t.Context(), pgmo.ConnectionOptions{ConnString: dsn, ApplicationName: "pg-replication-lab API validation"})
	if err != nil {
		t.Fatalf("connect %s: %v", env, err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestPrimaryReplicationAPIs(t *testing.T) {
	s := connect(t, "PGMO_PRIMARY_DSN")
	r, err := s.RecoveryStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if r.InRecovery || r.CurrentLSN == 0 {
		t.Fatalf("primary RecoveryStatus: %+v", r)
	}
	senders, err := s.WALSenders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(senders) == 0 {
		t.Fatal("primary reports no WAL senders")
	}
	found := false
	logicalSender := false
	for _, w := range senders {
		if w.ApplicationName == "standby1" {
			found = true
			if w.DetailsHidden {
				t.Errorf("admin sender details hidden: %+v", w)
			}
		}
		if strings.Contains(w.ApplicationName, "pg_recvlogical") {
			logicalSender = true
			if w.State != "streaming" {
				t.Errorf("logical sender state: %+v", w)
			}
		}
	}
	if !found {
		t.Errorf("standby1 absent from WALSenders: %+v", senders)
	}
	if os.Getenv("PGMO_EXPECT_LOGICAL_SENDER") != "" && !logicalSender {
		t.Errorf("active pg_recvlogical absent from WALSenders: %+v", senders)
	}
	if os.Getenv("PGMO_EXPECT_SYNC") != "" {
		synchronous := false
		for _, w := range senders {
			if w.ApplicationName == "standby1" && w.SyncState == "sync" {
				synchronous = true
			}
		}
		if !synchronous {
			t.Errorf("standby1 not reported synchronous: %+v", senders)
		}
	}
	slots, err := s.ReplicationSlots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range slots {
		if slot.Name == "standby1" && (!slot.Active || slot.Type != "physical" || slot.SafeWALSizeValid) {
			t.Errorf("physical slot: %+v", slot)
		}
		if slot.Name == "logical_probe" && (slot.Type != "logical" || slot.ConfirmedFlushLSN == 0 || slot.SafeWALSizeValid) {
			t.Errorf("logical slot: %+v", slot)
		}
	}
	if !containsSlot(slots, "standby1", "physical") || !containsSlot(slots, "logical_probe", "logical") {
		t.Fatalf("physical/logical slots missing: %+v", slots)
	}
	receiver, err := s.WALReceiver(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if receiver != nil {
		t.Fatalf("WALReceiver on a primary = %+v, want nil", receiver)
	}
}

// TestNegativeSafeWALSizeForDisposableSlot checks a live negative headroom
// measurement when pointed at a dedicated disposable PostgreSQL instance.
// Provisioning and WAL pressure are kept out of the shared replication lab.
func TestNegativeSafeWALSizeForDisposableSlot(t *testing.T) {
	dsn := os.Getenv("PGMO_NEGATIVE_SAFE_WAL_DSN")
	if dsn == "" {
		return
	}
	s, err := pgmo.Connect(t.Context(), pgmo.ConnectionOptions{ConnString: dsn, ApplicationName: "pgmo negative safe WAL size check"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	slot, err := s.ReplicationSlotByName(t.Context(), "c4a_safe_wal_probe")
	if err != nil {
		t.Fatal(err)
	}
	if slot.SafeWALSize >= 0 || !slot.SafeWALSizeValid || slot.WALStatus == "lost" {
		t.Fatalf("live slot has SafeWALSize=%d valid=%t WALStatus=%q; want negative, valid, and not lost", slot.SafeWALSize, slot.SafeWALSizeValid, slot.WALStatus)
	}

	slots, err := s.ReplicationSlots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, listed := range slots {
		if listed.Name == slot.Name {
			if listed.SafeWALSize != slot.SafeWALSize || !listed.SafeWALSizeValid {
				t.Fatalf("list returned SafeWALSize=%d valid=%t; by-name returned %d valid=%t", listed.SafeWALSize, listed.SafeWALSizeValid, slot.SafeWALSize, slot.SafeWALSizeValid)
			}
			return
		}
	}
	t.Fatalf("ReplicationSlots omitted %q", slot.Name)
}

func TestStandbyReplicationAPIs(t *testing.T) {
	s := connect(t, "PGMO_STANDBY_DSN")
	r, err := s.RecoveryStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !r.InRecovery || r.CurrentLSN == 0 || r.ReplayLSN == 0 {
		t.Fatalf("standby RecoveryStatus: %+v", r)
	}
	w, err := s.WALReceiver(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if w == nil || w.Status != "streaming" {
		t.Fatalf("standby WALReceiver: %+v", w)
	}
}

func TestRestrictedRoleMasking(t *testing.T) {
	s := connect(t, "PGMO_OBSERVER_DSN")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	senders, err := s.WALSenders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(senders) == 0 {
		t.Fatal("observer cannot see sender rows")
	}
	for _, w := range senders {
		t.Logf("restricted sender pid=%d app=%q slot=%q hidden=%t", w.PID, w.ApplicationName, w.SlotName, w.DetailsHidden)
		if !w.DetailsHidden {
			t.Errorf("sender should mark restricted details hidden: %+v", w)
		}
		if w.ReplayLSN != 0 || w.WriteLag != 0 || w.FlushLag != 0 || w.ReplayLag != 0 ||
			w.WriteLagValid || w.FlushLagValid || w.ReplayLagValid {
			t.Errorf("masked values are not empty or lag validity was exposed: %+v", w)
		}
	}
}

func TestWALSenderLagValidityForMonitor(t *testing.T) {
	monitor := connect(t, "PGMO_MONITOR_DSN")
	adminDSN := os.Getenv("PGMO_PRIMARY_DSN")
	if adminDSN == "" {
		t.Skip("PGMO_PRIMARY_DSN is unset")
	}
	admin, err := pgx.Connect(t.Context(), adminDSN)
	if err != nil {
		t.Fatalf("connect primary workload client: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })

	check := func(ctx context.Context) bool {
		t.Helper()
		senders, err := monitor.WALSenders(ctx)
		if err != nil {
			t.Fatalf("monitor WALSenders: %v", err)
		}
		for _, sender := range senders {
			if sender.ApplicationName != "standby1" {
				continue
			}
			if sender.DetailsHidden {
				t.Fatalf("pg_monitor sender details hidden: %+v", sender)
			}
			return sender.WriteLagValid || sender.FlushLagValid || sender.ReplayLagValid
		}
		t.Fatalf("standby1 absent from monitor WALSenders: %+v", senders)
		return false
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := admin.Exec(ctx, "INSERT INTO public.replication_probe(payload) VALUES ('lag-validity-probe')"); err != nil {
			t.Fatalf("write lag probe: %v", err)
		}
		if check(ctx) {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("valid lag measurement was not observed within the polling deadline")
		case <-ticker.C:
		}
	}
}

func TestDisconnectedStandby(t *testing.T) {
	if os.Getenv("PGMO_EXPECT_DISCONNECTED") == "" {
		t.Skip("run through ./lab.sh validate while the standby is stopped")
	}
	s := connect(t, "PGMO_PRIMARY_DSN")
	senders, err := s.WALSenders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(senders) != 0 {
		t.Fatalf("expected no senders after stopping the standby: %+v", senders)
	}
	slots, err := s.ReplicationSlots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, slot := range slots {
		if slot.Name == "standby1" && slot.Active {
			t.Errorf("disconnected physical slot remains active: %+v", slot)
		}
	}
	if !containsSlot(slots, "standby1", "physical") {
		t.Fatalf("physical slot missing while disconnected: %+v", slots)
	}
}

func TestPromotedServerAPIs(t *testing.T) {
	dsn := os.Getenv("PGMO_PROMOTED_DSN")
	if dsn == "" {
		t.Skip("run through ./lab.sh validate after promotion")
	}
	s := connect(t, "PGMO_PROMOTED_DSN")
	r, err := s.RecoveryStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if r.InRecovery || r.CurrentLSN == 0 {
		t.Fatalf("promoted RecoveryStatus: %+v", r)
	}
	if _, err := s.WALSenders(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReplicationSlots(t.Context()); err != nil {
		t.Fatal(err)
	}
	if receiver, err := s.WALReceiver(t.Context()); err != nil || receiver != nil {
		t.Fatalf("promoted WALReceiver = %+v, %v; want nil, nil", receiver, err)
	}
}

func containsSlot(slots []*pgmo.ReplicationSlot, name, kind string) bool {
	for _, slot := range slots {
		if slot.Name == name && slot.Type == kind {
			return true
		}
	}
	return false
}
