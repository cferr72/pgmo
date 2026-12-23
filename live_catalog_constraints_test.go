//go:build livedb

package pgmo

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/radix29/pgmo/pgsql"
)

// TestLiveTableConstraints reads every kind on tables, a foreign table and
// partitions, and checks Inherited and Deferrable against what the server
// refuses. A constraint trigger's and a domain's constraints are left out; NOT
// NULL ones are there from 18.
func TestLiveTableConstraints(t *testing.T) {
	admin, ctx, done := liveDB(t)
	t.Cleanup(done)
	db := fmt.Sprintf("pgmo_live_catcon_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgsql.QuoteIdent(db)+" WITH (FORCE)"); err != nil {
			t.Errorf("drop database: %v", err)
		}
	})
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgsql.QuoteIdent(db)); err != nil {
		t.Fatal(err)
	}
	conn := liveScratchConn(t, ctx, db)
	s, err := NewServer(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE SCHEMA app",
		`CREATE TABLE app.p (id integer CONSTRAINT p_pk PRIMARY KEY, n integer, CONSTRAINT "P ck" CHECK (n > 0),
			CONSTRAINT p_uq UNIQUE (n) DEFERRABLE)`,
		"CREATE TABLE app.kid () INHERITS (app.p)",
		`CREATE TABLE app.both (n integer, CONSTRAINT "P ck" CHECK (n > 0)) INHERITS (app.p)`,
		"CREATE TABLE app.x (r int4range, CONSTRAINT x_x EXCLUDE USING gist (r WITH &&))",
		"CREATE TABLE app.pt (id integer, CONSTRAINT pt_pk PRIMARY KEY (id), CONSTRAINT pt_fk FOREIGN KEY (id) REFERENCES app.p) PARTITION BY LIST (id)",
		"CREATE TABLE app.pt1 PARTITION OF app.pt FOR VALUES IN (1)",
		"CREATE FOREIGN DATA WRAPPER w",
		"CREATE SERVER srv FOREIGN DATA WRAPPER w",
		"CREATE FOREIGN TABLE app.ft (a integer, CONSTRAINT ft_ck CHECK (a > 0)) SERVER srv",
		"CREATE DOMAIN app.dom AS integer CONSTRAINT dom_ck CHECK (VALUE > 0)",
		"CREATE CONSTRAINT TRIGGER x_tg AFTER INSERT ON app.x FOR EACH ROW EXECUTE FUNCTION pg_catalog.unique_key_recheck()",
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	all, err := s.DatabaseRef(db).TableConstraints(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got, notNull []string
	for _, c := range all {
		if c.Kind == ConstraintNotNull {
			notNull = append(notNull, fmt.Sprintf("%s.%s %v", c.Table.Name, c.Name, c.Inherited))
			continue
		}
		got = append(got, fmt.Sprintf("%s.%s %s %v %v", c.Table.Name, c.Name, c.Kind, c.Inherited, c.Deferrable))
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, "ALTER TABLE "+pgsql.QualifiedName(c.Table.Schema, c.Table.Name)+" DROP CONSTRAINT "+pgsql.QuoteIdent(c.Name)+" CASCADE")
		if (err != nil) != c.Inherited {
			t.Errorf("%s.%s: Inherited = %v, DROP CONSTRAINT: %v", c.Table.Name, c.Name, c.Inherited, err)
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"both.P ck CHECK true false",
		"ft.ft_ck CHECK false false",
		"kid.P ck CHECK true false",
		"p.P ck CHECK false false",
		"p.p_pk PRIMARY KEY false false",
		"p.p_uq UNIQUE false true",
		"pt.pt_fk FOREIGN KEY false false",
		"pt.pt_pk PRIMARY KEY false false",
		"pt1.pt1_pkey PRIMARY KEY true false",
		"pt1.pt_fk FOREIGN KEY true false",
		"x.x_x EXCLUDE false false",
	}
	// The name order within a table is the database's collation's.
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("TableConstraints = %q\nwant %q", got, want)
	}
	if !slices.IsSortedFunc(all, func(a, b CatalogConstraint) int {
		if a.Table == b.Table {
			return 0
		}
		return slices.Compare([]string{a.Table.Schema, a.Table.Name}, []string{b.Table.Schema, b.Table.Name})
	}) {
		t.Errorf("not in table order: %+v", all)
	}
	var wantNotNull []string
	if s.Version() >= PostgreSQL18 {
		wantNotNull = []string{"both.p_id_not_null true", "kid.p_id_not_null true", "p.p_id_not_null false",
			"pt.pt_id_not_null false", "pt1.pt_id_not_null true"}
	}
	if !slices.Equal(notNull, wantNotNull) {
		t.Errorf("NOT NULL constraints = %q, want %q", notNull, wantNotNull)
	}
}
