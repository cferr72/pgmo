package pgmo_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// loadTimes answers pg_conf_load_time() on f: t0 for the first reads, a
// second later from the moved-th read on (never, at 0); it counts the reads.
func loadTimes(f *pgmotest.Fake, moved int32) *atomic.Int32 {
	var reads atomic.Int32
	t0 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	f.On("pg_conf_load_time", func(pgmotest.Query) pgmotest.Result {
		t := t0
		if n := reads.Add(1); moved > 0 && n >= moved {
			t = t0.Add(time.Second)
		}
		return pgmotest.Result{Rows: [][]any{{t}}}
	})
	return &reads
}

// sentStatements is f's statements in order, the reload and the load-time
// reads only.
func sentStatements(f *pgmotest.Fake) []string {
	var out []string
	for _, q := range f.Queries() {
		if strings.Contains(q.Text, "pg_reload_conf") || strings.Contains(q.Text, "pg_conf_load_time") {
			out = append(out, q.Text)
		}
	}
	return out
}

// ConfigLoadTime reads pg_conf_load_time() as a timestamptz.
func TestConfigLoadTime(t *testing.T) {
	f := pgmotest.New(t)
	loadTimes(f, 0)
	got, err := f.Server().ConfigLoadTime(t.Context())
	if err != nil || !got.Equal(time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("ConfigLoadTime = %v, %v", got, err)
	}
}

// CanReloadConfiguration is the server's answer, and its error.
func TestCanReloadConfiguration(t *testing.T) {
	const query = `SELECT pg_catalog.has_function_privilege('pg_catalog.pg_reload_conf()', 'EXECUTE')`
	for _, want := range []bool{true, false} {
		f := pgmotest.New(t)
		f.On(query, pgmotest.Rows([]any{want}))
		if got, err := f.Server().CanReloadConfiguration(t.Context()); err != nil || got != want {
			t.Errorf("CanReloadConfiguration = %v, %v; want %v", got, err, want)
		}
	}
	f := pgmotest.New(t)
	refused := errors.New("refused")
	f.On(query, pgmotest.Fail(refused))
	if _, err := f.Server().CanReloadConfiguration(t.Context()); !errors.Is(err, refused) {
		t.Errorf("failing read: %v, want its error", err)
	}
}

// ReloadConfigurationAndWait reads the load time, signals, and polls until
// a later one: true once seen, false at the timeout, false and no polling
// when the signal was not sent.
func TestReloadConfigurationAndWait(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_reload_conf", pgmotest.Rows([]any{true}))
	reads := loadTimes(f, 4)
	ok, err := f.Server().ReloadConfigurationAndWait(t.Context(), 5*time.Second)
	if err != nil || !ok {
		t.Fatalf("seen: %v, %v", ok, err)
	}
	if got := sentStatements(f); len(got) != 5 || !strings.Contains(got[0], "pg_conf_load_time") || !strings.Contains(got[1], "pg_reload_conf") {
		t.Errorf("sent %q: want the load time, the reload, then three polls", got)
	}
	if reads.Load() != 4 {
		t.Errorf("%d load-time reads, want 4", reads.Load())
	}

	f = pgmotest.New(t)
	f.On("pg_reload_conf", pgmotest.Rows([]any{true}))
	loadTimes(f, 0)
	start := time.Now()
	ok, err = f.Server().ReloadConfigurationAndWait(t.Context(), 60*time.Millisecond)
	if err != nil || ok {
		t.Errorf("never seen: %v, %v; want false, nil", ok, err)
	}
	if d := time.Since(start); d < 60*time.Millisecond || d > 2*time.Second {
		t.Errorf("gave up after %v, want about the 60ms timeout", d)
	}

	f = pgmotest.New(t)
	f.On("pg_reload_conf", pgmotest.Rows([]any{false}))
	reads = loadTimes(f, 2)
	if ok, err := f.Server().ReloadConfigurationAndWait(t.Context(), time.Second); err != nil || ok || reads.Load() != 1 {
		t.Errorf("not sent: %v, %v after %d reads; want false, nil after the one before", ok, err, reads.Load())
	}
}

// A ctx ending while it waits is an error, the signal sent; a failing
// read before the signal sends nothing; a negative timeout is refused.
func TestReloadConfigurationAndWaitFailures(t *testing.T) {
	f := pgmotest.New(t)
	f.On("pg_reload_conf", pgmotest.Rows([]any{true}))
	loadTimes(f, 0)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := f.Server().ReloadConfigurationAndWait(ctx, time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("ctx ended: %v, want DeadlineExceeded", err)
	}

	f = pgmotest.New(t)
	f.On("pg_conf_load_time", pgmotest.Fail(errors.New("refused")))
	if _, err := f.Server().ReloadConfigurationAndWait(t.Context(), time.Second); err == nil {
		t.Error("a failing load-time read passed")
	}
	if got := sentStatements(f); len(got) != 1 {
		t.Errorf("sent %q: want the failed read alone, no reload", got)
	}

	if _, err := pgmotest.New(t).Server().ReloadConfigurationAndWait(t.Context(), -time.Second); !errors.Is(err, pgmo.ErrInvalidRequest) {
		t.Errorf("negative timeout: %v, want ErrInvalidRequest", err)
	}
}

// Under WithScript the reload is captured and nothing is read or waited for.
func TestReloadConfigurationAndWaitScripted(t *testing.T) {
	f := pgmotest.New(t)
	reads := loadTimes(f, 0)
	ctx, script := pgmo.WithScript(t.Context())
	ok, err := f.Server().ReloadConfigurationAndWait(ctx, time.Minute)
	if err != nil || ok || reads.Load() != 0 || script.Len() != 1 {
		t.Errorf("scripted: %v, %v, %d reads, script %q", ok, err, reads.Load(), script.String())
	}
}
