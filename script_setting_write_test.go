package pgmo_test

import (
	"context"
	"errors"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// ALTER SYSTEM (setting_write.go, P6.8): the name an identifier, each value
// a literal, as ALTER DATABASE … SET writes them; and the reload signal.
func TestScriptSettingWrites(t *testing.T) {
	f := pgmotest.New(t)
	s := f.Server()

	runScriptCases(t, f, []scriptCase{
		{"set", func(ctx context.Context) error {
			return s.SettingRef("work_mem").AlterSystemSet(ctx, "64MB")
		}, `ALTER SYSTEM SET work_mem = '64MB'`},
		{"set a capitalised name and a quote", func(ctx context.Context) error {
			return s.SettingRef("DateStyle").AlterSystemSet(ctx, "ISO, DMY'")
		}, `ALTER SYSTEM SET "DateStyle" = 'ISO, DMY'''`},
		{"set a list", func(ctx context.Context) error {
			return s.SettingRef("search_path").AlterSystemSet(ctx, "$user", "public")
		}, `ALTER SYSTEM SET search_path = '$user', 'public'`},
		{"set an extension's", func(ctx context.Context) error {
			return s.SettingRef("pg_stat_statements.max").AlterSystemSet(ctx, "10000")
		}, `ALTER SYSTEM SET "pg_stat_statements.max" = '10000'`},
		{"reset", func(ctx context.Context) error {
			return s.SettingRef("DateStyle").AlterSystemReset(ctx)
		}, `ALTER SYSTEM RESET "DateStyle"`},
		{"reset all", func(ctx context.Context) error {
			return s.AlterSystemResetAll(ctx)
		}, `ALTER SYSTEM RESET ALL`},
		{"reload", func(ctx context.Context) error {
			ok, err := s.ReloadConfiguration(ctx)
			if ok {
				t.Error("ReloadConfiguration under WithScript reported a signal sent")
			}
			return err
		}, `SELECT pg_catalog.pg_reload_conf()`},
	})
}

// No name, no value, and ALTER SYSTEM inside InTransaction are refused
// before anything is sent.
func TestSettingWriteRefusals(t *testing.T) {
	f := pgmotest.New(t)
	s := f.Server()
	for name, c := range map[string]struct {
		call func(context.Context) error
		want error
	}{
		"set no name":  {func(ctx context.Context) error { return s.SettingRef("").AlterSystemSet(ctx, "1") }, pgmo.ErrInvalidRequest},
		"set no value": {func(ctx context.Context) error { return s.SettingRef("work_mem").AlterSystemSet(ctx) }, pgmo.ErrInvalidRequest},
		"reset no name": {func(ctx context.Context) error { return s.SettingRef("").AlterSystemReset(ctx) },
			pgmo.ErrInvalidRequest},
		"set in a transaction": {func(ctx context.Context) error {
			return s.InTransaction(ctx, func(ctx context.Context) error { return s.SettingRef("work_mem").AlterSystemSet(ctx, "1MB") })
		}, pgmo.ErrUnsupported},
		"reset in a transaction": {func(ctx context.Context) error {
			return s.InTransaction(ctx, func(ctx context.Context) error { return s.SettingRef("work_mem").AlterSystemReset(ctx) })
		}, pgmo.ErrUnsupported},
		"reset all in a transaction": {func(ctx context.Context) error {
			return s.InTransaction(ctx, func(ctx context.Context) error { return s.AlterSystemResetAll(ctx) })
		}, pgmo.ErrUnsupported},
	} {
		before := len(f.Queries())
		if err := c.call(t.Context()); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		for _, q := range f.Queries()[before:] {
			if q.Text != "BEGIN" && q.Text != "ROLLBACK" && q.Text != "begin" && q.Text != "rollback" {
				t.Errorf("%s: sent %q", name, q.Text)
			}
		}
	}
}

// SET LOCAL goes to the transaction's session, and nowhere without one.
func TestSettingSetLocal(t *testing.T) {
	f := pgmotest.New(t)
	s := f.Server()
	err := s.InTransaction(t.Context(), func(ctx context.Context) error {
		if err := s.SettingRef("search_path").SetLocal(ctx, "$user", "it's"); err != nil {
			return err
		}
		return s.SettingRef("DateStyle").SetLocal(ctx, "ISO")
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"exec@1 begin", "exec@1 SET LOCAL search_path = '$user', 'it''s'", `exec@1 SET LOCAL "DateStyle" = 'ISO'`, "exec@1 commit"}
	wantSent(t, f, want...)

	if err := s.SettingRef("work_mem").SetLocal(t.Context(), "64MB"); !errors.Is(err, pgmo.ErrInvalidRequest) {
		t.Errorf("outside a transaction: %v", err)
	}
	_ = s.InTransaction(t.Context(), func(ctx context.Context) error {
		for _, err := range []error{s.SettingRef("work_mem").SetLocal(ctx), s.SettingRef("").SetLocal(ctx, "1")} {
			if !errors.Is(err, pgmo.ErrInvalidRequest) {
				t.Errorf("no value or no name: %v", err)
			}
		}
		return nil
	})
	wantSent(t, f, append(want, "exec@2 begin", "exec@2 commit")...)
}
