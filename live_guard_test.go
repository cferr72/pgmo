//go:build livedb

// The run-wide guard of the live suite (P15.1.3): every live test works in a
// database, schema or role of its own (pgmo_live_<area>_<stamp>) and drops
// it, and never changes what was on the cluster before it ran. TestMain
// fingerprints the cluster before the run and again after it, and fails the
// run on anything changed, dropped or left behind — whichever test did it.
//
// The fingerprint is a hash per catalog row, so a test that ALTERs, GRANTs
// on, COMMENTs on, rewrites or drops a pre-existing object shows, as does
// one that leaves an object behind: every row of each pg_catalog table with
// an oid, the columns, indexes and sequences of user relations, comments and
// security labels, per-database and per-role settings,
// postgresql.auto.conf, replication slots, pg_cron's jobs and the
// statistics reset times. Shared catalogs are read in the -livedb database;
// the rest in every database that existed before the run. Columns that
// VACUUM, ANALYZE or autovacuum move on their own (relpages, relfrozenxid,
// datfrozenxid …) are left out. Rotating the server log (TestLiveServerLog)
// changes no catalog and is allowed.
package pgmo

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo/pgsql"
)

func TestMain(m *testing.M) {
	flag.Parse()
	if *liveConnString == "" {
		os.Exit(m.Run())
	}
	before, err := snapshotCluster(nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "live guard: before the run: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	after, err := snapshotCluster(before.databases)
	if err != nil {
		fmt.Fprintf(os.Stderr, "live guard: after the run: %v\n", err)
		os.Exit(1)
	}
	if diffs := before.diff(after); len(diffs) > 0 {
		const most = 100
		fmt.Fprintf(os.Stderr, "live guard: the run changed the cluster (%d differences):\n", len(diffs))
		for i, d := range diffs {
			if i == most {
				fmt.Fprintf(os.Stderr, "  … and %d more\n", len(diffs)-most)
				break
			}
			fmt.Fprintf(os.Stderr, "  %s\n", d)
		}
		code = cmp.Or(code, 1)
	}
	os.Exit(code)
}

// guardEntry is one fingerprinted row: what it is, for the report, and the
// hash of its content.
type guardEntry struct{ name, hash string }

// clusterSnapshot maps database, catalog and key to the row's entry.
type clusterSnapshot struct {
	databases []string // the databases read, the -livedb one first
	mu        sync.Mutex
	entries   map[string]guardEntry
}

// tempSchema matches the pg_temp_N and pg_toast_temp_N schemas the server
// creates for a backend's first temporary table and keeps afterwards.
var tempSchema = regexp.MustCompile(`: schema pg_(toast_)?temp_\d+$`)

// diff lists, sorted, what after has that s lacked (left behind), what it
// lacks that s had (dropped) and what differs (changed).
func (s *clusterSnapshot) diff(after *clusterSnapshot) []string {
	var out []string
	for k, b := range s.entries {
		switch a, ok := after.entries[k]; {
		case !ok:
			out = append(out, "dropped:     "+b.name)
		case a.hash != b.hash:
			out = append(out, "changed:     "+b.name)
		}
	}
	for k, a := range after.entries {
		if _, ok := s.entries[k]; !ok && !tempSchema.MatchString(a.name) {
			out = append(out, "left behind: "+a.name)
		}
	}
	slices.Sort(out)
	return out
}

// snapshotCluster fingerprints the cluster: the -livedb database with the
// shared catalogs, and each of databases or, when nil, every other database
// that takes connections — all at once, each read being half a second. Each
// connection is closed before it returns, so none holds template1 against a
// test's CREATE DATABASE.
func snapshotCluster(databases []string) (*clusterSnapshot, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cfg, err := pgx.ParseConfig(*liveConnString)
	if err != nil {
		return nil, err
	}
	cfg.RuntimeParams["application_name"] = "pgmo - live guard"
	connect := func(db string) (*pgx.Conn, error) {
		c := cfg.Copy()
		c.Database = db
		conn, err := pgx.ConnectConfig(ctx, c)
		if err != nil {
			return nil, fmt.Errorf("database %s: %w", db, err)
		}
		return conn, nil
	}
	if databases == nil {
		conn, err := connect(cfg.Database)
		if err != nil {
			return nil, err
		}
		rows, _ := conn.Query(ctx, `SELECT datname FROM pg_catalog.pg_database
			WHERE datallowconn AND datname <> pg_catalog.current_database() ORDER BY datname`)
		others, err := pgx.CollectRows(rows, pgx.RowTo[string])
		conn.Close(context.Background())
		if err != nil {
			return nil, err
		}
		databases = append([]string{cfg.Database}, others...)
	}
	s := &clusterSnapshot{databases: databases, entries: map[string]guardEntry{}}
	errs := make([]error, len(databases))
	var wg sync.WaitGroup
	for i, db := range databases {
		wg.Go(func() {
			conn, err := connect(db)
			if err != nil {
				errs[i] = err
				return
			}
			defer conn.Close(context.Background())
			if err := s.read(ctx, conn, db, i == 0); err != nil {
				errs[i] = fmt.Errorf("database %s: %w", db, err)
			}
		})
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return s, nil
}

// guardVolatile names the columns of a catalog that change without DDL.
var guardVolatile = map[string][]string{
	"pg_class":    {"relpages", "reltuples", "relallvisible", "relallfrozen", "relfrozenxid", "relminmxid"},
	"pg_database": {"datfrozenxid", "datminmxid"},
}

// read adds one database's rows to s; shared adds the shared catalogs and
// the cluster-wide state too. Every query returns catalog, key, name, hash.
func (s *clusterSnapshot) read(ctx context.Context, conn *pgx.Conn, db string, shared bool) error {
	rows, err := conn.Query(ctx, `SELECT c.relname::text, c.relisshared FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid AND a.attname = 'oid' AND a.attnum > 0
		WHERE c.relnamespace = 'pg_catalog'::pg_catalog.regnamespace AND c.relkind = 'r' ORDER BY 1`)
	if err != nil {
		return err
	}
	type catalog struct {
		Name   string
		Shared bool
	}
	catalogs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[catalog])
	if err != nil {
		return err
	}
	// describe names an object for the report. pg_describe_object costs
	// most of the snapshot on the thousands of built-in rows, so those are
	// named by catalog and oid alone (a test can still GRANT on one).
	describe := func(class, oid, sub string) string {
		fallback := fmt.Sprintf("(%s)::pg_catalog.regclass::text || ' oid ' || %s || CASE WHEN %s <> 0 THEN ' column ' || %s ELSE '' END",
			class, oid, sub, sub)
		return fmt.Sprintf("CASE WHEN %s >= 16384 THEN COALESCE(pg_catalog.pg_describe_object(%s, %s, %s), %s) ELSE %s END",
			oid, class, oid, sub, fallback, fallback)
	}
	// sharedCats are the catalogs whose rows are the cluster's, not db's.
	sharedCats := map[string]bool{"pg_db_role_setting": true, "pg_shdescription": true, "pg_shseclabel": true,
		"pg_replication_slots": true, "postgresql.auto.conf": true, "pg_stat_database": true, "shared statistics": true}
	var queries []string
	for _, c := range catalogs {
		if c.Shared && !shared {
			continue
		}
		sharedCats[c.Name] = c.Shared
		row := "pg_catalog.to_jsonb(c)"
		if cols := guardVolatile[c.Name]; cols != nil {
			row = "(" + row + " - ARRAY['" + strings.Join(cols, "','") + "'])"
		}
		q := pgsql.QuoteIdent(c.Name)
		name := describe("'pg_catalog."+q+"'::pg_catalog.regclass", "c.oid", "0")
		switch c.Name { // pg_describe_object fails on a row of these two
		case "pg_enum":
			name = "'value ' || pg_catalog.quote_literal(c.enumlabel) || ' of ' || " +
				describe("'pg_catalog.pg_type'::pg_catalog.regclass", "c.enumtypid", "0")
		case "pg_largeobject_metadata": // a large object's class is pg_largeobject
			name = describe("'pg_catalog.pg_largeobject'::pg_catalog.regclass", "c.oid", "0")
		}
		queries = append(queries, fmt.Sprintf(`SELECT '%s', c.oid::text, %s, pg_catalog.md5(%s::text) FROM pg_catalog.%s c`,
			c.Name, name, row, q))
	}
	queries = append(queries,
		`SELECT 'pg_attribute', a.attrelid::text, 'columns of ' || `+describe("'pg_catalog.pg_class'::pg_catalog.regclass", "a.attrelid", "0")+`,
			pg_catalog.md5(pg_catalog.string_agg(pg_catalog.concat_ws('|', a.attnum, a.attname, a.atttypid, a.atttypmod, a.attnotnull,
				a.atthasdef, a.attidentity, a.attgenerated, a.attisdropped, a.attcollation, a.attstattarget, a.attacl, a.attoptions,
				a.attfdwoptions), ',' ORDER BY a.attnum))
		FROM pg_catalog.pg_attribute a WHERE a.attrelid >= 16384 GROUP BY a.attrelid`,
		`SELECT 'pg_index', i.indexrelid::text, 'index entry of ' || `+describe("'pg_catalog.pg_class'::pg_catalog.regclass", "i.indexrelid", "0")+`,
			pg_catalog.md5(pg_catalog.to_jsonb(i)::text) FROM pg_catalog.pg_index i WHERE i.indexrelid >= 16384`,
		`SELECT 'pg_sequence', q.seqrelid::text, 'sequence entry of ' || `+describe("'pg_catalog.pg_class'::pg_catalog.regclass", "q.seqrelid", "0")+`,
			pg_catalog.md5(pg_catalog.to_jsonb(q)::text) FROM pg_catalog.pg_sequence q`,
		`SELECT 'pg_description', d.classoid || '/' || d.objoid || '/' || d.objsubid, 'comment on ' || `+describe("d.classoid", "d.objoid", "d.objsubid")+`,
			pg_catalog.md5(d.description) FROM pg_catalog.pg_description d`,
		`SELECT 'pg_seclabel', l.classoid || '/' || l.objoid || '/' || l.objsubid || '/' || l.provider,
			'security label on ' || `+describe("l.classoid", "l.objoid", "l.objsubid")+`, pg_catalog.md5(l.label) FROM pg_catalog.pg_seclabel l`,
	)
	var hasCron bool
	if err := conn.QueryRow(ctx, "SELECT pg_catalog.to_regclass('cron.job') IS NOT NULL").Scan(&hasCron); err != nil {
		return err
	}
	if hasCron {
		queries = append(queries, `SELECT 'cron.job', j.jobid::text, 'pg_cron job ' || j.jobid || ' ' || COALESCE(j.jobname, ''),
			pg_catalog.md5(pg_catalog.to_jsonb(j)::text) FROM cron.job j`)
	}
	if shared {
		queries = append(queries,
			`SELECT 'pg_db_role_setting', r.setdatabase || '/' || r.setrole, 'settings of database ' || r.setdatabase || ', role ' || r.setrole,
				pg_catalog.md5(r.setconfig::text) FROM pg_catalog.pg_db_role_setting r`,
			`SELECT 'pg_shdescription', d.classoid || '/' || d.objoid, 'comment on ' || `+describe("d.classoid", "d.objoid", "0")+`,
				pg_catalog.md5(d.description) FROM pg_catalog.pg_shdescription d`,
			`SELECT 'pg_shseclabel', l.classoid || '/' || l.objoid || '/' || l.provider, 'security label on ' || `+describe("l.classoid", "l.objoid", "0")+`,
				pg_catalog.md5(l.label) FROM pg_catalog.pg_shseclabel l`,
			`SELECT 'pg_replication_slots', r.slot_name::text, 'replication slot ' || r.slot_name,
				pg_catalog.md5(pg_catalog.concat_ws('|', r.slot_type, r.plugin, r.database, r.temporary)) FROM pg_catalog.pg_replication_slots r`,
			`SELECT 'postgresql.auto.conf', f.name, 'postgresql.auto.conf ' || f.name, pg_catalog.md5(pg_catalog.string_agg(f.setting, ','))
				FROM pg_catalog.pg_file_settings f WHERE f.sourcefile LIKE '%postgresql.auto.conf' GROUP BY f.name`,
			`SELECT 'pg_stat_database', COALESCE(d.datname, ''), 'statistics reset of database ' || COALESCE(d.datname, '(shared)'),
				pg_catalog.md5(COALESCE(d.stats_reset::text, '')) FROM pg_catalog.pg_stat_database d`,
			`SELECT 'shared statistics', '', 'shared statistics reset (bgwriter, archiver, wal)',
				pg_catalog.md5(pg_catalog.concat_ws('|', (SELECT stats_reset FROM pg_catalog.pg_stat_bgwriter),
					(SELECT stats_reset FROM pg_catalog.pg_stat_archiver), (SELECT stats_reset FROM pg_catalog.pg_stat_wal)))`,
		)
		var pss string
		if err := conn.QueryRow(ctx, `SELECT n.nspname FROM pg_catalog.pg_extension e
			JOIN pg_catalog.pg_namespace n ON n.oid = e.extnamespace WHERE e.extname = 'pg_stat_statements'`).Scan(&pss); err == nil {
			queries = append(queries, `SELECT 'pg_stat_statements_info', '', 'pg_stat_statements full reset',
				pg_catalog.md5(i.stats_reset::text) FROM `+pgsql.QuoteIdent(pss)+`.pg_stat_statements_info i`)
		} else if err != pgx.ErrNoRows {
			return err
		}
	}
	rows, err = conn.Query(ctx, strings.Join(queries, "\nUNION ALL\n"))
	if err != nil {
		return err
	}
	got := map[string]guardEntry{}
	var cat, key, name, hash string
	if _, err := pgx.ForEachRow(rows, []any{&cat, &key, &name, &hash}, func() error {
		label := db
		if sharedCats[cat] {
			label = "cluster"
		}
		got[db+"\x00"+cat+"\x00"+key] = guardEntry{name: label + ": " + name, hash: hash}
		return nil
	}); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.Copy(s.entries, got)
	return nil
}
