//go:build livedb

package pgmo

import (
	"maps"
	"math"
	"slices"
	"testing"

	"github.com/radix29/pgmo/pgsql"
)

// TestLiveHealthReads holds health.go's reads to a schema with one of each
// thing they tell apart.
func TestLiveHealthReads(t *testing.T) {
	l := newLiveScripter(t)
	d := l.s.DatabaseRef(l.db)
	l.exec(l.conn,
		`CREATE TABLE public.par (id integer PRIMARY KEY, a integer, b integer, t text, UNIQUE (a, b))`,
		`INSERT INTO public.par SELECT g, g, g, g::text FROM pg_catalog.generate_series(1, 1000) g`,
		`CREATE INDEX par_t1 ON public.par (t)`,
		`CREATE INDEX par_t2 ON public.par (t) WITH (fillfactor = 70)`,
		`CREATE INDEX par_tdesc ON public.par (t DESC)`,
		`CREATE INDEX par_tpat ON public.par (t text_pattern_ops)`,
		`CREATE INDEX par_tcoll ON public.par (t COLLATE "C")`,
		`CREATE INDEX par_tpart ON public.par (t) WHERE id > 5`,
		`CREATE INDEX par_tinc ON public.par (t) INCLUDE (id)`,
		`CREATE INDEX par_texpr1 ON public.par (pg_catalog.lower(t)) WHERE id > 7`,
		`CREATE INDEX par_texpr2 ON public.par (pg_catalog.lower(t)) WHERE id > 7`,
		`CREATE TABLE public.dup (x integer)`,
		`INSERT INTO public.dup VALUES (1), (1)`,

		`CREATE TABLE public.fk (one integer REFERENCES public.par, x integer, y integer,
			CONSTRAINT fk_two FOREIGN KEY (x, y) REFERENCES public.par (a, b))`,
		`CREATE INDEX fk_yx ON public.fk (y, x, one)`,
		`CREATE INDEX fk_one ON public.fk (one) WHERE one > 0`,
		`CREATE TABLE public.pt (id bigint GENERATED ALWAYS AS IDENTITY, k integer REFERENCES public.par) PARTITION BY RANGE (id)`,
		`CREATE TABLE public.pt1 PARTITION OF public.pt FOR VALUES FROM (1) TO (100)`,
		`CREATE INDEX pt_k ON public.pt (k)`,

		`ALTER TABLE public.fk SET (autovacuum_enabled = 'OFF', autovacuum_vacuum_threshold = 7,
			autovacuum_vacuum_insert_threshold = -1, autovacuum_freeze_max_age = 150000)`,

		`CREATE SEQUENCE public.wide`,
		`CREATE TABLE public.narrow (i integer DEFAULT nextval('public.wide'), s smallint DEFAULT nextval('public.wide'))`,
		`SELECT pg_catalog.setval('public.wide', 32000)`,
		`CREATE SEQUENCE public.down INCREMENT -1 MINVALUE -100 MAXVALUE 0`,
		`SELECT pg_catalog.setval('public.down', -90)`,
		`CREATE SEQUENCE public.fresh`,
		// Columns inherited from tables whose names sort after their children's.
		`CREATE TABLE public.ztop (id serial, k integer) PARTITION BY LIST (k)`,
		`CREATE TABLE public.mid PARTITION OF public.ztop FOR VALUES IN (1) PARTITION BY LIST (k)`,
		`CREATE TABLE public.leaf PARTITION OF public.mid FOR VALUES IN (1)`,
		`CREATE SEQUENCE public.leafs`,
		`ALTER TABLE public.leaf ALTER COLUMN k SET DEFAULT nextval('public.leafs')`,
		`CREATE TABLE public.zbase (id serial)`,
		`CREATE TABLE public.child (own integer DEFAULT nextval('public.zbase_id_seq')) INHERITS (public.zbase)`,
		`ANALYZE public.par`)
	if _, err := l.conn.Exec(l.ctx, `CREATE UNIQUE INDEX CONCURRENTLY dup_x ON public.dup (x)`); err == nil {
		t.Fatal("a unique index was built over duplicates")
	}
	public := ObjectFilter{Schema: []TextCriterion{{Op: TextEquals, Value: "public"}}}

	indexes, err := d.IndexInventory(l.ctx, public)
	if err != nil {
		t.Fatal(err)
	}
	ix := map[string]*IndexInfo{}
	for _, x := range indexes {
		if ix[x.Name] != nil {
			t.Errorf("index %s listed twice", x.Name)
		}
		ix[x.Name] = x
	}
	if ix["dup_x"] == nil || ix["dup_x"].Valid || !ix["par_t1"].Valid {
		t.Errorf("validity: dup_x %+v, par_t1 %+v", ix["dup_x"], ix["par_t1"])
	}
	if ix["par_t1"].Shape != ix["par_t2"].Shape || ix["par_texpr1"].Shape != ix["par_texpr2"].Shape {
		t.Error("indexes covering the same have different shapes")
	}
	shapes := map[string]string{}
	for _, name := range []string{"par_t1", "par_tdesc", "par_tpat", "par_tcoll", "par_tpart", "par_tinc", "par_texpr1"} {
		if other, seen := shapes[ix[name].Shape]; seen {
			t.Errorf("%s and %s have one shape: %s", name, other, ix[name].Shape)
		}
		shapes[ix[name].Shape] = name
	}
	if x := ix["par_pkey"]; !x.Primary || !x.Unique || !x.Immediate || x.TableKind != RelationTable || x.Constraint != "par_pkey" || x.Bytes == 0 {
		t.Errorf("par_pkey: %+v", *x)
	}
	if !ix["pt_k"].Partitioned || ix["pt1_k_idx"].Root != "pt_k" || ix["pt1_k_idx"].RootOID != ix["pt_k"].OID || ix["pt_k"].Root != "" {
		t.Errorf("partitioned index: %+v, %+v", ix["pt_k"], ix["pt1_k_idx"])
	}

	keys, err := d.ForeignKeySupport(l.ctx, public)
	if err != nil {
		t.Fatal(err)
	}
	fk := map[string]*ForeignKeyInfo{}
	for _, k := range keys {
		fk[k.Table+"."+k.Name] = k
	}
	if k := fk["fk.fk_one_fkey"]; k == nil || k.Indexed || !slices.Equal(k.Columns, []string{"one"}) || k.Referenced != (ObjectName{Schema: "public", Name: "par"}) {
		t.Errorf("fk_one_fkey, whose only index is partial: %+v", k)
	}
	if k := fk["fk.fk_two"]; k == nil || !k.Indexed || !slices.Equal(k.Columns, []string{"x", "y"}) {
		t.Errorf("fk_two, indexed in another order: %+v", k)
	}
	if p, c := fk["pt.pt_k_fkey"], fk["pt1.pt_k_fkey"]; p == nil || c == nil || !p.Partitioned || !p.Indexed || !c.Indexed || c.ParentOID != p.OID {
		t.Errorf("partitioned key %+v, its copy %+v", p, c)
	}

	tables, err := d.TableUpkeep(l.ctx, public)
	if err != nil {
		t.Fatal(err)
	}
	tb := map[string]*TableUpkeep{}
	for _, u := range tables {
		tb[u.Name] = u
	}
	if u := tb["par"]; !u.PrimaryKey || !u.Autovacuum || u.Rows != 1000 || u.VacuumThreshold != 250 || u.AnalyzeThreshold != 150 ||
		u.InsertThreshold != 1200 || u.FreezeMaxAge != 200000000 || u.LastAnalyze.IsZero() || u.XIDAge <= 0 || u.XIDAge > 100000 {
		t.Errorf("par: %+v", *u)
	}
	if u := tb["fk"]; u.PrimaryKey || u.Autovacuum || u.Rows != -1 || u.VacuumThreshold != 7 || u.InsertThreshold != -1 || u.FreezeMaxAge != 150000 {
		t.Errorf("fk: %+v", *u)
	}
	if u := tb["pt"]; u.Kind != RelationPartitionedTable || u.XIDAge != 0 || !tb["pt1"].IsPartition {
		t.Errorf("pt: %+v, pt1 %+v", *u, *tb["pt1"])
	}

	seqs, err := d.SequenceUsage(l.ctx, public)
	if err != nil {
		t.Fatal(err)
	}
	sq := map[string]*SequenceUsage{}
	for _, s := range seqs {
		if sq[s.Name] != nil {
			t.Errorf("sequence %s listed twice", s.Name)
		}
		sq[s.Name] = s
	}
	if limit, c := sq["wide"].Limit(); limit != math.MaxInt16 || c == nil || c.Column != "s" || len(sq["wide"].Columns) != 2 || sq["wide"].Used() < 0.97 {
		t.Errorf("wide: limit %d by %+v, used %v", limit, c, sq["wide"].Used())
	}
	if limit, c := sq["down"].Limit(); limit != -100 || c != nil || math.Abs(sq["down"].Used()-0.9) > 0.001 {
		t.Errorf("down: limit %d by %+v, used %v", limit, c, sq["down"].Used())
	}
	if s := sq["fresh"]; s.LastValue != nil || s.Hidden || s.Used() != 0 {
		t.Errorf("fresh: %+v", *s)
	}
	if s := sq["pt_id_seq"]; s == nil || len(s.Columns) != 1 || s.Columns[0] != (SequenceColumn{"public", "pt", "id", "bigint"}) {
		t.Errorf("pt_id_seq: %+v", s)
	}

	for name, want := range map[string][]SequenceColumn{
		"ztop_id_seq":  {{"public", "ztop", "id", "integer"}},
		"leafs":        {{"public", "ztop", "k", "integer"}},
		"zbase_id_seq": {{"public", "child", "own", "integer"}, {"public", "zbase", "id", "integer"}},
	} {
		if s := sq[name]; s == nil || !slices.Equal(s.Columns, want) {
			t.Errorf("%s fills %+v, want %+v", name, s, want)
		}
	}

	ages, err := l.s.DatabaseAges(l.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(ages, func(a *DatabaseAge) bool { return a.Name == l.db }); i < 0 ||
		ages[i].XIDAge <= 0 || !ages[i].AllowConnections || ages[i].FreezeMaxAge == 0 || ages[i].MultiXactFreezeMaxAge == 0 {
		t.Errorf("database ages: %+v", ages)
	}
	rules, err := l.s.HBARules(l.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) == 0 || rules[0].Line == 0 || rules[0].Method == "" || len(rules[0].Users) == 0 || (rules[0].File == "") != (l.num < 160000) {
		t.Errorf("authentication rules: %+v", rules)
	}
	if _, err := l.s.PreparedTransactions(l.ctx); err != nil {
		t.Error(err)
	}

	// A verifier of the documented form: no password is stored for it.
	l.exec(l.admin, `SET password_encryption = 'md5'`,
		`ALTER ROLE `+pgsql.QuoteIdent(l.own)+` PASSWORD 'md50123456789abcdef0123456789abcdef'`)
	pws, err := l.s.RolePasswords(l.ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		role string
		want PasswordKind
	}{{l.own, PasswordMD5}, {l.own2, PasswordNone}} {
		if i := slices.IndexFunc(pws, func(p *RolePassword) bool { return p.Role == c.role }); i < 0 || pws[i].Kind != c.want || pws[i].CanLogin {
			t.Errorf("password of %s: want %q in %d roles", c.role, c.want, len(pws))
		}
	}

	// What only a role with privileges on the object may read.
	l.exec(l.admin, `CREATE ROLE `+pgsql.QuoteIdent(l.role))
	tx, err := l.conn.Begin(l.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(l.ctx)
	if _, err := tx.Exec(l.ctx, `SET LOCAL ROLE `+pgsql.QuoteIdent(l.role)); err != nil {
		t.Fatal(err)
	}
	var hidden bool
	var last *int64
	if err := tx.QueryRow(l.ctx, `SELECT x.hidden, x.last FROM (`+sequenceUsageSelect+
		` AND c.relname = 'wide') AS x (oid, sch, name, typ, mn, mx, inc, cyc, hidden, last, fs, ft, fc, fty) LIMIT 1`).Scan(&hidden, &last); err != nil {
		t.Fatal(err)
	}
	if !hidden || last != nil {
		t.Errorf("a plain role reads the sequence: hidden %v, last %v", hidden, last)
	}
}

// intarray's own @> and <@ for integer[] leave the foreign keys readable: bare
// operators between two int2[] would be ambiguous with it in the path.
func TestLiveForeignKeySupportWithIntarray(t *testing.T) {
	l := newLiveScripter(t)
	var available bool
	if err := l.conn.QueryRow(l.ctx, `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_available_extensions WHERE name = 'intarray')`).Scan(&available); err != nil {
		t.Fatal(err)
	}
	if !available {
		t.Skip("the server does not offer intarray")
	}
	l.exec(l.conn,
		`CREATE EXTENSION IF NOT EXISTS intarray SCHEMA public`,
		`CREATE TABLE public.par (id integer PRIMARY KEY, a integer, b integer, UNIQUE (a, b))`,
		`CREATE TABLE public.fk (one integer REFERENCES public.par, x integer, y integer,
			CONSTRAINT fk_two FOREIGN KEY (x, y) REFERENCES public.par (a, b))`,
		`CREATE INDEX fk_yx ON public.fk (y, x, one)`)
	keys, err := l.s.DatabaseRef(l.db).ForeignKeySupport(l.ctx, ObjectFilter{Schema: []TextCriterion{{Op: TextEquals, Value: "public"}}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, k := range keys {
		got[k.Name] = k.Indexed
	}
	if want := map[string]bool{"fk_one_fkey": false, "fk_two": true}; !maps.Equal(got, want) {
		t.Errorf("indexed foreign keys %v, want %v", got, want)
	}
}
