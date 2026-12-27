//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/radix29/pgmo/pgsql"
)

// Floats load into a money column, and one over a domain on it, whatever
// their size: money's input refuses an exponent ("1e+06").
func TestLiveCopyMoneyFloats(t *testing.T) {
	admin, ctx, done := liveDBTimeout(t, time.Minute)
	defer done()
	name := fmt.Sprintf("pgmo_copy_money_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgsql.QuoteIdent(name)); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(context.Background(), "DROP DATABASE "+pgsql.QuoteIdent(name)+" WITH (FORCE)")
	conn := liveScratchConn(t, ctx, name)
	if _, err := conn.Exec(ctx, `CREATE DOMAIN amount AS money; CREATE TABLE m (id integer, v money, d amount)`); err != nil {
		t.Fatal(err)
	}
	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, Database: name})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	target := CopyTarget{Schema: "public", Table: "m"}
	load := func(rows [][]any) error {
		return s.InTransaction(ctx, func(ctx context.Context) error {
			if err := s.SettingRef("lc_monetary").SetLocal(ctx, "C"); err != nil {
				return err
			}
			_, err := s.DatabaseRef(name).CopyFrom(ctx, target, SliceRows(rows))
			return err
		})
	}

	if err := load([][]any{
		{1, 1000000.0, 1000000.0},
		{2, float32(2500000), float32(2500000)},
		{3, 0.00001, 0.00001},
		{4, -1234.5, -1234.5},
	}); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := conn.QueryRow(ctx, `SELECT string_agg(v::numeric::text, ' ' ORDER BY id) FROM m WHERE v = d`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "1000000.00 2500000.00 0.00 -1234.50"; got != want {
		t.Errorf("stored %q, want %q", got, want)
	}

	var ve *CopyValueError
	if err := load([][]any{{5, 1.0, 1.0}, {6, 1.0, math.NaN()}}); !errors.As(err, &ve) || ve.Row != 2 || ve.Column != "d" {
		t.Errorf("NaN: %v, want a CopyValueError for row 2, column d", err)
	}
}
