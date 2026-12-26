package pgmo_test

import (
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// TableUpkeep works out the thresholds autovacuum applies: the settings, the
// table's own over them, 18's ceiling and its share of unfrozen pages.
func TestTableUpkeepThresholds(t *testing.T) {
	settings := func(change map[int]string) []string {
		s := []string{"on", "on", "50", "0.2", "", "1000", "0.2", "50", "0.1", "200000000", "400000000"}
		for i, v := range change {
			s[i] = v
		}
		return s
	}
	for _, c := range []struct {
		name                    string
		rows                    float64
		pages, frozen           int64
		options                 []string
		on                      bool
		settings                []string
		vacuum, insert, analyze int64
		freeze                  int64
		autovacuum              bool
	}{
		{"defaults", 1000, 10, 0, nil, true, settings(nil), 250, 1200, 150, 200000000, true},
		{"never analyzed", -1, 0, 0, nil, true, settings(nil), 50, 1000, 50, 200000000, true},
		{"18's ceiling", 1e9, 10, 0, nil, true, settings(map[int]string{4: "100000000"}), 100000000, 200001000, 100000050, 200000000, true},
		{"ceiling off", 1e9, 10, 0, nil, true, settings(map[int]string{4: "-1"}), 200000050, 200001000, 100000050, 200000000, true},
		{"three quarters frozen", 1000, 8, 6, nil, true, settings(nil), 250, 1050, 150, 200000000, true},
		{"no insert vacuums", 1000, 10, 0, nil, true, settings(map[int]string{5: "-1"}), 250, -1, 150, 200000000, true},
		{"its own", 1000, 10, 0, []string{"autovacuum_vacuum_scale_factor=0", "autovacuum_analyze_threshold=1", "autovacuum_freeze_max_age=100000"},
			true, settings(nil), 50, 1200, 101, 100000, true},
		{"a freeze age it cannot raise", 1000, 10, 0, []string{"autovacuum_freeze_max_age=900000000"}, true, settings(nil), 250, 1200, 150, 200000000, true},
		{"off for it", 1000, 10, 0, nil, false, settings(nil), 250, 1200, 150, 200000000, false},
		{"counting off", 1000, 10, 0, nil, true, settings(map[int]string{1: "off"}), 250, 1200, 150, 200000000, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := pgmotest.New(t)
			f.On("relfrozenxid", pgmotest.Rows([]any{uint32(7), "app", "t", "r", false, true, c.rows, c.pages, c.frozen, int64(8192),
				int64(1), int64(2), int64(3), nil, nil, int64(4), int64(5), c.options, c.on, c.settings}))
			got, err := f.Server().DatabaseRef(pgmotest.DefaultDatabase).TableUpkeep(t.Context(), pgmo.ObjectFilter{})
			if err != nil || len(got) != 1 {
				t.Fatalf("%+v, %v", got, err)
			}
			u := got[0]
			if u.VacuumThreshold != c.vacuum || u.InsertThreshold != c.insert || u.AnalyzeThreshold != c.analyze ||
				u.FreezeMaxAge != c.freeze || u.MultiXactFreezeMaxAge != 400000000 || u.Autovacuum != c.autovacuum {
				t.Errorf("%+v", *u)
			}
		})
	}
}
