//go:build livedb

package pgmo

import (
	"context"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/radix29/pgmo/pgsql"
)

// The fidelity oracle (PLAN.md P5.4) holds pgmo's whole-database script
// against pg_dump's: the fixture database is dumped with
// pg_dump --schema-only and scripted with ScriptDatabaseObjects; each is
// restored into a database of its own, and pg_dump of the two restores must
// be the same but for the gaps fidelityGaps records. Comparing the restores'
// dumps, not the two texts, normalises both: pg_dump writes each the same
// way. The test shells out to pg_dump — pgmo never does (PLAN.md D12) — and
// skips without one on PATH.

// fidelityGap is one known difference between pg_dump of pg_dump's restore
// and pg_dump of pgmo's: every diff line must match a gap's pattern, and
// every gap applying to the server must match a line, so a closed gap fails
// the test until it is deleted here and in OPEN-THREADS.md § Scripter
// fidelity.
type fidelityGap struct {
	why   string
	since int              // server_version_num the gap starts at; 0 for all
	lines []*regexp.Regexp // diff lines, '-' (pg_dump's only) or '+' (pgmo's only) first
}

func gap(why string, since int, lines ...string) fidelityGap {
	g := fidelityGap{why: why, since: since}
	for _, l := range lines {
		g.lines = append(g.lines, regexp.MustCompile(l))
	}
	return g
}

// fidelityGaps are the differences OPEN-THREADS.md § Scripter fidelity
// records, as the oracle sees them on the fixture.
var fidelityGaps = []fidelityGap{
	gap("operator classes and families are not scripted; an index on one is a note", 0,
		`^-CREATE OPERATOR (FAMILY|CLASS) "S s"\.int_hash`,
		`^-ALTER OPERATOR (FAMILY|CLASS) "S s"\.int_hash USING hash OWNER TO `,
		`^-    FOR TYPE integer USING hash FAMILY "S s"\.int_hash AS$`,
		`^-    OPERATOR 1 =\(integer,integer\) ,$`,
		`^-    FUNCTION 1 \(integer, integer\) hashint4\(integer\);$`,
		`^-CREATE INDEX oc_a ON "S s"\.oc USING hash \(a "S s"\.int_hash\);$`),
	gap("a partition's own column default", 0,
		`^-    v integer DEFAULT 7,$`,
		`^\+    v integer,$`),
	gap("a column's SET STORAGE", 0,
		`^-ALTER TABLE ONLY "S s"\.opts ALTER COLUMN a SET STORAGE EXTERNAL;$`),
	gap("a column's SET COMPRESSION", 0,
		`^-ALTER TABLE ONLY "S s"\.opts ALTER COLUMN b SET COMPRESSION lz4;$`),
	gap("a column's attoptions", 0,
		`^-ALTER TABLE ONLY "S s"\.opts ALTER COLUMN c SET \(n_distinct=100\);$`),
	gap("an identity column's sequence options", 0,
		`^-    START WITH 10$`, `^-    INCREMENT BY 5$`,
		`^\+    START WITH 1$`, `^\+    INCREMENT BY 1$`),
	gap("a typed table (OF type)", 0,
		`^-CREATE TABLE "S s"\.typed OF "S s"\.pair;$`,
		`^\+CREATE TABLE "S s"\.typed \($`,
		`^\+    a integer,$`,
		`^\+    "B" text COLLATE pg_catalog\."C"$`,
		`^\+\);$`),
	gap("replica identity", 0,
		`^-ALTER TABLE ONLY "S s"\.opts REPLICA IDENTITY USING INDEX opts_pk;$`),
	gap("a domain's NOT NULL constraint name (17+)", 170000,
		`^-CREATE DOMAIN "S s"\.nn AS integer CONSTRAINT nn_nn NOT NULL;$`,
		`^\+CREATE DOMAIN "S s"\.nn AS integer NOT NULL;$`),
	gap("a table's NOT NULL constraint name (18+)", 180000,
		`^-    e integer CONSTRAINT opts_e_nn NOT NULL$`,
		`^\+    e integer NOT NULL$`),
}

// fidelityFixture adds to the fixture the table and column options pgmo is
// known not to restate (OPEN-THREADS.md § Scripter fidelity), so the oracle
// shows each.
func (l *liveScripter) fidelityFixture() {
	l.exec(l.conn,
		`CREATE TABLE "S s".opts (
			a text,
			b text COMPRESSION lz4,
			c integer,
			d integer GENERATED ALWAYS AS IDENTITY (START WITH 10 INCREMENT BY 5),
			e integer CONSTRAINT opts_e_nn NOT NULL,
			CONSTRAINT opts_pk PRIMARY KEY (c)
		)`,
		`ALTER TABLE "S s".opts ALTER COLUMN a SET STORAGE EXTERNAL`,
		`COMMENT ON COLUMN "S s".pair."B" IS 'an attribute''s'`,
		`CREATE DOMAIN "S s".chk AS integer CONSTRAINT "C 1" CHECK (VALUE > 0)`,
		`COMMENT ON CONSTRAINT "C 1" ON DOMAIN "S s".chk IS 'a domain constraint''s'`,
		`ALTER TABLE "S s".opts ALTER COLUMN c SET (n_distinct = 100)`,
		`ALTER TABLE "S s".opts REPLICA IDENTITY USING INDEX opts_pk`,
		`ALTER TABLE "S s".opts CLUSTER ON opts_pk`,
		`COMMENT ON INDEX "S s".opts_pk IS 'a constraint''s index'`,
		`CREATE INDEX opts_x ON "S s".opts (c, lower(a), (c + 1))`,
		`ALTER INDEX "S s".opts_x ALTER COLUMN 2 SET STATISTICS 0`,
		`ALTER INDEX "S s".opts_x ALTER COLUMN 3 SET STATISTICS 500`,
		`CREATE TABLE "S s".typed OF "S s".pair`,
		`CREATE TABLE "S s".meas_2027 PARTITION OF "S s".meas (v DEFAULT 7) FOR VALUES FROM ('2027-01-01') TO ('2028-01-01')`,
		// Each level's state is not its parent's, and the names sort the other
		// way round.
		`CREATE TABLE "S s".z_top (v integer) PARTITION BY LIST (v)`,
		`CREATE TABLE "S s".m_mid PARTITION OF "S s".z_top FOR VALUES IN (1) PARTITION BY LIST (v)`,
		`CREATE TABLE "S s".a_low PARTITION OF "S s".m_mid FOR VALUES IN (1)`,
		`CREATE TRIGGER st AFTER INSERT ON "S s".z_top FOR EACH ROW EXECUTE FUNCTION "S s".trg()`,
		`ALTER TABLE "S s".z_top ENABLE ALWAYS TRIGGER st`,
		`ALTER TABLE "S s".m_mid DISABLE TRIGGER st`,
		`ALTER TABLE "S s".a_low ENABLE TRIGGER st`,
		`CREATE DOMAIN "S s".nn AS integer CONSTRAINT nn_nn NOT NULL`,
	)
}

// pgDumpConn is the libpq connection string pg_dump reaches database name
// by: -livedb's keyword/value string with dbname appended (libpq keeps the
// last of a repeated keyword).
func pgDumpConn(t *testing.T, name string) string {
	t.Helper()
	if strings.Contains(*liveConnString, "://") {
		t.Skip("the fidelity oracle needs a keyword/value -livedb string, not a URL")
	}
	v := strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(name)
	return *liveConnString + " dbname='" + v + "'"
}

// attver is the lab's own attribute option: one lab cluster stamps every
// new column's attoptions with pg_attver=<number>, different in each
// restore. Not pgmo's, not pg_dump's: normalised away.
var attver = regexp.MustCompile(`pg_attver=\d+(, )?`)

// pgDump is pg_dump --schema-only of database name, normalised: psql
// meta-commands (\restrict), comment and blank lines dropped; the SET of a
// setting newer than the server (pg_dump 18's transaction_timeout, which a
// pg15 or pg16 server refuses where psql would go on); the lab's pg_attver
// (attver) and the ALTER … SET () it leaves.
func (l *liveScripter) pgDump(bin, name string) string {
	l.t.Helper()
	out, err := exec.CommandContext(l.ctx, bin, "--schema-only", "--no-tablespaces", "-d", pgDumpConn(l.t, name)).Output()
	if err != nil {
		var stderr string
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		l.t.Fatalf("pg_dump %s: %v\n%s", name, err, stderr)
	}
	var keep []string
	for _, line := range strings.Split(string(out), "\n") {
		line = attver.ReplaceAllString(line, "")
		if strings.HasPrefix(line, `\`) || strings.HasPrefix(line, "--") || strings.TrimSpace(line) == "" ||
			strings.HasSuffix(line, " SET ();") || strings.HasPrefix(line, "SET transaction_timeout ") {
			continue
		}
		keep = append(keep, line)
	}
	return strings.Join(keep, "\n")
}

// restore creates database name and runs script in it as one string.
func (l *liveScripter) restore(name, script string) {
	l.t.Helper()
	q := pgsql.QuoteIdent(name)
	l.t.Cleanup(func() {
		if _, err := l.admin.Exec(context.Background(), "DROP DATABASE IF EXISTS "+q+" WITH (FORCE)"); err != nil {
			l.t.Errorf("drop %s: %v", name, err)
		}
	})
	l.exec(l.admin, "CREATE DATABASE "+q)
	cfg, err := pgx.ParseConfig(*liveConnString)
	if err != nil {
		l.t.Fatal(err)
	}
	cfg.Database = name
	conn, err := pgx.ConnectConfig(l.ctx, cfg)
	if err != nil {
		l.t.Fatal(err)
	}
	defer conn.Close(l.ctx)
	if _, err := conn.Exec(l.ctx, script); err != nil {
		l.t.Fatalf("restore into %s: %v", name, err)
	}
}

// lineDiff is the lines only a has ("-") and only b has ("+"), by their
// longest common subsequence.
func lineDiff(a, b []string) []string {
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			i, j = i+1, j+1
		case lcs[i+1][j] >= lcs[i][j+1]:
			out = append(out, "-"+a[i])
			i++
		default:
			out = append(out, "+"+b[j])
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, "-"+a[i])
	}
	for ; j < m; j++ {
		out = append(out, "+"+b[j])
	}
	return out
}

// TestLiveScriptFidelity is the fidelity oracle (PLAN.md P5.4) over
// TestLiveScriptDatabaseObjects's fixture and fidelityFixture.
func TestLiveScriptFidelity(t *testing.T) {
	bin, err := exec.LookPath("pg_dump")
	if err != nil {
		t.Skip("no pg_dump on PATH")
	}
	l := newLiveScripter(t)
	if out, err := exec.Command(bin, "--version").Output(); err == nil {
		t.Logf("%s, server %d", strings.TrimSpace(string(out)), l.num)
	}
	l.fixture()
	l.loopFixture()
	l.fidelityFixture()
	// pg_dump writes a language whose handler is a system function as a bare
	// CREATE LANGUAGE, which only a template or an extension can restore: the
	// fixture's plx is pg_dump's gap, not pgmo's.
	l.exec(l.conn, `DROP LANGUAGE plx`)

	dump := l.pgDump(bin, l.db)
	r := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	if len(r.Warnings) != 0 {
		t.Errorf("warnings: %q", r.Warnings)
	}
	fromDump, fromPgmo := l.db+" dump", l.db+" pgmo"
	l.restore(fromDump, dump)
	l.restore(fromPgmo, r.String())
	a := strings.Split(l.pgDump(bin, fromDump), "\n")
	b := strings.Split(l.pgDump(bin, fromPgmo), "\n")
	diff := lineDiff(a, b)
	t.Logf("%d lines, %d differ:\n%s", len(a), len(diff), strings.Join(diff, "\n"))

	used := make([]bool, len(fidelityGaps))
	for _, d := range diff {
		i := slices.IndexFunc(fidelityGaps, func(g fidelityGap) bool {
			return l.num >= g.since && slices.ContainsFunc(g.lines, func(re *regexp.Regexp) bool { return re.MatchString(d) })
		})
		if i < 0 {
			t.Errorf("unrecorded difference: %s", d)
			continue
		}
		used[i] = true
	}
	for i, g := range fidelityGaps {
		if l.num >= g.since && !used[i] {
			t.Errorf("gap %q no longer shows: delete it here and in OPEN-THREADS.md", g.why)
		}
	}
}
