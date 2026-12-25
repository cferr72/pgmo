package pgmo

import (
	"context"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// WithNotices hands a write's notices to its handler, on the pool and inside
// InTransaction, a failed write's included; a write without one, or a read
// with one, reports none.
func TestWithNotices(t *testing.T) {
	f := startFakeServer(t, 170002)
	respondWithNotices(f)
	s, err := Connect(testContext(t), f.options(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	var l eventLog
	ctx := WithNotices(testContext(t), l.notice)
	want := func(what string, want ...string) {
		t.Helper()
		if got := l.take(); !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", what, got, want)
		}
	}

	if _, err := s.exec(ctx, "fail"); err == nil {
		t.Error("the failing statement did not fail")
	}
	want("pool", "notice before")

	_ = s.InTransaction(ctx, func(ctx context.Context) error {
		_, err := s.exec(ctx, "fail")
		return err
	})
	want("transaction", "notice before")

	if _, err := s.exec(testContext(t), "fail"); err == nil {
		t.Error("the failing statement did not fail")
	}
	rows, err := s.q.Query(ctx, "notices")
	if err != nil {
		t.Fatal(err)
	}
	rows.Close()
	want("no handler, and a read")

	var outer eventLog
	both := WithNotices(WithNotices(testContext(t), outer.notice), l.notice)
	_, _ = s.exec(WithNotices(both, nil), "fail")
	want("inner of two", "notice before")
	if got := outer.take(); !slices.Equal(got, []string{"notice before"}) {
		t.Errorf("outer of two: %q", got)
	}
	noticeRoutes.Range(func(any, any) bool { t.Error("a finished write left its route"); return false })
}

// UseNoticeRouting on a caller's own pool, whose configured handler still
// receives; without it the write runs and reports nothing.
func TestUseNoticeRouting(t *testing.T) {
	for _, routed := range []bool{true, false} {
		f := startFakeServer(t, 170002)
		respondWithNotices(f)
		cfg, err := f.options(t).poolConfig()
		if err != nil {
			t.Fatal(err)
		}
		var own, l eventLog
		cfg.ConnConfig.OnNotice = chainNotices(nil, own.notice)
		if routed {
			UseNoticeRouting(&cfg.ConnConfig.Config)
		}
		pool, err := pgxpool.NewWithConfig(testContext(t), cfg)
		if err != nil {
			t.Fatal(err)
		}
		s, err := NewServer(testContext(t), pool)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		if _, err := s.exec(WithNotices(testContext(t), l.notice), "fail"); err == nil {
			t.Error("the failing statement did not fail")
		}
		if got := own.take(); !slices.Equal(got, []string{"notice before"}) {
			t.Errorf("routed %v: the configured handler saw %q", routed, got)
		}
		if got := l.take(); len(got) > 0 != routed {
			t.Errorf("routed %v: the write's handler saw %q", routed, got)
		}
	}
}
