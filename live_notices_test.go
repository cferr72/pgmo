//go:build livedb

package pgmo

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/radix29/pgmo/pgsql"
)

// TestLiveWithNotices: a GRANT the role holds no option for succeeds, and
// grants nothing, with a WARNING WithNotices delivers. All in one transaction
// rolled back: nothing it creates outlives it.
func TestLiveWithNotices(t *testing.T) {
	_, ctx, done := liveDB(t)
	t.Cleanup(done)
	s, err := Connect(ctx, ConnectionOptions{ConnString: *liveConnString, ApplicationName: "pgmo - live notices"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	name := fmt.Sprintf("pgmo_live_notices_%d", time.Now().UnixNano())
	q := pgsql.QuoteIdent(name)
	undo := errors.New("undo")
	var got []string
	nctx := WithNotices(ctx, func(n *pgconn.Notice) { got = append(got, n.SeverityUnlocalized+" "+n.Code) })
	err = s.InTransaction(nctx, func(ctx context.Context) error {
		for _, stmt := range []string{
			"CREATE ROLE " + q,
			"CREATE SCHEMA " + q,
			"CREATE TABLE " + q + ".t (a int)",
			"GRANT USAGE ON SCHEMA " + q + " TO " + q,
			"GRANT SELECT ON " + q + ".t TO " + q + " WITH GRANT OPTION",
			"SET LOCAL ROLE " + q,
		} {
			if _, err := s.exec(ctx, stmt); err != nil {
				return err
			}
		}
		d := s.DatabaseRef(s.CurrentDatabase())
		for _, p := range []Privilege{PrivilegeSelect, PrivilegeUpdate} {
			if err := d.ApplyPrivileges(ctx, d.TableRef(name, "t").Securable(),
				PrivilegeChange{Action: ActionGrant, Privileges: []Privilege{p}, Grantees: []string{""}}); err != nil {
				return err
			}
		}
		return undo
	})
	if !errors.Is(err, undo) {
		t.Fatal(err)
	}
	// 01007 is privilege_not_granted: for UPDATE alone.
	if want := []string{"WARNING 01007"}; !slices.Equal(got, want) {
		t.Errorf("notices %q, want %q", got, want)
	}
}
