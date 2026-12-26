package pgmo

// replication.go is physical replication as the cluster reports it, read
// only: where this server is in the WAL and whether it is a standby
// (Server.RecoveryStatus), the WAL senders streaming to its standbys and
// their lag (pg_stat_replication, Server.WALSenders), its replication slots
// (pg_replication_slots, Server.ReplicationSlots, ReplicationSlotByName), and
// on a standby the WAL receiver streaming from its primary
// (pg_stat_wal_receiver, Server.WALReceiver). Logical replication's
// publications and subscriptions are P14.2's. P14.1.
//
// Every read is one round trip returning the server's view at that moment
// (SampledAt), and each row carries the server's own WAL position at the same
// moment (CurrentLSN), so a byte lag is the difference of two positions read
// together, never of two reads. Every view here is cluster-wide: it lists
// the same whichever database the Server is connected to.
//
// What a role may see: pg_replication_slots is readable by any role.
// pg_stat_replication and pg_stat_wal_receiver show a role without the
// privileges of pg_read_all_stats (a superuser has them) the process id
// alone; DetailsHidden is then set and the fields the server withheld are
// empty. pg_stat_replication and pg_stat_wal_receiver have the same columns
// on 15–18 (stableColumns); pg_replication_slots grows on 16, 17 and 18
// (version_gate_inventory_test.go), and a field a release lacks is zero there.

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// LSN is a write-ahead log position (pg_lsn): a byte offset into the WAL
// stream. 0 is InvalidXLogRecPtr, which pgmo also uses for a position the
// server did not report (NULL).
type LSN uint64

// String is the server's text form, the high and low 32 bits in hex:
// "16/B374D848".
func (l LSN) String() string {
	return fmt.Sprintf("%X/%X", uint32(l>>32), uint32(l))
}

// Sub is l - o in bytes, what pg_wal_lsn_diff(l, o) answers: how far o is
// behind l (negative when o is ahead).
func (l LSN) Sub(o LSN) int64 { return int64(l - o) }

// ParseLSN reads a pg_lsn's text form ("16/B374D848").
func ParseLSN(s string) (LSN, error) {
	l, ok := parseLSN(s)
	if !ok {
		return 0, invalidf("pgmo: parse LSN %q: not of the form XXX/XXX", s)
	}
	return l, nil
}

func parseLSN(s string) (LSN, bool) {
	hi, lo, ok := strings.Cut(s, "/")
	if !ok {
		return 0, false
	}
	h, err1 := strconv.ParseUint(hi, 16, 32)
	l, err2 := strconv.ParseUint(lo, 16, 32)
	return LSN(h<<32 | l), err1 == nil && err2 == nil
}

// ScanText implements pgtype.TextScanner, so a pg_lsn column cast to text
// scans straight into an LSN; NULL is 0.
func (l *LSN) ScanText(v pgtype.Text) error {
	if !v.Valid {
		*l = 0
		return nil
	}
	n, ok := parseLSN(v.String)
	if !ok {
		return invalidf("malformed pg_lsn %q", v.String)
	}
	*l = n
	return nil
}

// currentLSN is the server's WAL position: on a primary what it has
// written (pg_current_wal_lsn), on a standby what it has replayed
// (pg_current_wal_lsn fails during recovery; the CASE never calls it there).
const currentLSN = `(CASE WHEN pg_catalog.pg_is_in_recovery() THEN pg_catalog.pg_last_wal_replay_lsn() ELSE pg_catalog.pg_current_wal_lsn() END)::pg_catalog.text`

// RecoveryStatus is whether the server is a standby, and where it is in the
// WAL.
type RecoveryStatus struct {
	// InRecovery reports a standby, or a server still replaying WAL after a
	// crash or a restore (pg_is_in_recovery).
	InRecovery bool

	// CurrentLSN is the server's WAL position, as every row of this file
	// reports it: on a primary InsertLSN's written part (pg_current_wal_lsn),
	// on a standby ReplayLSN.
	CurrentLSN LSN

	// InsertLSN is where the next WAL record will go and FlushLSN how far
	// the WAL is durably on disk (pg_current_wal_insert_lsn,
	// pg_current_wal_flush_lsn). A primary's; 0 on a standby.
	InsertLSN, FlushLSN LSN

	// ReceiveLSN is how far a standby's WAL receiver has received and
	// flushed WAL (0 when none has run since startup, as on a standby
	// restoring from an archive), ReplayLSN how far recovery has replayed
	// it (pg_last_wal_receive_lsn, pg_last_wal_replay_lsn). 0 on a primary.
	ReceiveLSN, ReplayLSN LSN

	// LastReplayTime is the commit time of the last transaction replayed
	// (pg_last_xact_replay_timestamp); zero on a primary, and on a standby
	// that has replayed none since startup.
	LastReplayTime time.Time

	// ReplayPauseState is "not paused", "pause requested" or "paused"
	// (pg_get_wal_replay_pause_state) on a standby, "" on a primary.
	ReplayPauseState string

	// The rest but SampledAt is pg_stat_recovery's, on a standby of 19 or
	// later; zero otherwise, and for a role without pg_read_all_stats
	// (ReplayTimeline 0 tells). PromoteTriggered reports a promotion asked for and not yet
	// done.
	PromoteTriggered bool

	// LastRecordLSN is where the last record replayed starts (it ends at
	// ReplayLSN) and ReplayTimeline the timeline it is on; ReplayingLSN is
	// the end of the record being replayed now, ReplayLSN when none is, and
	// ReplayingTimeline its timeline.
	LastRecordLSN     LSN
	ReplayTimeline    int32
	ReplayingLSN      LSN
	ReplayingTimeline int32

	// ChunkStartTime is when replay was last seen to have caught up with the
	// WAL streamed so far: zero when none has been.
	ChunkStartTime time.Time

	// SampledAt is the server's time of the read.
	SampledAt time.Time
}

// ReplayDelay is how long ago the last replayed transaction committed on
// the primary, as of SampledAt: a standby's replay lag in time — which also
// grows while the primary commits nothing. 0 on a primary, or with no
// LastReplayTime.
func (r *RecoveryStatus) ReplayDelay() time.Duration {
	if !r.InRecovery || r.LastReplayTime.IsZero() {
		return 0
	}
	return r.SampledAt.Sub(r.LastReplayTime)
}

// recoveryStatusSelect is RecoveryStatus' read on server num. The functions a
// primary and a standby answer differ, and each of pg_current_wal_*_lsn and
// pg_get_wal_replay_pause_state fails on the other kind, so each is called
// only on its own (all are executable by PUBLIC on 15–19). pg_stat_recovery
// has no row on a primary.
func recoveryStatusSelect(num int) string {
	join := ""
	if hasColumnSince(num, PostgreSQL19) {
		join = "\nLEFT JOIN pg_catalog.pg_stat_recovery v ON true"
	}
	return `SELECT r.rec, r.cur,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_insert_lsn()::pg_catalog.text END,
	CASE WHEN r.rec THEN NULL ELSE pg_catalog.pg_current_wal_flush_lsn()::pg_catalog.text END,
	pg_catalog.pg_last_wal_receive_lsn()::pg_catalog.text, pg_catalog.pg_last_wal_replay_lsn()::pg_catalog.text,
	pg_catalog.pg_last_xact_replay_timestamp(),
	CASE WHEN r.rec THEN pg_catalog.pg_get_wal_replay_pause_state() ELSE '' END,
	COALESCE(` + colSince(num, PostgreSQL19, "v.promote_triggered", "false") + `, false),
	` + colSince(num, PostgreSQL19, "v.last_replayed_read_lsn", "NULL::pg_catalog.pg_lsn") + `::pg_catalog.text,
	COALESCE(` + colSince(num, PostgreSQL19, "v.last_replayed_tli", "0") + `, 0),
	` + colSince(num, PostgreSQL19, "v.replay_end_lsn", "NULL::pg_catalog.pg_lsn") + `::pg_catalog.text,
	COALESCE(` + colSince(num, PostgreSQL19, "v.replay_end_tli", "0") + `, 0),
	` + colSince(num, PostgreSQL19, "v.current_chunk_start_time", "NULL::pg_catalog.timestamptz") + `,
	pg_catalog.statement_timestamp()
FROM (SELECT pg_catalog.pg_is_in_recovery() AS rec, ` + currentLSN + ` AS cur) r` + join
}

// RecoveryStatus reads whether the server is in recovery and its WAL
// positions.
func (s *Server) RecoveryStatus(ctx context.Context) (*RecoveryStatus, error) {
	var (
		r                          RecoveryStatus
		lastReplay, chunk, sampled pgtype.Timestamptz
	)
	err := queryRowScan(ctx, s.on(ctx), recoveryStatusSelect(int(s.version)), nil,
		&r.InRecovery, &r.CurrentLSN, &r.InsertLSN, &r.FlushLSN, &r.ReceiveLSN, &r.ReplayLSN, &lastReplay, &r.ReplayPauseState,
		&r.PromoteTriggered, &r.LastRecordLSN, &r.ReplayTimeline, &r.ReplayingLSN, &r.ReplayingTimeline, &chunk, &sampled)
	if err != nil {
		return nil, wrapRead("read recovery status", err)
	}
	r.LastReplayTime, r.ChunkStartTime, r.SampledAt = lastReplay.Time, chunk.Time, sampled.Time
	return &r, nil
}

// WALSender is one row of pg_stat_replication: a WAL sender process
// streaming this server's WAL to a standby (physical) or to a logical
// replication client — a subscription, pg_recvlogical, pg_basebackup's
// stream.
//
// Without the privileges of pg_read_all_stats, DetailsHidden is set and the
// server withholds everything from State on (the positions, lags and
// synchronous state); the client fields follow Session's rule instead (the
// privileges of the sender's role).
type WALSender struct {
	// PID is the WAL sender's process id.
	PID int

	// RoleOID and Role are the role the client connected as;
	// ApplicationName is its application_name — for a standby, the name
	// synchronous_standby_names matches.
	RoleOID         OID
	Role            string
	ApplicationName string

	// ClientAddr, ClientHostname and ClientPort are the client's, as in
	// Session: ClientPort -1 over a Unix socket.
	ClientAddr, ClientHostname string
	ClientPort                 int

	// BackendStart is when the client connected; BackendXmin the standby's
	// xmin horizon when hot_standby_feedback is on, else 0.
	BackendStart time.Time
	BackendXmin  uint32

	// State is "startup", "catchup", "streaming", "backup" or "stopping".
	State string

	// SentLSN is the last WAL position sent; WriteLSN, FlushLSN and
	// ReplayLSN those the standby reports written, flushed to disk and
	// replayed. A logical client reports what it confirmed.
	SentLSN, WriteLSN, FlushLSN, ReplayLSN LSN

	// WriteLag, FlushLag and ReplayLag are the time between this server
	// flushing recent WAL and the standby reporting it written, flushed and
	// replayed — what synchronous_commit's remote_write, on and
	// remote_apply wait for. They remain zero when their measurements are
	// unavailable; check the corresponding Valid field to distinguish that
	// case from a measured zero.
	WriteLag, FlushLag, ReplayLag time.Duration
	// WriteLagValid, FlushLagValid and ReplayLagValid report whether the
	// corresponding lag measurement is available. PostgreSQL reports NULL
	// when it has no recent measurement or the connected role cannot see it.
	WriteLagValid, FlushLagValid, ReplayLagValid bool

	// SyncPriority is the standby's priority for being chosen synchronous
	// (0 for asynchronous); SyncState "async", "potential", "sync" or
	// "quorum".
	SyncPriority int
	SyncState    string

	// ReplyTime is when the standby's last status message was sent.
	ReplyTime time.Time

	// SlotName is the replication slot the sender is using, "" for none
	// (pg_replication_slots' active_pid).
	SlotName string

	// DetailsHidden reports the server withheld the details (above).
	DetailsHidden bool

	// CurrentLSN is the server's WAL position at the read (RecoveryStatus'),
	// SampledAt the server's time of it.
	CurrentLSN LSN
	SampledAt  time.Time
}

// ReplayLagBytes is how far the standby's replay is behind this server's
// WAL, in bytes: CurrentLSN - ReplayLSN, or 0 when the standby has reported
// no replay position (or DetailsHidden).
func (w *WALSender) ReplayLagBytes() int64 {
	if w.ReplayLSN == 0 {
		return 0
	}
	return w.CurrentLSN.Sub(w.ReplayLSN)
}

// walSendersQuery is WALSenders' read. DetailsHidden is the server's own
// test (pg_stat_get_wal_senders): the privileges of pg_read_all_stats, which
// pg_has_role(…, 'USAGE') asks.
const walSendersQuery = `SELECT r.pid, COALESCE(r.usesysid, 0), COALESCE(r.usename::pg_catalog.text, ''), COALESCE(r.application_name, ''),
	COALESCE(pg_catalog.host(r.client_addr), ''), COALESCE(r.client_hostname, ''), COALESCE(r.client_port, 0),
	r.backend_start, COALESCE(r.backend_xmin::pg_catalog.text::bigint, 0), COALESCE(r.state, ''),
	r.sent_lsn::pg_catalog.text, r.write_lsn::pg_catalog.text, r.flush_lsn::pg_catalog.text, r.replay_lsn::pg_catalog.text,
	(EXTRACT(epoch FROM r.write_lag) * 1000)::double precision,
	(EXTRACT(epoch FROM r.flush_lag) * 1000)::double precision,
	(EXTRACT(epoch FROM r.replay_lag) * 1000)::double precision,
	COALESCE(r.sync_priority, 0), COALESCE(r.sync_state, ''), r.reply_time,
	COALESCE(sl.slot_name::pg_catalog.text, ''),
	NOT pg_catalog.pg_has_role('pg_read_all_stats', 'USAGE'),
	` + currentLSN + `, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_replication r
LEFT JOIN pg_catalog.pg_replication_slots sl ON sl.active_pid = r.pid
ORDER BY r.pid`

// WALSenders returns the server's WAL senders, ordered by PID; none on a
// server nothing streams from.
func (s *Server) WALSenders(ctx context.Context) ([]*WALSender, error) {
	return scanRows(ctx, s.on(ctx), "list WAL senders", func(scan func(...any) error) (*WALSender, error) {
		var (
			w                             WALSender
			start, reply, sampled         pgtype.Timestamptz
			xmin                          int64
			writeLag, flushLag, replayLag pgtype.Float8
		)
		if err := scan(&w.PID, &w.RoleOID, &w.Role, &w.ApplicationName,
			&w.ClientAddr, &w.ClientHostname, &w.ClientPort,
			&start, &xmin, &w.State,
			&w.SentLSN, &w.WriteLSN, &w.FlushLSN, &w.ReplayLSN,
			&writeLag, &flushLag, &replayLag,
			&w.SyncPriority, &w.SyncState, &reply,
			&w.SlotName, &w.DetailsHidden, &w.CurrentLSN, &sampled); err != nil {
			return nil, err
		}
		w.BackendStart, w.ReplyTime, w.SampledAt = start.Time, reply.Time, sampled.Time
		w.BackendXmin = uint32(xmin)
		w.WriteLag, w.FlushLag, w.ReplayLag = msDuration(writeLag.Float64), msDuration(flushLag.Float64), msDuration(replayLag.Float64)
		w.WriteLagValid, w.FlushLagValid, w.ReplayLagValid = writeLag.Valid, flushLag.Valid, replayLag.Valid
		return &w, nil
	}, walSendersQuery)
}

// ReplicationSlot is one row of pg_replication_slots: a slot keeping the WAL
// (and, for a logical slot, the catalog rows) a consumer has not yet
// confirmed, so the server keeps them until it does.
type ReplicationSlot struct {
	// Name is the slot's name, unique in the cluster.
	Name string

	// Type is "physical" or "logical"; Plugin a logical slot's output plugin
	// ("pgoutput", "test_decoding", …), "" for a physical one.
	Type, Plugin string

	// DatabaseOID and Database are a logical slot's database; 0 and "" for
	// a physical slot.
	DatabaseOID OID
	Database    string

	// Temporary reports a slot dropped when the session that created it
	// ends (or on error), never kept across a restart.
	Temporary bool

	// Active reports a process using the slot now, ActivePID that process
	// (0 for none): a WAL sender, or the session that created a temporary
	// slot.
	Active    bool
	ActivePID int

	// Xmin is the oldest transaction the slot keeps the server from
	// vacuuming away (a physical slot's standby, with hot_standby_feedback),
	// CatalogXmin the same for the system catalogs (a logical slot's). 0
	// for none.
	Xmin, CatalogXmin uint32

	// RestartLSN is the oldest WAL the slot still needs — the server keeps
	// WAL from here on; 0 for a physical slot created without reserving
	// WAL that has not been used yet. ConfirmedFlushLSN is how far a
	// logical slot's consumer has confirmed receiving; 0 for physical.
	RestartLSN, ConfirmedFlushLSN LSN

	// WALStatus is whether the WAL from RestartLSN on is still there:
	// "reserved" (within max_wal_size), "extended" (beyond it, kept by the
	// slot or wal_keep_size), "unreserved" (due for removal at the next
	// checkpoint) or "lost" (removed: the slot is unusable); "" without a
	// RestartLSN.
	WALStatus string

	// SafeWALSize is how many more bytes of WAL can be written before the
	// slot risks "lost". It preserves PostgreSQL's signed measurement,
	// including negative values and a measured -1. When the view returns
	// NULL, it is -1 for backward compatibility; check SafeWALSizeValid to
	// distinguish NULL from a measured value.
	SafeWALSize int64
	// SafeWALSizeValid reports whether PostgreSQL returned a measurement.
	// A false value means safe_wal_size was NULL, for example with unlimited
	// retention or a lost slot; the numeric SafeWALSize remains the -1 sentinel.
	SafeWALSizeValid bool

	// TwoPhase reports a logical slot decoding prepared transactions;
	// TwoPhaseAt the position from which it does (PostgreSQL 18; 0 before).
	TwoPhase   bool
	TwoPhaseAt LSN

	// InactiveSince is when the slot was last released, zero while it is
	// in use (PostgreSQL 17; zero before).
	InactiveSince time.Time

	// Conflicting reports a logical slot invalidated for conflicting with
	// recovery (PostgreSQL 16; false before, and for a physical slot).
	// InvalidationReason is why a slot was invalidated — "wal_removed",
	// "rows_removed", "wal_level_insufficient", "idle_timeout" (18) — and ""
	// for a valid one (PostgreSQL 17; "" before).
	Conflicting        bool
	InvalidationReason string

	// Failover reports a logical slot synchronized to standbys (17's
	// failover slots), Synced a standby's slot synchronized from its
	// primary (PostgreSQL 17; false both before).
	Failover, Synced bool

	// CurrentLSN is the server's WAL position at the read (RecoveryStatus'),
	// SampledAt the server's time of it.
	CurrentLSN LSN
	SampledAt  time.Time
}

// RetainedBytes is the WAL the slot holds back, in bytes: CurrentLSN -
// RestartLSN, or 0 without a RestartLSN.
func (r *ReplicationSlot) RetainedBytes() int64 {
	if r.RestartLSN == 0 {
		return 0
	}
	return r.CurrentLSN.Sub(r.RestartLSN)
}

// replicationSlotsSelect is the ReplicationSlot read on server num, ending
// in a WHERE the caller completes.
func replicationSlotsSelect(num int) string {
	return `SELECT r.slot_name::pg_catalog.text, r.slot_type, COALESCE(r.plugin::pg_catalog.text, ''),
	COALESCE(r.datoid, 0), COALESCE(r.database::pg_catalog.text, ''), r.temporary, r.active, COALESCE(r.active_pid, 0),
	COALESCE(r.xmin::pg_catalog.text::bigint, 0), COALESCE(r.catalog_xmin::pg_catalog.text::bigint, 0),
	r.restart_lsn::pg_catalog.text, r.confirmed_flush_lsn::pg_catalog.text,
	COALESCE(r.wal_status, ''), r.safe_wal_size, r.two_phase,
	(` + colSince(num, PostgreSQL18, "r.two_phase_at", "NULL::pg_catalog.pg_lsn") + `)::pg_catalog.text,
	` + colSince(num, PostgreSQL17, "r.inactive_since", "NULL::timestamp with time zone") + `,
	COALESCE(` + colSince(num, PostgreSQL16, "r.conflicting", "false") + `, false),
	COALESCE(` + colSince(num, PostgreSQL17, "r.invalidation_reason", "NULL::pg_catalog.text") + `, ''),
	` + colSince(num, PostgreSQL17, "r.failover", "false") + `, ` + colSince(num, PostgreSQL17, "r.synced", "false") + `,
	` + currentLSN + `, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_replication_slots r
WHERE `
}

// scanReplicationSlot builds one ReplicationSlot from replicationSlotsSelect's row.
func scanReplicationSlot(_ *Server, scan func(...any) error) (*ReplicationSlot, error) {
	var (
		r                 ReplicationSlot
		xmin, catalogXmin int64
		safeWALSize       pgtype.Int8
		inactive, sampled pgtype.Timestamptz
	)
	if err := scan(&r.Name, &r.Type, &r.Plugin, &r.DatabaseOID, &r.Database,
		&r.Temporary, &r.Active, &r.ActivePID, &xmin, &catalogXmin,
		&r.RestartLSN, &r.ConfirmedFlushLSN, &r.WALStatus, &safeWALSize, &r.TwoPhase,
		&r.TwoPhaseAt, &inactive, &r.Conflicting, &r.InvalidationReason, &r.Failover, &r.Synced,
		&r.CurrentLSN, &sampled); err != nil {
		return nil, err
	}
	r.Xmin, r.CatalogXmin = uint32(xmin), uint32(catalogXmin)
	r.SafeWALSize = -1 // Preserve the pre-validity API value for SQL NULL.
	if safeWALSize.Valid {
		r.SafeWALSize = safeWALSize.Int64
		r.SafeWALSizeValid = true
	}
	r.InactiveSince, r.SampledAt = inactive.Time, sampled.Time
	return &r, nil
}

// ReplicationSlots returns the cluster's replication slots, physical and
// logical, ordered by name.
func (s *Server) ReplicationSlots(ctx context.Context) ([]*ReplicationSlot, error) {
	return scanRows(ctx, s.on(ctx), "list replication slots", func(scan func(...any) error) (*ReplicationSlot, error) {
		return scanReplicationSlot(s, scan)
	}, replicationSlotsSelect(int(s.version))+`true
ORDER BY r.slot_name`)
}

// ReplicationSlotByName reads one replication slot, matching name exactly,
// with ErrNotFound when no slot has it.
func (s *Server) ReplicationSlotByName(ctx context.Context, name string) (*ReplicationSlot, error) {
	if name == "" {
		return nil, invalidf("pgmo: read replication slot: a slot name is required")
	}
	return readByName(ctx, s.on(ctx), s, scanReplicationSlot,
		replicationSlotsSelect(int(s.version))+`r.slot_name = $1`, []any{name},
		notFoundf("pgmo: replication slot %q not found", name), fmt.Sprintf("read replication slot %q", name))
}

// WALReceiver is pg_stat_wal_receiver: a standby's process streaming WAL
// from its primary (or from an upstream standby).
//
// Without the privileges of pg_read_all_stats, DetailsHidden is set and
// every field but PID is empty, as the server withholds them.
type WALReceiver struct {
	// PID is the WAL receiver's process id.
	PID int

	// Status is "starting", "streaming", "waiting", "restarting" or
	// "stopping".
	Status string

	// ReceiveStartLSN and ReceiveStartTimeline are where and on which
	// timeline the receiver started streaming.
	ReceiveStartLSN      LSN
	ReceiveStartTimeline int

	// WrittenLSN is the WAL received and written to disk, FlushedLSN the
	// part of it flushed; ReceivedTimeline the timeline of FlushedLSN.
	WrittenLSN, FlushedLSN LSN
	ReceivedTimeline       int

	// LastMessageSendTime and LastMessageReceiptTime are when the primary
	// sent the last message received and when it arrived.
	LastMessageSendTime, LastMessageReceiptTime time.Time

	// LatestEndLSN and LatestEndTime are the primary's WAL position last
	// reported to this receiver and when.
	LatestEndLSN  LSN
	LatestEndTime time.Time

	// SlotName is the primary's slot the receiver streams from
	// (primary_slot_name), "" for none.
	SlotName string

	// SenderHost and SenderPort are the server streamed from; SenderHost is
	// a directory for a Unix socket. ConnInfo is the receiver's connection
	// string with its secrets (the password) obscured by the server.
	SenderHost string
	SenderPort int
	ConnInfo   string

	// DetailsHidden reports the server withheld the details (above).
	DetailsHidden bool

	// SampledAt is the server's time of the read.
	SampledAt time.Time
}

// walReceiverQuery is WALReceiver's read; the view has a row only while a
// receiver runs.
const walReceiverQuery = `SELECT w.pid, COALESCE(w.status, ''),
	w.receive_start_lsn::pg_catalog.text, COALESCE(w.receive_start_tli, 0),
	w.written_lsn::pg_catalog.text, w.flushed_lsn::pg_catalog.text, COALESCE(w.received_tli, 0),
	w.last_msg_send_time, w.last_msg_receipt_time, w.latest_end_lsn::pg_catalog.text, w.latest_end_time,
	COALESCE(w.slot_name, ''), COALESCE(w.sender_host, ''), COALESCE(w.sender_port, 0), COALESCE(w.conninfo, ''),
	NOT pg_catalog.pg_has_role('pg_read_all_stats', 'USAGE'), pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_wal_receiver w`

// WALReceiver reads the server's WAL receiver: nil, with no error, when none
// is running — on a primary, and on a standby not streaming (restoring from
// an archive, or between connection attempts).
func (s *Server) WALReceiver(ctx context.Context) (*WALReceiver, error) {
	rs, err := scanRows(ctx, s.on(ctx), "read WAL receiver", func(scan func(...any) error) (*WALReceiver, error) {
		var (
			w                                   WALReceiver
			sent, received, latestTime, sampled pgtype.Timestamptz
		)
		if err := scan(&w.PID, &w.Status, &w.ReceiveStartLSN, &w.ReceiveStartTimeline,
			&w.WrittenLSN, &w.FlushedLSN, &w.ReceivedTimeline,
			&sent, &received, &w.LatestEndLSN, &latestTime,
			&w.SlotName, &w.SenderHost, &w.SenderPort, &w.ConnInfo,
			&w.DetailsHidden, &sampled); err != nil {
			return nil, err
		}
		w.LastMessageSendTime, w.LastMessageReceiptTime, w.LatestEndTime, w.SampledAt = sent.Time, received.Time, latestTime.Time, sampled.Time
		return &w, nil
	}, walReceiverQuery)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	return rs[0], nil
}
