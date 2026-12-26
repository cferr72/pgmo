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

	"github.com/radix29/pgmo/pgsql"
)

// TestLiveLogicalReplication replicates a table between two throwaway
// databases of the same cluster and reads both ends: the publication with
// its column list and row filter, and the subscription, its table once
// ready, its apply worker and its counters — then the same as a plain role,
// which cannot see the connection string. The subscription uses a slot
// made beforehand (CREATE SUBSCRIPTION creating its own on the same
// cluster would wait on itself) and connects as postgres over the server's
// Unix socket (peer authentication), so no password is involved. P14.2.
func TestLiveLogicalReplication(t *testing.T) {
	admin, ctx, done := liveDBTimeout(t, 2*time.Minute)
	t.Cleanup(done)
	stamp := time.Now().UnixNano()
	pubDB := fmt.Sprintf("pgmo_live_lr_pub_%d", stamp)
	subDB := fmt.Sprintf("pgmo_live_lr_sub_%d", stamp)
	slot := fmt.Sprintf("pgmo_live_lr_slot_%d", stamp)
	for _, name := range []string{pubDB, subDB} {
		if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgsql.QuoteIdent(name)); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgsql.QuoteIdent(name)+" WITH (FORCE)"); err != nil {
				t.Errorf("drop database: %v", err)
			}
		})
	}
	var port, socketDirs string
	if err := admin.QueryRow(ctx, "SELECT pg_catalog.current_setting('port'), pg_catalog.current_setting('unix_socket_directories')").Scan(&port, &socketDirs); err != nil {
		t.Fatal(err)
	}
	socket, _, _ := strings.Cut(socketDirs, ",")
	socket = strings.TrimSpace(socket)

	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, Database: pubDB, ApplicationName: "pgmo - live logical replication"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	pub, sub := s.DatabaseQuerier(pubDB), s.DatabaseQuerier(subDB)
	for _, stmt := range []string{
		`CREATE TABLE t (a integer PRIMARY KEY, b text, c integer)`,
		`INSERT INTO t VALUES (1, 'one', 10), (2, 'two', 20), (-1, 'minus', 0)`,
		`CREATE PUBLICATION "P 1" FOR TABLE t (a, b) WHERE (a > 0)`,
		`CREATE PUBLICATION p2 FOR TABLES IN SCHEMA public WITH (publish = 'insert')`,
		`COMMENT ON PUBLICATION "P 1" IS 'pub'`,
	} {
		if _, err := pub.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if _, err := pub.Exec(ctx, "SELECT pg_catalog.pg_create_logical_replication_slot($1, 'pgoutput')", slot); err != nil {
		t.Fatal(err)
	}
	conninfo := fmt.Sprintf("host=%s port=%s dbname=%s user=postgres", socket, port, pubDB)
	if _, err := sub.Exec(ctx, `CREATE TABLE t (a integer PRIMARY KEY, b text, c integer)`); err != nil {
		t.Fatal(err)
	}
	if _, err := sub.Exec(ctx, `CREATE SUBSCRIPTION "S 1" CONNECTION `+pgsql.QuoteLiteral(conninfo)+
		` PUBLICATION "P 1" WITH (create_slot = false, slot_name = `+pgsql.QuoteLiteral(slot)+`, binary = true, streaming = on)`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Drops the slot on the publisher too; before the databases go.
		if _, err := sub.Exec(context.Background(), `DROP SUBSCRIPTION "S 1"`); err != nil {
			t.Errorf("drop subscription: %v", err)
		}
	})
	if _, err := sub.Exec(ctx, `COMMENT ON SUBSCRIPTION "S 1" IS 'sub'`); err != nil {
		t.Fatal(err)
	}

	pd, sd := s.DatabaseRef(pubDB), s.DatabaseRef(subDB)

	// The publisher's side.
	ps, err := pd.Publications(ctx, ObjectFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 || ps[0].Name != "P 1" || ps[1].Name != "p2" {
		t.Fatalf("Publications = %d", len(ps))
	}
	p := ps[0]
	if p.OID == 0 || p.Owner == "" || p.AllTables || !p.Insert || !p.Update || !p.Delete || !p.Truncate || p.ViaRoot ||
		p.Comment != "pub" || (p.GeneratedColumns == "none") != atLeast(int(s.Version()), PostgreSQL18) {
		t.Errorf("publication = %+v", *p)
	}
	if p2 := ps[1]; !p2.Insert || p2.Update || p2.Delete || p2.Truncate {
		t.Errorf("p2 = %+v", *p2)
	}
	if ts, err := p.Tables(ctx); err != nil || len(ts) != 1 || ts[0].Schema != "public" || ts[0].Name != "t" ||
		!slices.Equal(ts[0].Columns, []string{"a", "b"}) || ts[0].RowFilter != "(a > 0)" || ts[0].RelationOID == 0 {
		t.Errorf("Tables = %v, %v", ts, err)
	}
	if ts, err := pd.PublicationRef("p2").Tables(ctx); err != nil || len(ts) != 0 {
		t.Errorf("p2 Tables = %v, %v", ts, err)
	}
	if ts, err := pd.PublicationRef("p2").PublishedTables(ctx); err != nil || len(ts) != 1 || ts[0].Name != "t" ||
		!slices.Equal(ts[0].Columns, []string{"a", "b", "c"}) || ts[0].RowFilter != "" {
		t.Errorf("p2 PublishedTables = %v, %v", ts, err)
	}
	if ss, err := pd.PublicationRef("p2").Schemas(ctx); err != nil || !slices.Equal(ss, []string{"public"}) {
		t.Errorf("p2 Schemas = %q, %v", ss, err)
	}
	if _, err := pd.PublicationByName(ctx, "p 1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("PublicationByName(p 1): %v, want ErrNotFound", err)
	}

	// The subscriber's side, once the table is copied.
	var tables []*SubscriptionTable
	deadline := time.Now().Add(30 * time.Second)
	for {
		tables, err = sd.SubscriptionRef("S 1").Tables(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(tables) == 1 && tables[0].State == SubscriptionTableReady {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("table not ready in 30 s: %+v", tables)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if tb := tables[0]; tb.Schema != "public" || tb.Name != "t" || tb.Kind != RelationTable || tb.RelationOID == 0 || tb.LSN == 0 {
		t.Errorf("subscription table = %+v", *tb)
	}
	var copied int
	if err := sub.QueryRow(ctx, `SELECT pg_catalog.count(*) FROM t WHERE c IS NULL AND a > 0`).Scan(&copied); err != nil || copied != 2 {
		t.Errorf("copied rows = %d, %v: want the filter and column list applied", copied, err)
	}

	got, err := sd.SubscriptionByName(ctx, "S 1")
	if err != nil {
		t.Fatal(err)
	}
	v := int(s.Version())
	if got.OID == 0 || got.Name != "S 1" || got.Database != subDB || got.DatabaseOID == 0 || got.Owner == "" || !got.Enabled ||
		!slices.Equal(got.Publications, []string{"P 1"}) || got.SlotName != slot || got.ConnInfo != conninfo || got.ConnInfoHidden ||
		got.SynchronousCommit != "off" || !got.Binary || got.Streaming != "on" || got.TwoPhaseState != "disabled" ||
		got.DisableOnError || got.SkipLSN != 0 || got.PasswordRequired != atLeast(v, PostgreSQL16) || got.RunAsOwner ||
		(got.OriginFilter == "any") != atLeast(v, PostgreSQL16) || got.Failover || got.Comment != "sub" {
		t.Errorf("subscription = %+v", *got)
	}
	if ss, err := s.Subscriptions(ctx, ObjectFilter{Name: []TextCriterion{{TextEquals, `"S 1"`}}}); err != nil || len(ss) != 1 || ss[0].OID != got.OID {
		t.Errorf("Server.Subscriptions = %v, %v", ss, err)
	}
	if ss, err := pd.Subscriptions(ctx, ObjectFilter{}); err != nil || len(ss) != 0 {
		t.Errorf("the publisher's Subscriptions = %v, %v", ss, err)
	}

	workers, err := s.SubscriptionWorkers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(workers, func(w *SubscriptionWorker) bool { return w.SubscriptionOID == got.OID && w.WorkerType == "apply" })
	if i < 0 {
		t.Fatalf("no apply worker for %q among %d rows", got.Name, len(workers))
	}
	if w := workers[i]; w.Subscription != "S 1" || w.Database != subDB || w.PID == 0 || w.LeaderPID != 0 || w.RelationOID != 0 ||
		w.ReceivedLSN == 0 || w.LastMessageReceiptTime.IsZero() || w.SampledAt.IsZero() {
		t.Errorf("apply worker = %+v", *w)
	}
	stats, err := s.SubscriptionStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(stats, func(st *SubscriptionStats) bool {
		return st.SubscriptionOID == got.OID && st.Database == subDB && st.ApplyErrorCount == 0 && st.SyncErrorCount == 0
	}) {
		t.Errorf("no clean stats row for %q among %d", got.Name, len(stats))
	}

	// A plain role reads everything but the connection string.
	err = s.InTransaction(ctx, func(ctx context.Context) error {
		plain := fmt.Sprintf("pgmo_live_lr_plain_%d", stamp)
		if _, err := s.on(ctx).Exec(ctx, "CREATE ROLE "+pgsql.QuoteIdent(plain)+" NOLOGIN; SET LOCAL ROLE "+pgsql.QuoteIdent(plain)); err != nil {
			return err
		}
		// The transaction is bound to the Server's database, the
		// publisher's: the cluster-wide listing reaches the subscription.
		hs, err := s.Subscriptions(ctx, ObjectFilter{Name: []TextCriterion{{TextEquals, `"S 1"`}}})
		if err == nil && (len(hs) != 1 || !hs[0].ConnInfoHidden || hs[0].ConnInfo != "" || hs[0].SlotName != slot || hs[0].Comment != "") {
			err = fmt.Errorf("plain role: %v", hs)
		}
		if err == nil {
			_, err = s.SubscriptionWorkers(ctx)
		}
		if err == nil {
			_, err = s.SubscriptionStats(ctx)
		}
		if err == nil {
			err = errReplRollback
		}
		return err
	})
	if err != errReplRollback {
		t.Errorf("as a plain role: %v", err)
	}

	// 19 lists a sequence beside the table, told apart by its kind.
	if !atLeast(v, PostgreSQL19) {
		return
	}
	for _, step := range []struct {
		q    Querier
		stmt string
	}{
		{pub, `CREATE SEQUENCE sq`},
		{pub, `CREATE PUBLICATION p3 FOR ALL SEQUENCES`},
		{sub, `CREATE SEQUENCE sq`},
		{sub, `ALTER SUBSCRIPTION "S 1" ADD PUBLICATION p3`},
	} {
		if _, err := step.q.Exec(ctx, step.stmt); err != nil {
			t.Fatalf("%s: %v", step.stmt, err)
		}
	}
	tables, err = sd.SubscriptionRef("S 1").Tables(ctx)
	if err != nil || len(tables) != 2 || tables[0].Name != "sq" || tables[0].Kind != RelationSequence ||
		tables[1].Kind != RelationTable {
		t.Errorf("Tables with a sequence = %+v, %v", tables, err)
	}
}

// TestLiveSubscriptionServer: a subscription that connects through a foreign
// server, and one that keeps deleted rows (both 19's), read so from their own
// database; from another, the server has an OID but no name.
func TestLiveSubscriptionServer(t *testing.T) {
	l := newLiveScripter(t)
	if l.num < int(PostgreSQL19) {
		t.Skip("CREATE SUBSCRIPTION … SERVER is PostgreSQL 19's")
	}
	through, retains := pgsql.QuoteIdent(l.role+" srv"), pgsql.QuoteIdent(l.role+" keep")
	l.exec(l.conn, `SET client_min_messages = error`,
		`CREATE EXTENSION IF NOT EXISTS postgres_fdw`,
		`CREATE SERVER "Pub s" FOREIGN DATA WRAPPER postgres_fdw OPTIONS (host 'nowhere')`,
		`CREATE USER MAPPING FOR CURRENT_USER SERVER "Pub s" OPTIONS (user 'u', password 'x')`)
	for name, how := range map[string]string{
		through: `SERVER "Pub s" PUBLICATION p WITH (connect = false, slot_name = NONE)`,
		retains: `CONNECTION 'dbname=none' PUBLICATION p WITH (connect = false, slot_name = NONE, retain_dead_tuples, max_retention_duration = 1500, wal_receiver_timeout = '5s')`,
	} {
		l.exec(l.conn, `CREATE SUBSCRIPTION `+name+` `+how)
		t.Cleanup(func() { l.exec(l.conn, `DROP SUBSCRIPTION `+name) })
	}
	d := l.s.DatabaseRef(l.db)
	s, err := d.SubscriptionByName(l.ctx, l.role+" srv")
	if err != nil {
		t.Fatal(err)
	}
	if s.ForeignServer != "Pub s" || s.ForeignServerOID == 0 || s.ConnInfo != "" || s.ConnInfoHidden || s.RetainDeadTuples || s.WALReceiverTimeout != "-1" {
		t.Errorf("through a server: %+v", *s)
	}
	if s, err = d.SubscriptionByName(l.ctx, l.role+" keep"); err != nil {
		t.Fatal(err)
	}
	if s.ForeignServer != "" || s.ForeignServerOID != 0 || s.ConnInfo == "" || !s.RetainDeadTuples || s.MaxRetention != 1500*time.Millisecond ||
		!s.RetentionActive || s.WALReceiverTimeout != "5s" {
		t.Errorf("retaining: %+v", *s)
	}
	all, err := l.s.Subscriptions(l.ctx, ObjectFilter{Name: []TextCriterion{{Op: TextEquals, Value: through}}})
	if err != nil || len(all) != 1 || all[0].ForeignServerOID == 0 || all[0].ForeignServer != "" {
		t.Errorf("from another database: %+v, %v", all, err)
	}
}
