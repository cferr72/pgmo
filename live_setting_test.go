//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/radix29/pgmo/pgsql"
)

// TestLiveSettings reads pg_settings and the configuration files; checks
// what a plain role may see and do, and that a grant of ALTER SYSTEM shows;
// writes a reloadable parameter with ALTER SYSTEM, reloads and resets it;
// and writes one taking a restart, sees it pending, and clears it again.
// Every ALTER SYSTEM is undone, and the cluster left as found — the
// parameters it writes must not be in postgresql.auto.conf already (skipped
// otherwise). Needs a superuser. P6.8.
func TestLiveSettings(t *testing.T) {
	admin, ctx, done := liveDBTimeout(t, 2*time.Minute)
	t.Cleanup(done)
	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, ApplicationName: "pgmo - live settings"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	// The reads.
	all, err := s.Settings(ctx, ObjectFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := admin.QueryRow(ctx, "SELECT count(*) FROM pg_settings").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if len(all) != count || !slices.IsSortedFunc(all, func(a, b *Setting) int { return strings.Compare(a.Name, b.Name) }) {
		t.Errorf("Settings: %d, want %d in name order", len(all), count)
	}
	wm, err := s.SettingByName(ctx, "WORK_MEM")
	if err != nil {
		t.Fatal(err)
	}
	var workMem string
	if err := admin.QueryRow(ctx, "SELECT setting FROM pg_settings WHERE name = 'work_mem'").Scan(&workMem); err != nil {
		t.Fatal(err)
	}
	if wm.Name != "work_mem" || wm.Value != workMem || wm.Unit != "kB" || wm.Type != SettingInteger || wm.Context != ContextUser ||
		wm.Min != "64" || wm.BootValue != "4096" || wm.Category == "" || wm.Description == "" || !wm.CanAlterSystem || wm.Server() != s {
		t.Errorf("work_mem = %+v", *wm)
	}
	wl, err := s.SettingByName(ctx, "wal_level")
	if err != nil {
		t.Fatal(err)
	}
	if wl.Type != SettingEnum || wl.Context != ContextPostmaster || !slices.Equal(wl.EnumValues, []string{"minimal", "replica", "logical"}) {
		t.Errorf("wal_level = %+v", *wl)
	}
	if _, err := s.SettingByName(ctx, "pgmo_no_such_setting"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v, want ErrNotFound", err)
	}
	files, err := s.FileSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 || files[0].SeqNo != 1 || files[0].SourceFile == "" {
		t.Errorf("FileSettings = %+v", files)
	}
	inAutoConf := func(name string) bool {
		files, err := s.FileSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(files, func(f FileSetting) bool {
			return strings.HasSuffix(f.SourceFile, "postgresql.auto.conf") && strings.EqualFold(f.Name, name)
		})
	}

	// A plain role sees the public parameters only, may not read the
	// files or reload, nor ALTER SYSTEM until granted.
	weak := fmt.Sprintf("pgmo_live_settings_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE ROLE "+pgsql.QuoteIdent(weak)+" NOLOGIN"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "REVOKE ALTER SYSTEM ON PARAMETER work_mem FROM "+pgsql.QuoteIdent(weak)+
			"; DROP ROLE "+pgsql.QuoteIdent(weak)); err != nil {
			t.Errorf("drop role: %v", err)
		}
	})
	as := func(fn func(ctx context.Context)) {
		err := s.InTransaction(ctx, func(ctx context.Context) error {
			if _, err := s.on(ctx).Exec(ctx, "SET LOCAL ROLE "+pgsql.QuoteIdent(weak)); err != nil {
				return err
			}
			fn(ctx)
			return errors.New("roll back")
		})
		if err == nil || err.Error() != "roll back" {
			t.Fatalf("as %s: %v", weak, err)
		}
	}
	if can, err := s.CanReloadConfiguration(ctx); err != nil || !can {
		t.Errorf("CanReloadConfiguration as a superuser = %v, %v, want true", can, err)
	}
	as(func(ctx context.Context) {
		st, err := s.SettingByName(ctx, "work_mem")
		if err != nil || st.CanAlterSystem || st.SourceFile != "" {
			t.Errorf("work_mem as %s: %+v, %v", weak, st, err)
		}
		if _, err := s.SettingByName(ctx, "data_directory"); !errors.Is(err, ErrNotFound) {
			t.Errorf("data_directory as %s: %v, want ErrNotFound", weak, err)
		}
		if can, err := s.CanReloadConfiguration(ctx); err != nil || can {
			t.Errorf("CanReloadConfiguration as %s = %v, %v, want false", weak, can, err)
		}
		if _, err := s.FileSettings(ctx); !IsPermissionDenied(err) {
			t.Errorf("FileSettings as %s: %v, want a permission error", weak, err)
		}
	})
	as(func(ctx context.Context) {
		if _, err := s.ReloadConfiguration(ctx); !IsPermissionDenied(err) {
			t.Errorf("ReloadConfiguration as %s: %v, want a permission error", weak, err)
		}
	})
	if _, err := admin.Exec(ctx, "GRANT ALTER SYSTEM ON PARAMETER work_mem TO "+pgsql.QuoteIdent(weak)); err != nil {
		t.Fatal(err)
	}
	as(func(ctx context.Context) {
		if st, err := s.SettingByName(ctx, "work_mem"); err != nil || !st.CanAlterSystem {
			t.Errorf("work_mem as %s, granted: %+v, %v", weak, st, err)
		}
		// The parameter's grant does not carry the reload.
		if can, err := s.CanReloadConfiguration(ctx); err != nil || can {
			t.Errorf("CanReloadConfiguration as %s, granted ALTER SYSTEM = %v, %v, want false", weak, can, err)
		}
	})

	// Refused in a transaction block, before it is sent.
	err = s.InTransaction(ctx, func(ctx context.Context) error {
		return s.SettingRef("work_mem").AlterSystemSet(ctx, "8MB")
	})
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("in a transaction: %v, want ErrUnsupported", err)
	}

	// waitFor polls the setting until ok, through reloads reaching the
	// pool's sessions when each next goes idle.
	waitFor := func(name, what string, ok func(*Setting) bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			st, err := s.SettingByName(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			if ok(st) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: never %s: %+v", name, what, *st)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	reload := func() {
		t.Helper()
		if ok, err := s.ReloadConfiguration(ctx); err != nil || !ok {
			t.Fatalf("ReloadConfiguration = %v, %v", ok, err)
		}
	}

	// A reloadable parameter: in the file at once, in effect at the
	// reload, gone at the reset.
	t.Run("reload", func(t *testing.T) {
		const name = "log_min_duration_statement"
		if inAutoConf(name) {
			t.Skipf("%s is in postgresql.auto.conf already; not touching it", name)
		}
		before, err := s.SettingByName(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		st := s.SettingRef(name)
		t.Cleanup(func() {
			if err := st.AlterSystemReset(context.Background()); err != nil {
				t.Errorf("reset: %v", err)
			}
			if _, err := s.ReloadConfiguration(context.Background()); err != nil {
				t.Errorf("reload: %v", err)
			}
		})
		if err := st.AlterSystemSet(ctx, "3600000"); err != nil {
			t.Fatal(err)
		}
		if !inAutoConf(name) {
			t.Errorf("%s not in postgresql.auto.conf after AlterSystemSet", name)
		}
		reload()
		waitFor(name, "applied", func(st *Setting) bool {
			return st.Value == "3600000" && st.Source == "configuration file" && strings.HasSuffix(st.SourceFile, "postgresql.auto.conf")
		})
		if err := st.AlterSystemReset(ctx); err != nil {
			t.Fatal(err)
		}
		if inAutoConf(name) {
			t.Errorf("%s still in postgresql.auto.conf after AlterSystemReset", name)
		}
		reload()
		waitFor(name, "back to "+before.Value, func(st *Setting) bool { return st.Value == before.Value && st.Source == before.Source })
	})

	// ReloadConfigurationAndWait returns once the reload has taken effect:
	// the next read, on any of the pool's sessions, sees the value at once.
	t.Run("reload and wait", func(t *testing.T) {
		const name = "log_min_duration_statement"
		if inAutoConf(name) {
			t.Skipf("%s is in postgresql.auto.conf already; not touching it", name)
		}
		before, err := s.SettingByName(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		st := s.SettingRef(name)
		t.Cleanup(func() {
			if err := st.AlterSystemReset(context.Background()); err != nil {
				t.Errorf("reset: %v", err)
			}
			if _, err := s.ReloadConfigurationAndWait(context.Background(), 5*time.Second); err != nil {
				t.Errorf("reload: %v", err)
			}
		})
		for i, v := range []string{"3600001", "3600002", "3600003"} {
			if err := st.AlterSystemSet(ctx, v); err != nil {
				t.Fatal(err)
			}
			if ok, err := s.ReloadConfigurationAndWait(ctx, 5*time.Second); err != nil || !ok {
				t.Fatalf("round %d: ReloadConfigurationAndWait = %v, %v", i, ok, err)
			}
			got, err := s.SettingByName(ctx, name)
			if err != nil {
				t.Fatal(err)
			}
			if got.Value != v {
				t.Errorf("round %d: %s = %s right after the wait, want %s", i, name, got.Value, v)
			}
		}
		if err := st.AlterSystemReset(ctx); err != nil {
			t.Fatal(err)
		}
		if ok, err := s.ReloadConfigurationAndWait(ctx, 5*time.Second); err != nil || !ok {
			t.Fatalf("ReloadConfigurationAndWait = %v, %v", ok, err)
		}
		if got, err := s.SettingByName(ctx, name); err != nil || got.Value != before.Value {
			t.Errorf("after the reset: %v, %v; want %s", got, err, before.Value)
		}
	})

	// A parameter taking a restart: pending after the reload; written
	// back to its running value and reloaded, no longer pending.
	t.Run("pending restart", func(t *testing.T) {
		const name = "max_prepared_transactions"
		if inAutoConf(name) {
			t.Skipf("%s is in postgresql.auto.conf already; not touching it", name)
		}
		before, err := s.SettingByName(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if before.PendingRestart {
			t.Skipf("%s is pending a restart already", name)
		}
		n, err := strconv.Atoi(before.Value)
		if err != nil {
			t.Fatal(err)
		}
		st := s.SettingRef(name)
		t.Cleanup(func() {
			ctx := context.Background()
			// The running value back, reloaded, clears the flag; then the
			// line goes.
			for _, step := range []func() error{
				func() error { return st.AlterSystemSet(ctx, before.Value) },
				func() error { _, err := s.ReloadConfiguration(ctx); return err },
				func() error { time.Sleep(500 * time.Millisecond); return st.AlterSystemReset(ctx) },
				func() error { _, err := s.ReloadConfiguration(ctx); return err },
			} {
				if err := step(); err != nil {
					t.Errorf("restore %s: %v", name, err)
				}
			}
		})
		if err := st.AlterSystemSet(ctx, strconv.Itoa(n+1)); err != nil {
			t.Fatal(err)
		}
		reload()
		waitFor(name, "pending a restart", func(st *Setting) bool { return st.PendingRestart && st.Value == before.Value })
		files, err := s.FileSettings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if i := slices.IndexFunc(files, func(f FileSetting) bool { return f.Name == name }); i < 0 || files[i].Applied || files[i].Error == "" {
			t.Errorf("%s in the files: %+v", name, files)
		}
		if err := st.AlterSystemSet(ctx, before.Value); err != nil {
			t.Fatal(err)
		}
		reload()
		waitFor(name, "no longer pending", func(st *Setting) bool { return !st.PendingRestart })
	})
}
