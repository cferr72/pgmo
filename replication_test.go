package pgmo_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// An LSN reads and prints in the server's form, and Sub is pg_wal_lsn_diff.
func TestLSN(t *testing.T) {
	for _, tc := range []struct {
		text string
		lsn  pgmo.LSN
	}{
		{"0/0", 0},
		{"16/B374D848", 0x16_B374D848},
		{"0/1", 1},
		{"FFFFFFFF/FFFFFFFF", ^pgmo.LSN(0)},
	} {
		got, err := pgmo.ParseLSN(tc.text)
		if err != nil || got != tc.lsn {
			t.Errorf("ParseLSN(%q) = %v, %v, want %v", tc.text, got, err, tc.lsn)
		}
		if s := tc.lsn.String(); s != tc.text {
			t.Errorf("%d.String() = %q, want %q", uint64(tc.lsn), s, tc.text)
		}
	}
	// The low half may come zero-padded (PostgreSQL 19's form).
	if got, err := pgmo.ParseLSN("0/00000010"); err != nil || got != 16 {
		t.Errorf("ParseLSN(0/00000010) = %v, %v", got, err)
	}
	for _, bad := range []string{"", "16", "16/", "/1", "G/1", "1/100000000", "1/2/3"} {
		if _, err := pgmo.ParseLSN(bad); !errors.Is(err, pgmo.ErrInvalidRequest) {
			t.Errorf("ParseLSN(%q): %v, want ErrInvalidRequest", bad, err)
		}
	}
	if d := pgmo.LSN(0x2_00000000).Sub(0x1_FFFFFFF0); d != 16 {
		t.Errorf("Sub = %d, want 16", d)
	}
	if d := pgmo.LSN(1).Sub(17); d != -16 {
		t.Errorf("Sub = %d, want -16", d)
	}
}

// RecoveryStatus fills every field, a primary's and a standby's; a NULL
// position is 0 and ReplayDelay is the standby's alone.
func TestRecoveryStatus(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	recoveryTypes := types(one(pgtype.BoolOID), txt(5), tz(1), txt(1), one(pgtype.BoolOID), txt(1), one(pgtype.Int4OID), txt(1), one(pgtype.Int4OID), tz(2))
	f := pgmotest.New(t)
	f.On("pg_is_in_recovery", rowsOf(recoveryTypes,
		[]any{false, "2/D75D33C0", "2/D75D3400", "2/D75D33C0", nil, nil, nil, "", false, nil, int32(0), nil, int32(0), nil, t0}))
	got, err := f.Server().RecoveryStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if *got != (pgmo.RecoveryStatus{CurrentLSN: 0x2_D75D33C0, InsertLSN: 0x2_D75D3400, FlushLSN: 0x2_D75D33C0, SampledAt: t0}) {
		t.Errorf("primary = %+v", *got)
	}
	if d := got.ReplayDelay(); d != 0 {
		t.Errorf("primary ReplayDelay = %v", d)
	}

	f = pgmotest.New(t)
	f.On("pg_is_in_recovery", rowsOf(recoveryTypes,
		[]any{true, "1/10", nil, nil, "1/20", "1/10", t0.Add(-3 * time.Second), "paused",
			true, "1/8", int32(2), "1/18", int32(3), t0.Add(-time.Second), t0}))
	got, err = f.Server().RecoveryStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := pgmo.RecoveryStatus{InRecovery: true, CurrentLSN: 0x1_00000010, ReceiveLSN: 0x1_00000020, ReplayLSN: 0x1_00000010,
		LastReplayTime: t0.Add(-3 * time.Second), ReplayPauseState: "paused",
		PromoteTriggered: true, LastRecordLSN: 0x1_00000008, ReplayTimeline: 2, ReplayingLSN: 0x1_00000018, ReplayingTimeline: 3,
		ChunkStartTime: t0.Add(-time.Second), SampledAt: t0}
	if *got != want {
		t.Errorf("standby = %+v\nwant      %+v", *got, want)
	}
	if d := got.ReplayDelay(); d != 3*time.Second {
		t.Errorf("standby ReplayDelay = %v, want 3s", d)
	}
}

var walSenderTypes = types(one(pgtype.Int4OID), one(pgtype.OIDOID), txt(4), one(pgtype.Int4OID), tz(1), i8(1), txt(5),
	f8(3), one(pgtype.Int4OID), txt(1), tz(1), txt(1), one(pgtype.BoolOID), txt(1), tz(1))

func walSenderRow(t0 time.Time, pid int32, app string, writeLag, flushLag, replayLag any) []any {
	return []any{pid, uint32(10), "replicator", app, "10.0.0.2", app + ".lan", int32(5432), t0, int64(777), "streaming",
		"1/40", "1/30", "1/20", "1/10", writeLag, flushLag, replayLag, int32(1), "sync", t0.Add(time.Second), app + "_slot", false, "1/50", t0.Add(2 * time.Second)}
}

// WALSenders fills every field, joins the sender's slot, and a hidden row's
// withheld fields stay empty.
func TestWALSenders(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	f := pgmotest.New(t)
	f.On("pg_stat_replication", rowsOf(walSenderTypes,
		walSenderRow(t0, 100, "standby1", 1.5, 2.0, 3.0),
		[]any{int32(101), uint32(10), "replicator", "standby2", "", "", int32(0), t0, int64(0), "",
			nil, nil, nil, nil, nil, nil, nil, int32(0), "", nil, "", true, "1/50", t0.Add(2 * time.Second)}))
	got, err := f.Server().WALSenders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%d senders", len(got))
	}
	ms := time.Millisecond
	want := pgmo.WALSender{PID: 100, RoleOID: 10, Role: "replicator", ApplicationName: "standby1",
		ClientAddr: "10.0.0.2", ClientHostname: "standby1.lan", ClientPort: 5432, BackendStart: t0, BackendXmin: 777, State: "streaming",
		SentLSN: 0x1_00000040, WriteLSN: 0x1_00000030, FlushLSN: 0x1_00000020, ReplayLSN: 0x1_00000010,
		WriteLag: 1500 * time.Microsecond, FlushLag: 2 * ms, ReplayLag: 3 * ms,
		WriteLagValid: true, FlushLagValid: true, ReplayLagValid: true, SyncPriority: 1, SyncState: "sync",
		ReplyTime: t0.Add(time.Second), SlotName: "standby1_slot", CurrentLSN: 0x1_00000050, SampledAt: t0.Add(2 * time.Second)}
	if *got[0] != want {
		t.Errorf("sender = %+v\nwant     %+v", *got[0], want)
	}
	if b := got[0].ReplayLagBytes(); b != 0x40 {
		t.Errorf("ReplayLagBytes = %d, want 64", b)
	}
	hidden := got[1]
	if !hidden.DetailsHidden || hidden.SentLSN != 0 || hidden.ReplayLSN != 0 || !hidden.ReplyTime.IsZero() || hidden.ReplayLagBytes() != 0 ||
		hidden.WriteLagValid || hidden.FlushLagValid || hidden.ReplayLagValid || hidden.WriteLag != 0 || hidden.FlushLag != 0 || hidden.ReplayLag != 0 {
		t.Errorf("hidden sender = %+v", *hidden)
	}
}

func TestWALSenderLagValidityTransitions(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	rows := [][]any{
		walSenderRow(t0, 100, "standby1", nil, nil, nil),
		walSenderRow(t0, 100, "standby1", 0.0, 0.001, 1.5),
		walSenderRow(t0, 100, "standby1", nil, 0.001, 2500.0),
		walSenderRow(t0, 100, "standby1", 0.001, nil, 0.0),
		walSenderRow(t0, 100, "standby1", 0.0, 1.5, nil),
		walSenderRow(t0, 100, "standby1", nil, nil, nil),
	}
	read := 0
	f := pgmotest.New(t)
	f.On("pg_stat_replication", func(q pgmotest.Query) pgmotest.Result {
		if read >= len(rows) {
			return rowsOf(walSenderTypes)(q)
		}
		row := rows[read]
		read++
		return rowsOf(walSenderTypes, row)(q)
	})
	s := f.Server()
	check := func(want pgmo.WALSender) {
		t.Helper()
		got, err := s.WALSenders(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 {
			t.Fatalf("WALSenders returned %d rows, want 1", len(got))
		}
		w := got[0]
		if w.WriteLag != want.WriteLag || w.FlushLag != want.FlushLag || w.ReplayLag != want.ReplayLag ||
			w.WriteLagValid != want.WriteLagValid || w.FlushLagValid != want.FlushLagValid || w.ReplayLagValid != want.ReplayLagValid {
			t.Errorf("lags = (%v,%t) (%v,%t) (%v,%t), want (%v,%t) (%v,%t) (%v,%t)",
				w.WriteLag, w.WriteLagValid, w.FlushLag, w.FlushLagValid, w.ReplayLag, w.ReplayLagValid,
				want.WriteLag, want.WriteLagValid, want.FlushLag, want.FlushLagValid, want.ReplayLag, want.ReplayLagValid)
		}
	}
	check(pgmo.WALSender{}) // Idle: all SQL NULL, preserving zero duration defaults.
	check(pgmo.WALSender{WriteLagValid: true, FlushLag: time.Microsecond, FlushLagValid: true,
		ReplayLag: 1500 * time.Microsecond, ReplayLagValid: true}) // Active: measured zero, microsecond and millisecond values.
	check(pgmo.WALSender{FlushLag: time.Microsecond, FlushLagValid: true,
		ReplayLag: 2500 * time.Millisecond, ReplayLagValid: true}) // Independent NULL and a positive duration.
	check(pgmo.WALSender{WriteLag: time.Microsecond, WriteLagValid: true, ReplayLagValid: true})       // Flush only is NULL.
	check(pgmo.WALSender{WriteLagValid: true, FlushLag: 1500 * time.Microsecond, FlushLagValid: true}) // Replay only is NULL.
	check(pgmo.WALSender{})                                                                            // Active-to-idle clears prior values instead of retaining stale durations.
}

var replicationSlotTypes = types(txt(3), one(pgtype.OIDOID), txt(1), one(pgtype.BoolOID), one(pgtype.BoolOID), one(pgtype.Int4OID),
	i8(2), txt(3), i8(1), one(pgtype.BoolOID), txt(1), tz(1), one(pgtype.BoolOID), txt(1), one(pgtype.BoolOID), one(pgtype.BoolOID), txt(1), tz(1))

// ReplicationSlots fills every field; ReplicationSlotByName matches the
// name exactly through $1, answers ErrNotFound for none, and refuses an
// empty name before sending anything.
func TestReplicationSlots(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	logical := []any{"sub_slot", "logical", "pgoutput", uint32(16385), "app", false, true, int32(200), int64(0), int64(900),
		"1/10", "1/30", "extended", int64(1 << 20), true, "1/08", t0, true, "rows_removed", true, false, "1/50", t0.Add(time.Second)}
	physical := []any{"standby_slot", "physical", "", uint32(0), "", true, false, int32(0), int64(800), int64(0),
		nil, nil, "", int64(-1), false, nil, nil, false, "", false, false, "1/50", t0.Add(time.Second)}
	f := pgmotest.New(t)
	f.On("pg_replication_slots", func(q pgmotest.Query) pgmotest.Result {
		if strings.Contains(q.Text, "$1") {
			if q.Arg(0) == "sub_slot" {
				return rowsOf(replicationSlotTypes, logical)(q)
			}
			return rowsOf(replicationSlotTypes)(q)
		}
		return rowsOf(replicationSlotTypes, logical, physical)(q)
	})
	s := f.Server()
	got, err := s.ReplicationSlots(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("%d slots", len(got))
	}
	var sent string
	for _, query := range f.Queries() {
		if strings.Contains(query.Text, "pg_replication_slots") {
			sent = query.Text
			break
		}
	}
	if !strings.Contains(sent, "r.safe_wal_size") || strings.Contains(sent, "COALESCE(r.safe_wal_size") {
		t.Errorf("safe_wal_size query should preserve SQL NULL: %s", sent)
	}
	want := pgmo.ReplicationSlot{Name: "sub_slot", Type: "logical", Plugin: "pgoutput", DatabaseOID: 16385, Database: "app",
		Active: true, ActivePID: 200, CatalogXmin: 900, RestartLSN: 0x1_00000010, ConfirmedFlushLSN: 0x1_00000030,
		WALStatus: "extended", SafeWALSize: 1 << 20, SafeWALSizeValid: true, TwoPhase: true, TwoPhaseAt: 0x1_00000008, InactiveSince: t0,
		Conflicting: true, InvalidationReason: "rows_removed", Failover: true, CurrentLSN: 0x1_00000050, SampledAt: t0.Add(time.Second)}
	if *got[0] != want {
		t.Errorf("logical = %+v\nwant      %+v", *got[0], want)
	}
	if b := got[0].RetainedBytes(); b != 0x40 {
		t.Errorf("RetainedBytes = %d, want 64", b)
	}
	p := got[1]
	if p.Name != "standby_slot" || !p.Temporary || p.Xmin != 800 || p.RestartLSN != 0 || p.SafeWALSize != -1 || p.RetainedBytes() != 0 {
		t.Errorf("physical = %+v", *p)
	}

	byName, err := s.ReplicationSlotByName(t.Context(), "sub_slot")
	if err != nil || *byName != want {
		t.Errorf("ReplicationSlotByName = %+v, %v", byName, err)
	}
	if _, err := s.ReplicationSlotByName(t.Context(), "Sub_Slot"); !errors.Is(err, pgmo.ErrNotFound) {
		t.Errorf("ReplicationSlotByName(Sub_Slot): %v, want ErrNotFound", err)
	}
	n := len(f.Queries())
	if _, err := s.ReplicationSlotByName(t.Context(), ""); !errors.Is(err, pgmo.ErrInvalidRequest) {
		t.Errorf("ReplicationSlotByName(\"\"): %v, want ErrInvalidRequest", err)
	}
	if len(f.Queries()) != n {
		t.Errorf("an empty name sent %q", f.Queries()[n].Text)
	}
}

// Both slot APIs preserve the -1 SQL NULL sentinel while exposing whether
// PostgreSQL reported a signed safe_wal_size measurement.
func TestReplicationSlotSafeWALSizeValidity(t *testing.T) {
	cases := []struct {
		name       string
		value      any
		want       int64
		valid      bool
		status     string
		restartLSN any
	}{
		{name: "null unlimited retention", value: nil, want: -1, status: "reserved", restartLSN: "1/10"},
		{name: "negative", value: int64(-17), want: -17, valid: true, status: "extended", restartLSN: "1/10"},
		{name: "measured minus one", value: int64(-1), want: -1, valid: true, status: "unreserved", restartLSN: "1/10"},
		{name: "zero", value: int64(0), want: 0, valid: true, status: "reserved", restartLSN: "1/10"},
		{name: "positive", value: int64(23), want: 23, valid: true, status: "extended", restartLSN: "1/10"},
		{name: "lost slot null", value: nil, want: -1, status: "lost", restartLSN: "1/10"},
		{name: "missing restart lsn", value: nil, want: -1, status: "", restartLSN: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := []any{"safe_slot", "physical", "", uint32(0), "", false, false, int32(0), int64(0), int64(0),
				tc.restartLSN, nil, tc.status, tc.value, false, nil, nil, false, "", false, false, "1/50", time.Time{}}
			f := pgmotest.New(t)
			f.On("pg_replication_slots", func(q pgmotest.Query) pgmotest.Result {
				return rowsOf(replicationSlotTypes, row)(q)
			})
			s := f.Server()
			for _, read := range []struct {
				name string
				call func() (*pgmo.ReplicationSlot, error)
			}{
				{name: "list", call: func() (*pgmo.ReplicationSlot, error) {
					slots, err := s.ReplicationSlots(t.Context())
					if err != nil || len(slots) == 0 {
						return nil, err
					}
					return slots[0], nil
				}},
				{name: "by name", call: func() (*pgmo.ReplicationSlot, error) {
					return s.ReplicationSlotByName(t.Context(), "safe_slot")
				}},
			} {
				t.Run(read.name, func(t *testing.T) {
					slot, err := read.call()
					if err != nil {
						t.Fatal(err)
					}
					if slot.SafeWALSize != tc.want || slot.SafeWALSizeValid != tc.valid {
						t.Errorf("SafeWALSize = %d, valid %t; want %d, valid %t", slot.SafeWALSize, slot.SafeWALSizeValid, tc.want, tc.valid)
					}
					if tc.restartLSN == nil && (slot.RestartLSN != 0 || slot.RetainedBytes() != 0) {
						t.Errorf("missing restart LSN produced RestartLSN=%v RetainedBytes=%d", slot.RestartLSN, slot.RetainedBytes())
					}
				})
			}
		})
	}
}

// A release's missing slot columns are never named in its read.
func TestReplicationSlotsGatedColumns(t *testing.T) {
	for v, absent := range map[pgmo.ServerVersion][]string{
		pgmo.PostgreSQL15: {"two_phase_at", "inactive_since", "conflicting", "invalidation_reason", "failover", "synced"},
		pgmo.PostgreSQL16: {"two_phase_at", "inactive_since", "invalidation_reason", "failover", "synced"},
		pgmo.PostgreSQL17: {"two_phase_at"},
		pgmo.PostgreSQL18: nil,
	} {
		f := pgmotest.New(t)
		f.Version = v
		f.On("pg_replication_slots", rowsOf(replicationSlotTypes))
		if _, err := f.Server().ReplicationSlots(t.Context()); err != nil {
			t.Fatal(err)
		}
		sent := f.Queries()[len(f.Queries())-1].Text
		for _, col := range absent {
			if strings.Contains(sent, "r."+col) {
				t.Errorf("%s: read names r.%s", v, col)
			}
		}
		if v == pgmo.PostgreSQL18 && !strings.Contains(sent, "r.two_phase_at") {
			t.Errorf("18: read lacks r.two_phase_at")
		}
	}
}

// WALReceiver is nil without error when no receiver runs, and fills every
// field when one does.
func TestWALReceiver(t *testing.T) {
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.Local)
	receiverTypes := types(one(pgtype.Int4OID), txt(2), one(pgtype.Int4OID), txt(2), one(pgtype.Int4OID), tz(2), txt(1), tz(1),
		txt(2), one(pgtype.Int4OID), txt(1), one(pgtype.BoolOID), tz(1))
	f := pgmotest.New(t)
	f.On("pg_stat_wal_receiver", rowsOf(receiverTypes))
	got, err := f.Server().WALReceiver(t.Context())
	if got != nil || err != nil {
		t.Errorf("no receiver: %+v, %v", got, err)
	}

	f = pgmotest.New(t)
	f.On("pg_stat_wal_receiver", rowsOf(receiverTypes,
		[]any{int32(300), "streaming", "1/0", int32(1), "1/30", "1/20", int32(2), t0, t0.Add(time.Millisecond), "1/40", t0,
			"standby1_slot", "primary.lan", int32(5432), "user=replicator password=******** host=primary.lan", false, t0.Add(time.Second)}))
	got, err = f.Server().WALReceiver(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := pgmo.WALReceiver{PID: 300, Status: "streaming", ReceiveStartLSN: 0x1_00000000, ReceiveStartTimeline: 1,
		WrittenLSN: 0x1_00000030, FlushedLSN: 0x1_00000020, ReceivedTimeline: 2,
		LastMessageSendTime: t0, LastMessageReceiptTime: t0.Add(time.Millisecond), LatestEndLSN: 0x1_00000040, LatestEndTime: t0,
		SlotName: "standby1_slot", SenderHost: "primary.lan", SenderPort: 5432,
		ConnInfo: "user=replicator password=******** host=primary.lan", SampledAt: t0.Add(time.Second)}
	if *got != want {
		t.Errorf("receiver = %+v\nwant       %+v", *got, want)
	}
}
