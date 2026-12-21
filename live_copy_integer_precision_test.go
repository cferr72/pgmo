//go:build livedb

package pgmo

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"testing"
	"time"

	"github.com/radix29/pgmo/pgsql"
)

// The oracle converts the binary float to an exact rational, independently of
// COPY's decimal formatting. PostgreSQL accepts signed OID input and wraps it.
func TestLiveCopyIntegerPrecision(t *testing.T) {
	admin, ctx, done := liveDBTimeout(t, 3*time.Minute)
	defer done()
	name := fmt.Sprintf("pgmo_b09_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgsql.QuoteIdent(name)); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(context.Background(), "DROP DATABASE "+pgsql.QuoteIdent(name)+" WITH (FORCE)")
	conn := liveScratchConn(t, ctx, name)
	if _, err := conn.Exec(ctx, `CREATE DOMAIN dsmall AS smallint; CREATE DOMAIN dint AS integer; CREATE DOMAIN dbig AS bigint; CREATE DOMAIN doid AS oid;
 CREATE TABLE b09 (s smallint, i integer, b bigint, o oid, ds dsmall, di dint, db dbig, do_ doid, n numeric, f double precision, txt text)`); err != nil {
		t.Fatal(err)
	}
	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, Database: "postgres"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	d := s.DatabaseRef(name)
	cols := []struct {
		col      string
		min, max int64
		oid      bool
	}{
		{"s", -32768, 32767, false}, {"i", -2147483648, 2147483647, false}, {"b", -9223372036854775808, 9223372036854775807, false}, {"o", -2147483648, 4294967295, true},
		{"ds", -32768, 32767, false}, {"di", -2147483648, 2147483647, false}, {"db", -9223372036854775808, 9223372036854775807, false}, {"do_", -2147483648, 4294967295, true},
	}
	for _, c := range cols {
		for _, bits := range []int{32, 64} {
			next := func(x, toward float64) float64 {
				if bits == 32 {
					return float64(math.Nextafter32(float32(x), float32(toward)))
				}
				return math.Nextafter(x, toward)
			}
			cast := func(x float64) float64 {
				if bits == 32 {
					return float64(float32(x))
				}
				return x
			}
			lo, hi := big.NewInt(c.min), big.NewInt(c.max)
			cmp := func(x float64, n *big.Int) int { return new(big.Rat).SetFloat64(x).Cmp(new(big.Rat).SetInt(n)) }
			min, max := cast(float64(c.min)), cast(float64(c.max))
			if cmp(min, lo) < 0 {
				min = next(min, math.Inf(1))
			}
			if cmp(max, hi) > 0 {
				max = next(max, math.Inf(-1))
			}
			values := []float64{min, max, next(min, math.Inf(-1)), next(max, math.Inf(1)), cast(float64(c.min) - 1024), cast(float64(c.max) + 1024), 0, math.Copysign(0, -1), 1, -1, 1.5, -1.5, math.NaN(), math.Inf(1), math.Inf(-1)}
			for idx, f := range values {
				var value any = f
				if bits == 32 {
					value = float32(f)
				}
				valid := !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
				var want string
				if valid {
					r := new(big.Rat).SetFloat64(f)
					n := new(big.Int).Quo(r.Num(), r.Denom())
					valid = n.Cmp(lo) >= 0 && n.Cmp(hi) <= 0
					if valid {
						if c.oid && n.Sign() < 0 {
							n.Add(n, new(big.Int).Lsh(big.NewInt(1), 32))
						}
						want = n.String()
					}
				}
				target := CopyTarget{Schema: "public", Table: "b09", Columns: []string{c.col}}
				if _, err := conn.Exec(ctx, "TRUNCATE b09"); err != nil {
					t.Fatal(err)
				}
				rows := [][]any{{value}}
				if !valid {
					rows = [][]any{{float64(1)}, {value}}
				}
				_, err := d.CopyFrom(ctx, target, SliceRows(rows))
				if valid {
					if err != nil {
						t.Errorf("%s float%d case%d %v: %v", c.col, bits, idx, f, err)
						continue
					}
					var got string
					if err := conn.QueryRow(ctx, "SELECT "+pgsql.QuoteIdent(c.col)+"::text FROM b09").Scan(&got); err != nil {
						t.Fatal(err)
					}
					if got != want {
						t.Errorf("%s float%d case%d: got %s want %s", c.col, bits, idx, got, want)
					}
					t.Logf("%s float%d case%d exact=%s stored=%s", c.col, bits, idx, want, got)
				} else {
					if err == nil {
						t.Errorf("%s float%d case%d %v accepted", c.col, bits, idx, f)
					}
					var count int
					if e := conn.QueryRow(ctx, "SELECT count(*) FROM b09").Scan(&count); e != nil {
						t.Fatal(e)
					}
					if count != 0 {
						t.Errorf("%s float%d case%d: failed COPY left %d rows", c.col, bits, idx, count)
					}
				}
			}
		}
	}
	// A sequence is non-transactional: its advancement proves the server
	// processed a valid row before rejecting the following out-of-range row.
	if _, err := conn.Exec(ctx, "CREATE TABLE b09_atomic (id bigserial, v smallint)"); err != nil {
		t.Fatal(err)
	}
	atomicTarget := CopyTarget{Schema: "public", Table: "b09_atomic", Columns: []string{"v"}}
	if _, err := d.CopyFrom(ctx, atomicTarget, SliceRows([][]any{{float64(1)}, {float64(32768)}})); err == nil {
		t.Error("server accepted out-of-range smallint")
	}
	var rows int
	var processed bool
	if err := conn.QueryRow(ctx, "SELECT (SELECT count(*) FROM b09_atomic), (SELECT is_called FROM b09_atomic_id_seq)").Scan(&rows, &processed); err != nil {
		t.Fatal(err)
	}
	if rows != 0 || !processed {
		t.Errorf("server failure: rows=%d, valid row processed=%v", rows, processed)
	}

	// These formats are deliberately unchanged by the integer-only fix.
	target := CopyTarget{Schema: "public", Table: "b09", Columns: []string{"n", "f", "txt"}}
	if _, err := conn.Exec(ctx, "TRUNCATE b09"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CopyFrom(ctx, target, SliceRows([][]any{{float32(2147483520), float32(2147483520), float32(2147483520)}})); err != nil {
		t.Fatal(err)
	}
	var n, f, txt string
	if err := conn.QueryRow(ctx, "SELECT n::text,f::text,txt FROM b09").Scan(&n, &f, &txt); err != nil {
		t.Fatal(err)
	}
	if n != "2147483500" || f != "2147483500" || txt != "2.1474835e+09" {
		t.Errorf("unchanged semantics got %q %q %q", n, f, txt)
	}
}
