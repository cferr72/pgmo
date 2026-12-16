package apicheck

import "testing"

func TestAsynchronousReplicationAPI(t *testing.T) {
	s := connect(t, "PGMO_PRIMARY_DSN")
	senders, err := s.WALSenders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, sender := range senders {
		if sender.ApplicationName == "standby1" {
			if sender.State != "streaming" || sender.SyncState != "async" || sender.SyncPriority != 0 {
				t.Fatalf("asynchronous standby: %+v", sender)
			}
			return
		}
	}
	t.Fatalf("standby1 missing from WALSenders: %+v", senders)
}

func TestSynchronousReplicationAPI(t *testing.T) {
	s := connect(t, "PGMO_PRIMARY_DSN")
	senders, err := s.WALSenders(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, sender := range senders {
		if sender.ApplicationName == "standby1" {
			if sender.State != "streaming" || sender.SyncState != "sync" || sender.SyncPriority != 1 {
				t.Fatalf("synchronous standby: %+v", sender)
			}
			return
		}
	}
	t.Fatalf("standby1 missing from WALSenders: %+v", senders)
}

func TestCascadeReplicationAPI(t *testing.T) {
	s := connect(t, "PGMO_CASCADE_DSN")
	status, err := s.RecoveryStatus(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !status.InRecovery || status.CurrentLSN == 0 {
		t.Fatalf("cascade RecoveryStatus: %+v", status)
	}
	receiver, err := s.WALReceiver(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if receiver == nil || receiver.Status != "streaming" {
		t.Fatalf("cascade WALReceiver: %+v", receiver)
	}
}
