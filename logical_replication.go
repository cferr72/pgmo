package pgmo

// logical_replication.go is logical replication as the catalogs record it,
// read only (P14.2): a database's publications (pg_publication) with
// the tables and schemas they name and the tables they actually publish, the
// cluster's subscriptions (pg_subscription) with each one's tables and their
// synchronization state, and the subscription workers and their error and
// conflict counters (pg_stat_subscription, pg_stat_subscription_stats).
// gosmo's replication.go/replication_subscription.go read SQL Server's
// publications and subscriptions; the names carry over, the shape is
// PostgreSQL's. Physical replication and slots are replication.go's (P14.1).
//
// Where each lives: a publication is a database's object (pg_publication is
// per database), read through that database's own pool. A subscription
// belongs to one database too (subdbid), but pg_subscription is a shared
// catalog, so the cluster's subscriptions read alike from any database
// (Server.Subscriptions, on the Server's own connection) — all but their
// comments and tables (pg_description, pg_subscription_rel), which are
// their database's: Database.Subscriptions, SubscriptionByName and
// Subscription.Tables read through that database's pool. The two
// statistics views are cluster-wide.
//
// What a role may see: every catalog and view here is readable by PUBLIC
// except pg_subscription.subconninfo — the connection string, which can hold
// a password — readable only by superusers (pg_subscription's column ACL).
// Column privileges are checked when a statement is prepared, so the read
// asks has_column_privilege first and leaves the column out for a role
// without it (Subscription.ConnInfoHidden). A password in a connection
// string pgmo does read is masked (MaskedPassword), as the server masks
// pg_stat_wal_receiver.conninfo.
//
// Releases: pg_publication.pubgencols is 18's; pg_subscription's
// subpasswordrequired, subrunasowner and suborigin are 16's, subfailover
// 17's; pg_stat_subscription's leader_pid is 16's and worker_type 17's;
// pg_stat_subscription_stats' conflict counters are 18's
// (version_gate_inventory_test.go). substream changed type on 16 (boolean →
// "char", for "parallel"): its text form is read on every release and
// mapped in Go, so it needs no gate.

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Publications
// ============================================================

// Publication is one publication of a database: a set of tables whose
// changes logical replication sends to its subscribers. Read it with
// Database.Publications or Database.PublicationByName;
// Database.PublicationRef is a handle holding the name alone.
type Publication struct {
	db *Database

	OID  OID
	Name string

	// Owner is the owning role's name (pubowner).
	Owner string

	// AllTables reports FOR ALL TABLES: every table of the database, now
	// and later, with no member list (Tables is empty) — but, from 19, the
	// tables EXCEPT names (ExceptTables).
	AllTables bool

	// AllSequences reports FOR ALL SEQUENCES: every sequence of the
	// database (PostgreSQL 19; false before).
	AllSequences bool

	// Insert, Update, Delete and Truncate are the operations published
	// (WITH (publish = …)).
	Insert, Update, Delete, Truncate bool

	// ViaRoot reports publish_via_partition_root: a partition's changes
	// are published as its root partitioned table's.
	ViaRoot bool

	// GeneratedColumns is publish_generated_columns: "none" or "stored"
	// (PostgreSQL 18; "" before, where generated columns are never
	// published).
	GeneratedColumns string

	// Comment is COMMENT ON PUBLICATION's text, empty for none.
	Comment string
}

// Database is the Database the publication was read from.
func (p *Publication) Database() *Database { return p.db }

// QualifiedName is the publication's name quoted for a statement. It has
// no schema.
func (p *Publication) QualifiedName() string { return pgsql.QuoteIdent(p.Name) }

// Address is the publication's address: pg_publication, its OID.
func (p *Publication) Address() ObjectAddress {
	return ObjectAddress{Catalog: "pg_publication", OID: p.OID}
}

// publicationsSelect is the pg_publication read a *Publication is built
// from on server num, ending in WHERE true without an ORDER BY;
// scanPublication reads its row.
func publicationsSelect(num int) string {
	return `SELECT p.oid, p.pubname::pg_catalog.text, pg_catalog.pg_get_userbyid(p.pubowner)::pg_catalog.text,
	p.puballtables, ` + colSince(num, PostgreSQL19, "p.puballsequences", "false") + `, p.pubinsert, p.pubupdate, p.pubdelete, p.pubtruncate, p.pubviaroot,
	COALESCE((` + colSince(num, PostgreSQL18, "p.pubgencols", "NULL::pg_catalog.char") + `)::pg_catalog.text, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_publication p
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = p.oid
	AND ds.classoid = 'pg_catalog.pg_publication'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true`
}

// generatedColumnsNames maps pubgencols' codes to the option's values.
var generatedColumnsNames = map[string]string{"n": "none", "s": "stored"}

// scanPublication builds a *Publication of d from one publicationsSelect row.
func scanPublication(d *Database, scan func(...any) error) (*Publication, error) {
	p := &Publication{db: d}
	var gencols string
	if err := scan(&p.OID, &p.Name, &p.Owner, &p.AllTables, &p.AllSequences, &p.Insert, &p.Update, &p.Delete, &p.Truncate, &p.ViaRoot,
		&gencols, &p.Comment); err != nil {
		return nil, err
	}
	p.GeneratedColumns = codeName(generatedColumnsNames, gencols)
	return p, nil
}

// codeName is names[code], or code itself for one names lacks (a later
// release's) — and "" for "".
func codeName(names map[string]string, code string) string {
	if n, ok := names[code]; ok {
		return n
	}
	return code
}

// publicationFilterColumns are a publication listing's ObjectFilter
// columns: no schema; System on the OID (none is built in); no extension
// can own a publication.
var publicationFilterColumns = filterColumns{
	name:   "p.pubname",
	system: "p.oid < 16384",
}

// Publications lists the database's publications by name, narrowed by f:
// Name on the publication's name, System for built-in ones (none exists);
// Schema and ExtensionMember criteria are ignored, as a publication has
// neither. They are read through the database's own pool.
func (d *Database) Publications(ctx context.Context, f ObjectFilter) ([]*Publication, error) {
	where, args, err := f.clause(publicationFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("list publications of database %q", d.Name), func(scan func(...any) error) (*Publication, error) {
		return scanPublication(d, scan)
	}, publicationsSelect(int(d.server.version))+where+`
ORDER BY p.pubname`, args...)
}

// PublicationByName reads the publication name — a stored name, matched
// exactly (fold typed input with pgsql.FoldIdent first). One the database
// does not hold is ErrNotFound. Use PublicationRef instead when only a
// handle is needed.
func (d *Database) PublicationByName(ctx context.Context, name string) (*Publication, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return readByName(ctx, q, d, scanPublication, publicationsSelect(int(d.server.version))+`
	AND p.pubname = $1::pg_catalog.text`, []any{name},
		notFoundf("pgmo: publication %s not found in database %q", pgsql.QuoteIdent(name), d.Name),
		fmt.Sprintf("read publication %s of database %q", pgsql.QuoteIdent(name), d.Name))
}

// PublicationRef returns a handle for the publication name without reading
// the catalog: Name is set and every other field is zero, OID included. It
// is not interchangeable with PublicationByName.
func (d *Database) PublicationRef(name string) *Publication {
	return &Publication{db: d, Name: name}
}

// PublicationTable is a table a publication names or publishes.
type PublicationTable struct {
	pub *Publication

	// RelationOID, Schema and Name are the table's.
	RelationOID OID
	Schema      string
	Name        string

	// Columns is the column list published, in column order. From
	// Publication.Tables, nil when the member names none (every column);
	// from Publication.PublishedTables, always the columns sent — which on
	// PostgreSQL 18 leave out generated columns unless the publication
	// publishes them.
	Columns []string

	// RowFilter is the WHERE condition rows must meet to be published, as
	// pg_get_expr renders it; "" for none.
	RowFilter string
}

// Publication is the publication the table was read for.
func (t *PublicationTable) Publication() *Publication { return t.pub }

// publicationTablesSelect is Publication.Tables' read on server num: the
// tables named FOR TABLE (pg_publication_rel), each with its column list
// (prattrs, NULL for none) and row filter. The column names are one join,
// grouped. From 19 the catalog also holds the tables EXCEPT leaves out
// (prexcept), which except asks for instead.
func publicationTablesSelect(num int, except bool) string {
	which := colSince(num, PostgreSQL19, "NOT pr.prexcept", "true")
	if except {
		which = colSince(num, PostgreSQL19, "pr.prexcept", "false")
	}
	return `SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
JOIN pg_catalog.pg_class c ON c.oid = pr.prrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE p.pubname = $1::pg_catalog.text AND ` + which + `
GROUP BY c.oid, n.nspname, c.relname, pr.prqual, pr.prrelid
ORDER BY n.nspname, c.relname`
}

// publishedTablesQuery is Publication.PublishedTables' read: the server's
// own expansion (pg_publication_tables) of FOR ALL TABLES, TABLES IN
// SCHEMA and partitions published via their root, with the table's OID.
const publishedTablesQuery = `SELECT c.oid, pt.schemaname::pg_catalog.text, pt.tablename::pg_catalog.text,
	pt.attnames::pg_catalog.text[], COALESCE(pt.rowfilter, '')
FROM pg_catalog.pg_publication_tables pt
JOIN pg_catalog.pg_namespace n ON n.nspname = pt.schemaname
JOIN pg_catalog.pg_class c ON c.relnamespace = n.oid AND c.relname = pt.tablename
WHERE pt.pubname = $1::pg_catalog.text
ORDER BY pt.schemaname, pt.tablename`

// publicationTables reads query's PublicationTables of p.
func (p *Publication) publicationTables(ctx context.Context, what, query string) ([]*PublicationTable, error) {
	q, err := p.db.server.onDatabase(ctx, p.db.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("%s of publication %s in database %q", what, p.QualifiedName(), p.db.Name),
		func(scan func(...any) error) (*PublicationTable, error) {
			t := &PublicationTable{pub: p}
			if err := scan(&t.RelationOID, &t.Schema, &t.Name, &t.Columns, &t.RowFilter); err != nil {
				return nil, err
			}
			if len(t.Columns) == 0 {
				t.Columns = nil
			}
			return t, nil
		}, query, p.Name)
}

// Tables lists the tables the publication names FOR TABLE, by schema and
// name, each with its column list and row filter (PostgreSQL 15's). A FOR
// ALL TABLES publication names none, and the tables of a TABLES IN SCHEMA
// member are Schemas'; PublishedTables is what all of it amounts to.
func (p *Publication) Tables(ctx context.Context) ([]*PublicationTable, error) {
	return p.publicationTables(ctx, "list tables", publicationTablesSelect(int(p.db.server.version), false))
}

// ExceptTables lists the tables a FOR ALL TABLES publication leaves out
// (EXCEPT), by schema and name; a member has neither a column list nor a row
// filter. PostgreSQL 19; none before.
func (p *Publication) ExceptTables(ctx context.Context) ([]*PublicationTable, error) {
	return p.publicationTables(ctx, "list excepted tables", publicationTablesSelect(int(p.db.server.version), true))
}

// PublishedTables lists every table the publication publishes now, by
// schema and name, as the server expands it (pg_publication_tables): FOR
// ALL TABLES' and TABLES IN SCHEMA's tables included, a partition replaced
// by its root under ViaRoot. Each has the columns actually sent.
func (p *Publication) PublishedTables(ctx context.Context) ([]*PublicationTable, error) {
	return p.publicationTables(ctx, "list published tables", publishedTablesQuery)
}

// tablePublicationsSelect is Table.publications' read on server num:
// publicationTablesSelect's members, of one table, the excepted too.
func tablePublicationsSelect(num int) string {
	return `SELECT p.pubname::pg_catalog.text,
	` + colSince(num, PostgreSQL19, "pr.prexcept", "false") + `, ` + colSince(num, PostgreSQL19, "p.puballsequences", "false") + `,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE pr.prrelid = $1
GROUP BY p.oid, p.pubname, pr.oid, pr.prqual, pr.prrelid
ORDER BY p.pubname`
}

// tablePublication is a publication that names a table: as the member
// PublicationTable, or, when except is not nil, among the tables its FOR ALL
// TABLES leaves out, which are except.
type tablePublication struct {
	*PublicationTable
	except []*PublicationTable
}

// publications lists each publication that names the table, FOR TABLE or
// EXCEPT, by the publication's name; not one publishing it as FOR ALL TABLES
// or TABLES IN SCHEMA does.
func (t *Table) publications(ctx context.Context) ([]*tablePublication, error) {
	q, err := t.on(ctx)
	if err != nil {
		return nil, err
	}
	ms, err := scanRows(ctx, q, "list publications of table "+t.QualifiedName(), func(scan func(...any) error) (*tablePublication, error) {
		m := &tablePublication{PublicationTable: &PublicationTable{pub: &Publication{db: t.db}, RelationOID: t.OID, Schema: t.Schema, Name: t.Name}}
		// A publication with excepted tables is FOR ALL TABLES.
		err := scan(&m.pub.Name, &m.pub.AllTables, &m.pub.AllSequences, &m.Columns, &m.RowFilter)
		return m, err
	}, tablePublicationsSelect(int(t.db.server.version)), t.OID)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		if m.pub.AllTables {
			if m.except, err = m.pub.ExceptTables(ctx); err != nil {
				return nil, err
			}
		}
	}
	return ms, nil
}

// Schemas lists the schemas the publication names FOR TABLES IN SCHEMA, by
// name: every table in each, now and later, is published.
func (p *Publication) Schemas(ctx context.Context) ([]string, error) {
	q, err := p.db.server.onDatabase(ctx, p.db.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("list schemas of publication %s in database %q", p.QualifiedName(), p.db.Name),
		func(scan func(...any) error) (string, error) {
			var s string
			err := scan(&s)
			return s, err
		}, `SELECT n.nspname::pg_catalog.text
FROM pg_catalog.pg_publication_namespace pn
JOIN pg_catalog.pg_publication p ON p.oid = pn.pnpubid
JOIN pg_catalog.pg_namespace n ON n.oid = pn.pnnspid
WHERE p.pubname = $1::pg_catalog.text
ORDER BY n.nspname`, p.Name)
}

// ============================================================
// Subscriptions
// ============================================================

// Subscription is one subscription: a database's standing connection to a
// publisher, applying the changes of the publications it names. Read it
// with Server.Subscriptions, Database.Subscriptions or
// Database.SubscriptionByName; Database.SubscriptionRef is a handle holding
// the name alone.
type Subscription struct {
	srv *Server

	OID  OID
	Name string

	// DatabaseOID and Database are the database the subscription belongs
	// to and applies changes in.
	DatabaseOID OID
	Database    string

	// Owner is the owning role's name (subowner).
	Owner string

	// Enabled reports the subscription running (ALTER SUBSCRIPTION …
	// ENABLE/DISABLE).
	Enabled bool

	// Publications are the publisher's publications subscribed to, in the
	// order given.
	Publications []string

	// SlotName is the replication slot on the publisher, "" for slot_name
	// = NONE.
	SlotName string

	// ConnInfo is the connection string to the publisher, its password and
	// any other secret replaced with MaskedPassword (and the string then
	// rewritten in keyword/value form). ConnInfoHidden reports a role that cannot read
	// it (only superusers can); ConnInfo is then "".
	ConnInfo       string
	ConnInfoHidden bool

	// ForeignServerOID and ForeignServer are the foreign server whose
	// options and user mapping make the connection, instead of ConnInfo
	// (CREATE SUBSCRIPTION … SERVER, PostgreSQL 19); 0 and "" for none. A
	// foreign server is its database's, so, as Comment is, the name is read
	// only for the subscriptions of the database read in.
	ForeignServerOID OID
	ForeignServer    string

	// SynchronousCommit is the apply workers' synchronous_commit ("off" by
	// default).
	SynchronousCommit string

	// Binary reports changes requested in binary format.
	Binary bool

	// Streaming is how in-progress transactions are received: "off",
	// "on" (spooled to disk, applied at commit) or "parallel" (applied by
	// parallel apply workers, PostgreSQL 16).
	Streaming string

	// TwoPhaseState is two_phase's: "disabled", "pending" (requested, not
	// yet in effect until the initial sync ends) or "enabled".
	TwoPhaseState string

	// DisableOnError reports disable_on_error: an apply error disables the
	// subscription instead of retrying.
	DisableOnError bool

	// SkipLSN is the remote transaction's finish position ALTER
	// SUBSCRIPTION … SKIP set, to be skipped once; 0 for none.
	SkipLSN LSN

	// PasswordRequired reports password_required, RunAsOwner run_as_owner
	// (PostgreSQL 16; false before).
	PasswordRequired, RunAsOwner bool

	// OriginFilter is the origin option: "any" applies every change,
	// "none" only those with no replication origin — not themselves
	// replicated (PostgreSQL 16; "" before).
	OriginFilter string

	// Failover reports the slot synchronized to the publisher's standbys
	// (PostgreSQL 17; false before).
	Failover bool

	// RetainDeadTuples reports retain_dead_tuples: the subscriber keeps
	// deleted rows long enough to detect an update of one as a conflict.
	// MaxRetention is max_retention_duration, how long it may keep them, 0
	// for no limit; RetentionActive that it is keeping them now, not stopped
	// for exceeding it. PostgreSQL 19; zero before.
	RetainDeadTuples bool
	MaxRetention     time.Duration
	RetentionActive  bool

	// WALReceiverTimeout is the apply workers' wal_receiver_timeout, "-1"
	// for the server's own (PostgreSQL 19; "" before).
	WALReceiverTimeout string

	// Comment is COMMENT ON SUBSCRIPTION's text, empty for none. The
	// server keeps it in the subscription's database (pg_description, not
	// the shared pg_shdescription), so Server.Subscriptions reads it only
	// for the subscriptions of the database the Server is connected to;
	// Database.Subscriptions and SubscriptionByName read it always.
	Comment string
}

// Server is the Server the subscription was read from.
func (s *Subscription) Server() *Server { return s.srv }

// QualifiedName is the subscription's name quoted for a statement. It has
// no schema.
func (s *Subscription) QualifiedName() string { return pgsql.QuoteIdent(s.Name) }

// subscriptionsSelect is the pg_subscription read a *Subscription is built
// from on server num, ending in WHERE true without an ORDER BY;
// scanSubscription reads its row. Without conninfo the column is left out
// of the statement (the role may not read it).
func subscriptionsSelect(num int, conninfo bool) string {
	ci := "NULL::pg_catalog.text"
	if conninfo {
		ci = "ss.subconninfo"
	}
	return `SELECT ss.oid, ss.subname::pg_catalog.text, ss.subdbid, db.datname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(ss.subowner)::pg_catalog.text, ss.subenabled, ss.subpublications,
	COALESCE(ss.subslotname::pg_catalog.text, ''), ` + ci + `, ss.subsynccommit, ss.subbinary,
	ss.substream::pg_catalog.text, ss.subtwophasestate::pg_catalog.text, ss.subdisableonerr,
	ss.subskiplsn::pg_catalog.text,
	` + colSince(num, PostgreSQL16, "ss.subpasswordrequired", "false") + `, ` + colSince(num, PostgreSQL16, "ss.subrunasowner", "false") + `,
	COALESCE(` + colSince(num, PostgreSQL16, "ss.suborigin", "NULL::pg_catalog.text") + `, ''),
	` + colSince(num, PostgreSQL17, "ss.subfailover", "false") + `,
	` + colSince(num, PostgreSQL19, "ss.subserver", "0::pg_catalog.oid") + `, COALESCE(fs.srvname::pg_catalog.text, ''),
	` + colSince(num, PostgreSQL19, "ss.subretaindeadtuples", "false") + `, ` + colSince(num, PostgreSQL19, "ss.submaxretention", "0") + `,
	` + colSince(num, PostgreSQL19, "ss.subretentionactive", "false") + `,
	COALESCE(` + colSince(num, PostgreSQL19, "ss.subwalrcvtimeout", "NULL::pg_catalog.text") + `, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_subscription ss
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
LEFT JOIN pg_catalog.pg_foreign_server fs ON fs.oid = ` + colSince(num, PostgreSQL19, "ss.subserver", "0::pg_catalog.oid") + `
	AND db.datname = pg_catalog.current_database()
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = ss.oid
	AND ds.classoid = 'pg_catalog.pg_subscription'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true`
}

// streamingNames maps substream's text — a boolean's before PostgreSQL 16,
// a "char" code from 16 — to the streaming option's values.
var streamingNames = map[string]string{"false": "off", "true": "on", "f": "off", "t": "on", "p": "parallel"}

// twoPhaseNames maps subtwophasestate's codes.
var twoPhaseNames = map[string]string{"d": "disabled", "p": "pending", "e": "enabled"}

// scanSubscription builds a *Subscription of srv from one
// subscriptionsSelect row; hidden is the role's lack of the conninfo
// column.
func scanSubscription(srv *Server, hidden bool, scan func(...any) error) (*Subscription, error) {
	s := &Subscription{srv: srv, ConnInfoHidden: hidden}
	var conninfo pgtype.Text
	var stream, twoPhase string
	var maxRetention int32
	if err := scan(&s.OID, &s.Name, &s.DatabaseOID, &s.Database, &s.Owner, &s.Enabled, &s.Publications,
		&s.SlotName, &conninfo, &s.SynchronousCommit, &s.Binary,
		&stream, &twoPhase, &s.DisableOnError, &s.SkipLSN,
		&s.PasswordRequired, &s.RunAsOwner, &s.OriginFilter, &s.Failover,
		&s.ForeignServerOID, &s.ForeignServer, &s.RetainDeadTuples, &maxRetention, &s.RetentionActive, &s.WALReceiverTimeout,
		&s.Comment); err != nil {
		return nil, err
	}
	s.ConnInfo = maskConnInfo(conninfo.String)
	s.MaxRetention = time.Duration(maxRetention) * time.Millisecond
	s.Streaming, s.TwoPhaseState = codeName(streamingNames, stream), codeName(twoPhaseNames, twoPhase)
	if len(s.Publications) == 0 {
		s.Publications = nil
	}
	return s, nil
}

// connInfoSecrets are the connection keywords besides IsSecretOption's whose
// value libpq marks as not to be shown.
var connInfoSecrets = []string{"oauth_client_secret", "scram_client_key", "scram_server_key"}

// maskConnInfo is conninfo with its secrets masked — the password, a client
// key's passphrase (sslpassword), connInfoSecrets: rewritten in keyword/value
// form with MaskedPassword for each, when it holds one; unchanged when it holds
// none; MaskedPassword whole when it cannot be parsed (the server parsed it
// once, so this is a form pgmo's parser lacks, and a secret in it cannot be
// told apart).
func maskConnInfo(conninfo string) string {
	if conninfo == "" {
		return ""
	}
	kv, err := parseConnString(conninfo)
	if err != nil {
		return MaskedPassword
	}
	masked := false
	for k, v := range kv {
		if v != "" && (IsSecretOption(k) || slices.Contains(connInfoSecrets, k)) {
			kv[k], masked = MaskedPassword, true
		}
	}
	if !masked {
		return conninfo
	}
	return renderKeywordValue(kv, false)
}

// subscriptionFilterColumns are a subscription listing's ObjectFilter
// columns: no schema; System on the OID (none is built in); no extension
// can own a subscription.
var subscriptionFilterColumns = filterColumns{
	name:   "ss.subname",
	system: "ss.oid < 16384",
}

// connInfoReadable asks through q whether the role may read
// pg_subscription's subconninfo, which decides subscriptionsSelect's form.
func (s *Server) connInfoReadable(ctx context.Context, q Querier) (bool, error) {
	var ok bool
	err := queryRowScan(ctx, q,
		`SELECT pg_catalog.has_column_privilege('pg_catalog.pg_subscription', 'subconninfo', 'SELECT')`, nil, &ok)
	if err != nil {
		return false, wrapRead("read subscription privileges", err)
	}
	return ok, nil
}

// subscriptions lists through q the subscriptions the WHERE continuation
// where (an ObjectFilter clause, and the database's) keeps, by database and
// name.
func (s *Server) subscriptions(ctx context.Context, q Querier, what, where string, args []any) ([]*Subscription, error) {
	readable, err := s.connInfoReadable(ctx, q)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, what, func(scan func(...any) error) (*Subscription, error) {
		return scanSubscription(s, !readable, scan)
	}, subscriptionsSelect(int(s.version), readable)+where+`
ORDER BY db.datname, ss.subname`, args...)
}

// Subscriptions lists the cluster's subscriptions, every database's, by
// database and name, narrowed by f: Name on the subscription's name,
// System for built-in ones (none exists); Schema and ExtensionMember
// criteria are ignored. pg_subscription is shared, so they are read on the
// Server's own connection — and a Comment only for its database's
// (Subscription.Comment).
func (s *Server) Subscriptions(ctx context.Context, f ObjectFilter) ([]*Subscription, error) {
	where, args, err := f.clause(subscriptionFilterColumns, nil)
	if err != nil {
		return nil, err
	}
	return s.subscriptions(ctx, s.on(ctx), "list subscriptions", where, args)
}

// Subscriptions lists the database's subscriptions by name, narrowed by f
// as Server.Subscriptions is. They are read through the database's own
// pool, where their comments are.
func (d *Database) Subscriptions(ctx context.Context, f ObjectFilter) ([]*Subscription, error) {
	where, args, err := f.clause(subscriptionFilterColumns, []any{d.Name})
	if err != nil {
		return nil, err
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return d.server.subscriptions(ctx, q, fmt.Sprintf("list subscriptions of database %q", d.Name),
		` AND db.datname = $1::pg_catalog.text`+where, args)
}

// SubscriptionByName reads the database's subscription name — a stored
// name, matched exactly (fold typed input with pgsql.FoldIdent first). One
// the database does not hold is ErrNotFound. Use SubscriptionRef instead
// when only a handle is needed.
func (d *Database) SubscriptionByName(ctx context.Context, name string) (*Subscription, error) {
	s := d.server
	q, err := s.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	readable, err := s.connInfoReadable(ctx, q)
	if err != nil {
		return nil, err
	}
	return readByName(ctx, q, s, func(srv *Server, scan func(...any) error) (*Subscription, error) {
		return scanSubscription(srv, !readable, scan)
	}, subscriptionsSelect(int(s.version), readable)+`
	AND db.datname = $1::pg_catalog.text AND ss.subname = $2::pg_catalog.text`, []any{d.Name, name},
		notFoundf("pgmo: subscription %s not found in database %q", pgsql.QuoteIdent(name), d.Name),
		fmt.Sprintf("read subscription %s of database %q", pgsql.QuoteIdent(name), d.Name))
}

// SubscriptionRef returns a handle for the database's subscription name
// without reading the catalog: Name and Database are set and every other
// field is zero, OID included. It is not interchangeable with
// SubscriptionByName.
func (d *Database) SubscriptionRef(name string) *Subscription {
	return &Subscription{srv: d.server, Name: name, Database: d.Name}
}

// SubscriptionTableState is a subscribed table's synchronization state
// (pg_subscription_rel.srsubstate), the server's code.
type SubscriptionTableState string

const (
	SubscriptionTableInit         SubscriptionTableState = "i" // initializing
	SubscriptionTableDataCopy     SubscriptionTableState = "d" // initial data being copied
	SubscriptionTableFinishedCopy SubscriptionTableState = "f" // copy done, catching up
	SubscriptionTableSynchronized SubscriptionTableState = "s" // caught up, handing over to the apply worker
	SubscriptionTableReady        SubscriptionTableState = "r" // replicating normally
)

// String names the state as the documentation does: "initialize", "data
// copy", "finished copy", "synchronized", "ready"; an unknown code reads
// SubscriptionTableState("x").
func (s SubscriptionTableState) String() string {
	switch s {
	case SubscriptionTableInit:
		return "initialize"
	case SubscriptionTableDataCopy:
		return "data copy"
	case SubscriptionTableFinishedCopy:
		return "finished copy"
	case SubscriptionTableSynchronized:
		return "synchronized"
	case SubscriptionTableReady:
		return "ready"
	}
	return fmt.Sprintf("SubscriptionTableState(%q)", string(s))
}

// SubscriptionTable is one relation a subscription replicates into, and how
// far its initial synchronization is: a table, or from PostgreSQL 19 a
// sequence, which Kind tells apart.
type SubscriptionTable struct {
	sub *Subscription

	// RelationOID, Schema, Name and Kind are the local relation's.
	RelationOID OID
	Schema      string
	Name        string
	Kind        RelationKind

	State SubscriptionTableState

	// LSN is the remote position of the state change in the synchronized
	// and ready states, used to hand the table from its sync worker to the
	// apply worker; 0 in the others.
	LSN LSN
}

// Subscription is the subscription the table was read for.
func (t *SubscriptionTable) Subscription() *Subscription { return t.sub }

// Tables lists the subscription's tables, and from PostgreSQL 19 its
// sequences (state initialize or ready only), by schema and name, with their
// synchronization state (pg_subscription_rel). They are read through the
// subscription's database's pool: the catalog, and the tables, are that
// database's. A subscription created with connect = false has none until
// ALTER SUBSCRIPTION … REFRESH PUBLICATION.
func (s *Subscription) Tables(ctx context.Context) ([]*SubscriptionTable, error) {
	q, err := s.srv.onDatabase(ctx, s.Database)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("list tables of subscription %s in database %q", s.QualifiedName(), s.Database),
		func(scan func(...any) error) (*SubscriptionTable, error) {
			t := &SubscriptionTable{sub: s}
			var kind, state string
			if err := scan(&t.RelationOID, &t.Schema, &t.Name, &kind, &state, &t.LSN); err != nil {
				return nil, err
			}
			t.Kind = RelationKind(kind)
			t.State = SubscriptionTableState(state)
			return t, nil
		}, `SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	c.relkind::pg_catalog.text, sr.srsubstate::pg_catalog.text, sr.srsublsn::pg_catalog.text
FROM pg_catalog.pg_subscription_rel sr
JOIN pg_catalog.pg_subscription ss ON ss.oid = sr.srsubid
JOIN pg_catalog.pg_class c ON c.oid = sr.srrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
WHERE ss.subname = $1::pg_catalog.text
	AND ss.subdbid = (SELECT d.oid FROM pg_catalog.pg_database d WHERE d.datname = pg_catalog.current_database())
ORDER BY n.nspname, c.relname`, s.Name)
}

// ============================================================
// Subscription workers and statistics
// ============================================================

// SubscriptionWorker is one row of pg_stat_subscription: a subscription and
// one of its workers, or the subscription alone (PID 0) when none runs — a
// disabled one, or one between restarts after an error.
type SubscriptionWorker struct {
	// SubscriptionOID and Subscription are the subscription's; Database
	// its database's name.
	SubscriptionOID OID
	Subscription    string
	Database        string

	// WorkerType is "apply", "parallel apply", "table synchronization" or,
	// from PostgreSQL 19, "sequence synchronization" (no RelationOID or
	// LeaderPID); "" when PID is 0. The server reports it from PostgreSQL 17; before,
	// pgmo derives it the same way (a RelationOID is a sync worker's, a
	// LeaderPID a parallel apply worker's).
	WorkerType string

	// PID is the worker's process id, 0 for none; LeaderPID a parallel
	// apply worker's leader apply worker (PostgreSQL 16; 0 otherwise).
	PID, LeaderPID int

	// RelationOID is the table a synchronization worker copies, in the
	// subscription's database (Subscription.Tables names it); 0 for the
	// other workers.
	RelationOID OID

	// ReceivedLSN is the last WAL position received (0 for a parallel
	// apply worker); LatestEndLSN and LatestEndTime the last position
	// reported back to the publisher's WAL sender, and when.
	ReceivedLSN, LatestEndLSN LSN
	LatestEndTime             time.Time

	// LastMessageSendTime and LastMessageReceiptTime are when the
	// publisher sent the last message received, and when it arrived.
	LastMessageSendTime, LastMessageReceiptTime time.Time

	// SampledAt is the server's time of the read.
	SampledAt time.Time
}

// subscriptionWorkersSelect is SubscriptionWorkers' read on server num.
func subscriptionWorkersSelect(num int) string {
	return `SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	COALESCE(` + colSince(num, PostgreSQL17, "st.worker_type", "NULL::pg_catalog.text") + `, ''),
	COALESCE(st.pid, 0), COALESCE(` + colSince(num, PostgreSQL16, "st.leader_pid", "NULL::integer") + `, 0),
	COALESCE(st.relid, 0), st.received_lsn::pg_catalog.text, st.latest_end_lsn::pg_catalog.text, st.latest_end_time,
	st.last_msg_send_time, st.last_msg_receipt_time, pg_catalog.statement_timestamp()
FROM pg_catalog.pg_stat_subscription st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname, st.pid NULLS FIRST`
}

// SubscriptionWorkers returns the cluster's subscriptions and their
// workers, by database, subscription and PID: a row for each worker, and
// one with PID 0 for a subscription none runs for.
func (s *Server) SubscriptionWorkers(ctx context.Context) ([]*SubscriptionWorker, error) {
	return scanRows(ctx, s.on(ctx), "list subscription workers", func(scan func(...any) error) (*SubscriptionWorker, error) {
		var (
			w                               SubscriptionWorker
			latest, sent, received, sampled pgtype.Timestamptz
		)
		if err := scan(&w.SubscriptionOID, &w.Subscription, &w.Database, &w.WorkerType, &w.PID, &w.LeaderPID,
			&w.RelationOID, &w.ReceivedLSN, &w.LatestEndLSN, &latest, &sent, &received, &sampled); err != nil {
			return nil, err
		}
		w.LatestEndTime, w.LastMessageSendTime, w.LastMessageReceiptTime, w.SampledAt = latest.Time, sent.Time, received.Time, sampled.Time
		if w.WorkerType == "" && w.PID != 0 {
			switch {
			case w.RelationOID != 0:
				w.WorkerType = "table synchronization"
			case w.LeaderPID != 0:
				w.WorkerType = "parallel apply"
			default:
				w.WorkerType = "apply"
			}
		}
		return &w, nil
	}, subscriptionWorkersSelect(int(s.version)))
}

// SubscriptionStats is one row of pg_stat_subscription_stats: a
// subscription's error and conflict counters since StatsReset.
type SubscriptionStats struct {
	// SubscriptionOID and Subscription are the subscription's; Database
	// its database's name.
	SubscriptionOID OID
	Subscription    string
	Database        string

	// ApplyErrorCount and SyncErrorCount are the errors applying changes
	// and synchronizing tables; SyncSequenceErrorCount those synchronizing
	// sequences (PostgreSQL 19; 0 before).
	ApplyErrorCount, SyncErrorCount int64
	SyncSequenceErrorCount          int64

	// The conflicts applying changes met, by kind (PostgreSQL 18; 0
	// before): an insert or update violating a unique constraint
	// (InsertExists, UpdateExists), a row to update or delete last changed
	// by another origin (UpdateOriginDiffers, DeleteOriginDiffers) or not
	// found (UpdateMissing, DeleteMissing), and a row violating several
	// unique constraints (MultipleUniqueConflicts). UpdateDeleted is a row to
	// update found deleted by another origin, which RetainDeadTuples tells
	// from a missing one (PostgreSQL 19; 0 before).
	ConflictInsertExists, ConflictUpdateOriginDiffers, ConflictUpdateExists, ConflictUpdateMissing int64
	ConflictDeleteOriginDiffers, ConflictDeleteMissing, ConflictMultipleUniqueConflicts            int64
	ConflictUpdateDeleted                                                                          int64

	// StatsReset is when the counters were last reset; zero for never.
	StatsReset time.Time
}

// subscriptionStatsSelect is SubscriptionStats' read on server num.
func subscriptionStatsSelect(num int) string {
	return `SELECT st.subid, st.subname::pg_catalog.text, db.datname::pg_catalog.text,
	st.apply_error_count, ` + colSince(num, PostgreSQL19, "st.sync_table_error_count", "st.sync_error_count") + `,
	` + colSince(num, PostgreSQL19, "st.sync_seq_error_count", "0::bigint") + `,
	` + colSince(num, PostgreSQL18, "st.confl_insert_exists", "0::bigint") + `,
	` + colSince(num, PostgreSQL18, "st.confl_update_origin_differs", "0::bigint") + `,
	` + colSince(num, PostgreSQL18, "st.confl_update_exists", "0::bigint") + `,
	` + colSince(num, PostgreSQL18, "st.confl_update_missing", "0::bigint") + `,
	` + colSince(num, PostgreSQL18, "st.confl_delete_origin_differs", "0::bigint") + `,
	` + colSince(num, PostgreSQL18, "st.confl_delete_missing", "0::bigint") + `,
	` + colSince(num, PostgreSQL18, "st.confl_multiple_unique_conflicts", "0::bigint") + `,
	` + colSince(num, PostgreSQL19, "st.confl_update_deleted", "0::bigint") + `,
	st.stats_reset
FROM pg_catalog.pg_stat_subscription_stats st
JOIN pg_catalog.pg_subscription ss ON ss.oid = st.subid
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
ORDER BY db.datname, st.subname`
}

// SubscriptionStats returns every subscription's counters, by database and
// name.
func (s *Server) SubscriptionStats(ctx context.Context) ([]*SubscriptionStats, error) {
	return scanRows(ctx, s.on(ctx), "list subscription statistics", func(scan func(...any) error) (*SubscriptionStats, error) {
		var (
			st    SubscriptionStats
			reset pgtype.Timestamptz
		)
		if err := scan(&st.SubscriptionOID, &st.Subscription, &st.Database, &st.ApplyErrorCount, &st.SyncErrorCount, &st.SyncSequenceErrorCount,
			&st.ConflictInsertExists, &st.ConflictUpdateOriginDiffers, &st.ConflictUpdateExists, &st.ConflictUpdateMissing,
			&st.ConflictDeleteOriginDiffers, &st.ConflictDeleteMissing, &st.ConflictMultipleUniqueConflicts,
			&st.ConflictUpdateDeleted, &reset); err != nil {
			return nil, err
		}
		st.StatsReset = reset.Time
		return &st, nil
	}, subscriptionStatsSelect(int(s.version)))
}
