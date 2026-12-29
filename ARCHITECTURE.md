# pgmo architecture

The API map, feature map, errors and connection internals of pgmo, modelled on
gosmo's `ARCHITECTURE.md` (`~/go/gosmo`, at the baseline in `CLAUDE.md`).

Sections state why the code is shaped as it is. What is still to be written is
in `~/go/pgms/docs/open-threads.md` and `OPEN-THREADS.md`.

## Version gating

Floor: **PostgreSQL 15** (`MinimumServerVersion = 150000`). Columns, views and
syntax added after the floor are gated through `version_gate.go` and pinned
three ways, as gosmo: an offline test per gate, a `testdata/version_gates/*.sql`
file with the exact catalog text, and the live sweep on pg15 (§ Version sweep).

`version_gate.go` (landed P1.4.1): `ServerVersion` is a `server_version_num`
(major×10000 + minor; `PostgreSQL15`…`PostgreSQL19`, `Major`/`Minor`/`String`).
`atLeast`/`before` are the only comparisons, with 0 (never read) counting as
newest; `colSince` substitutes a typed expression (`NULL::bigint`, `false`) so
the scan list never changes; `hasColumnSince` is for a term that must be
dropped rather than substituted. The `Server`/`Database` method forms arrive
with those types (P2).

`colUntil` is colSince's mirror for a removed column (P1.4.2); a rename is a
`colSince` whose zero is the old name. `extensionAtLeast` gates an extension's
columns on its installed `extversion`, which survives `pg_upgrade` unchanged,
so `pg_stat_statements` 1.10 can sit on a 17 server.

The inventory (landed P1.4.2) is `version_gate_inventory_test.go`, written by
hand from the lab catalogs, never from call sites: `catalogGates` (relation or
column, `since`, `until`), `statementGates` (a probe and the SQLSTATE an older
server raises), `extensionGates` (`pg_stat_statements` by extension version)
and `stableColumns`. `live_version_gates_test.go` asks the connected server
about every entry, both directions; it passes on pg15–pg19. The headlines:

| Since | What |
|---|---|
| 16 | `pg_stat_io`; `pg_auth_members.inherit_option`/`set_option`/`oid` and `GRANT … WITH INHERIT/SET`; `EXPLAIN (GENERIC_PLAN)`; `pg_create_subscription`, `pg_use_reserved_connections`; `daticurules`/`collicurules`; `pg_stat_all_tables.last_seq_scan`…, `pg_stat_all_indexes.last_idx_scan`, `pg_stat_database_conflicts.confl_active_logicalslot` |
| 17 | `pg_stat_checkpointer`, and `pg_stat_bgwriter` loses its checkpoint and backend counters; `daticulocale`→`datlocale`, `colliculocale`→`colllocale`; builtin collation provider; `MERGE … RETURNING`; `EXPLAIN (SERIALIZE, MEMORY)`; `pg_maintain` and the MAINTAIN privilege; replication-slot failover columns; `pg_stat_progress_vacuum` sizes dead items in bytes (`num_dead_tuples`→`num_dead_item_ids`, `max_dead_tuples` gone) and reports index progress |
| 18 | virtual generated columns; `pg_stat_io.op_bytes` → `read_bytes`/`write_bytes`/`extend_bytes`; `pg_stat_wal` loses its write/sync counters; `conenforced`/`conperiod`; `relallfrozen`; `pg_signal_autovacuum_worker`; default privileges on large objects; `delay_time` in vacuum and analyze progress; `pg_stat_all_tables.total_*_time`; `pg_stat_checkpointer.num_done`/`slru_written` |
| 19 | `pg_stat_progress_repack`, over which `pg_stat_progress_cluster` is now a view; `pg_stat_subscription_stats.sync_error_count` → `sync_table_error_count`, plus `sync_seq_error_count` and `confl_update_deleted`; `puballsequences`, `pg_publication_rel.prexcept`; `subserver`, `subretaindeadtuples`, `submaxretention`, `subretentionactive`, `subwalrcvtimeout`; `fdwconnection`; `CREATE AGGREGATE (SUPPORT)`; wait event type `BufferPin` → `Buffer`; `pg_stat_lock`, `pg_stat_recovery`, `pg_stat_autovacuum_scores`; `REPACK`; `EXPLAIN (IO)` |
| ext | `pg_stat_statements` 1.11 renames `blk_*_time` → `shared_blk_*_time` and adds `local_blk_*_time`, `jit_deform_*`, `stats_since`; 1.12 adds `wal_buffers_full`, `parallel_workers_*`; `jit_*` is 1.10, `*_exec_time` 1.8 |

Ungated, though the plan listed them: `pg_stat_progress_copy` (14) and
`pg_database.datlocprovider` (15) are at or below the floor;
`pg_stat_activity` and `pg_stat_replication` have identical columns on 15–19
(held by `stableColumns`) — only their values drift (`backend_type` gains
`slotsync worker` in 17, `io worker` in 18).

The guards (landed P1.4.3) read the source, so they cover gates no test
reaches. `TestVersionGatesGoThroughAtLeast` (`version_gate_test.go`) refuses
a version compared outside `version_gate.go` — an ordering, `== 0`, equality
with a release constant, an extension version compared as text — and a gate
on `PostgreSQL15` or below or on a non-constant version.
`TestEveryVersionGateIsInTheInventory` holds each call site to the inventory:
a `colSince` column to an entry with that `since`, a rename's substitute to one
with that `until`, a `colUntil` column to its `until`, an `atLeast`/`before`/
`hasColumnSince` release to something that changes in it, an
`extensionAtLeast` version to an extension gate. `version_gate_golden_test.go`
renders each builder in `goldenQueries` at 15–19 into
`testdata/version_gates/<name>.sql` (`go test -run
TestGatedQueriesMatchTheirGoldenFiles -updategolden`, then read the diff),
checks every rendering against `catalogGates`, the select-list arity across
releases, and that every gate call site has a golden query. A new gated read
adds its builder to `goldenQueries` in the same change. Each guard has a
fixture self-test as well. The gated reads are `databaseSelect`
(`testdata/version_gates/database.sql`, P4.1), `roleSelect`
(`role.sql`, P4.2), `constraintsQuery` (`constraint.sql`, P4.4) and
`collationSelect` (`collation.sql`, P4.11). The inventory check reads `true`/`false` as the boolean
literals they are, not as column references (`boolLiteral`).

## Class map

The exported types of pgmo, `pgsql`, `pgmotest` and `version`, as Mermaid
class diagrams in [`diagram/`](diagram/): fields, methods (without `ctx` and
the `error` result), the types a field holds (`-->`) and those a method
returns (`..>`).

| Diagram | Covers |
|---|---|
| [`01-connection.mmd`](diagram/01-connection.mmd) | Connecting, sessions and notifications |
| [`02-server.mmd`](diagram/02-server.mmd) | The Server, settings and tablespaces |
| [`03-internals.mmd`](diagram/03-internals.mmd) | Querier, pools, errors, script mode and identity |
| [`04-security.mmd`](diagram/04-security.mmd) | Roles, privileges, row-level security and schemas |
| [`05-database.mmd`](diagram/05-database.mmd) | The Database, search, dependencies and catalog snapshot |
| [`06-tables.mmd`](diagram/06-tables.mmd) | Tables, indexes, statistics, rules and triggers |
| [`07-views-types.mmd`](diagram/07-views-types.mmd) | Views, sequences, types and domains |
| [`08-programmability.mmd`](diagram/08-programmability.mmd) | Routines, languages, casts, operators, collations and text search |
| [`09-extensions-foreign.mmd`](diagram/09-extensions-foreign.mmd) | Extensions and foreign data |
| [`10-scripter.mmd`](diagram/10-scripter.mmd) | The Scripters |
| [`11-monitoring.mmd`](diagram/11-monitoring.mmd) | Activity, statistics, progress and health |
| [`12-log-explain.mmd`](diagram/12-log-explain.mmd) | Server log and EXPLAIN |
| [`13-maintenance-copy.mmd`](diagram/13-maintenance-copy.mmd) | Maintenance and COPY |
| [`14-replication-cron.mmd`](diagram/14-replication-cron.mmd) | Replication and pg_cron |
| [`15-kits.mmd`](diagram/15-kits.mmd) | pgmotest, pgsql and version |

How they relate:

```mermaid
flowchart TB
    subgraph A0["Connecting and the server"]
        direction TB
        N01["01 · Connecting, sessions and notifications"]
        N02["02 · The Server, settings and tablespaces"]
        N03["03 · Querier, pools, errors, script mode and identity"]
    end
    subgraph A1["A database and its objects"]
        direction TB
        N04["04 · Roles, privileges, row-level security and schemas"]
        N05["05 · The Database, search, dependencies and catalog snapshot"]
        N06["06 · Tables, indexes, statistics, rules and triggers"]
        N07["07 · Views, sequences, types and domains"]
        N08["08 · Routines, languages, casts, operators, collations and text search"]
        N09["09 · Extensions and foreign data"]
        N10["10 · The Scripters"]
    end
    subgraph A2["Operations"]
        direction TB
        N11["11 · Activity, statistics, progress and health"]
        N12["12 · Server log and EXPLAIN"]
        N13["13 · Maintenance and COPY"]
        N14["14 · Replication and pg_cron"]
    end
    subgraph A3["Helper packages"]
        direction TB
        N15["15 · pgmotest, pgsql and version"]
    end

    N01 -- "opens" --> N02
    N02 -- "reads and writes through" --> N03
    N02 -- "owns databases" --> N05
    N02 -- "owns roles" --> N04
    N02 -- "reads activity and statistics" --> N11
    N02 -- "reads the server log" --> N12
    N02 -- "reads replication and pg_cron" --> N14
    N05 -- "owns schemas, policies, privileges" --> N04
    N05 -- "contains tables" --> N06
    N05 -- "contains views and types" --> N07
    N05 -- "contains routines and operators" --> N08
    N05 -- "contains extensions and foreign data" --> N09
    N05 -- "is scripted by" --> N10
    N05 -- "explains queries" --> N12
    N05 -- "maintains and copies" --> N13
    N05 -- "holds publications" --> N14
    N15 -- "fakes the Querier" --> N03
    click N01 href "diagram/01-connection.mmd"
    click N02 href "diagram/02-server.mmd"
    click N03 href "diagram/03-internals.mmd"
    click N04 href "diagram/04-security.mmd"
    click N05 href "diagram/05-database.mmd"
    click N06 href "diagram/06-tables.mmd"
    click N07 href "diagram/07-views-types.mmd"
    click N08 href "diagram/08-programmability.mmd"
    click N09 href "diagram/09-extensions-foreign.mmd"
    click N10 href "diagram/10-scripter.mmd"
    click N11 href "diagram/11-monitoring.mmd"
    click N12 href "diagram/12-log-explain.mmd"
    click N13 href "diagram/13-maintenance-copy.mmd"
    click N14 href "diagram/14-replication-cron.mmd"
    click N15 href "diagram/15-kits.mmd"
```

## Architecture

```
github.com/radix29/pgmo
├── (root)      package pgmo — Server, Database, every object family, Scripter, monitoring
├── pgsql/      stdlib-only text layer: QuoteIdent, QualifiedName, QuoteLiteral, Spans (lexer), CommentSafe
├── pgmotest/   test kit for callers: a scripted fake of pgmo's Querier
├── version/    pgmo's version metadata
├── diagram/    Mermaid class diagrams (00-map.mmd + one per group)
├── examples/   runnable programs (see examples/README.md; none yet)
└── testdata/   version_gates/, configurations/, replication/ fixtures
```

### Connecting and the `Server` object

`Connect(ctx, ConnectionOptions, ...ServerOption)` builds a `pgxpool.Config` (pgx's
`ParseConfig`, which already honours libpq service files, `.pgpass` and `PG*`
variables), validates pgmo's fields first, and opens the pool for the
requested database. `NewServer(ctx, Querier, ...ServerOption)` wraps an existing pool or other
`Querier` (below); `Server.Pool()` returns a pool. The `ServerOption`s are the
per-database limits (below) and `WithPoolConfig`, which hands the caller each
`pgxpool.Config` `Connect` builds, before it is opened, for what
`ConnectionOptions` has no field for: a tunnel's `DialFunc` keeps `Connect`'s
SASLprep retry, host choice and per-database options, which a pool given to
`NewServer` does without (`pool_config_test.go`).

`Server` (`server.go`, landed P2.2.1) holds the pool, `Version()` (the
`server_version_num` read once, through `pg_catalog.current_setting`, by the
one constructor `newServer`) and a lifetime context (`Context()`, cancelled by
`Close`), as gosmo's. A server below `MinimumServerVersion` is refused with
`ErrUnsupportedVersion` (`checkServerVersion`, which lives in
`version_gate.go`: it is the one comparison against the floor, which the gate
guard refuses elsewhere). `Connect` validates the options before dialling
(`pgxpool.NewWithConfig` dials nothing; the version read makes the first
connection) and closes its pool on any failure; `NewServer` leaves the
caller's pool open on failure and takes ownership on success. Unlike gosmo,
`Close()` returns nothing, as `pgxpool.Pool.Close` does; it is idempotent.
Errors: `pgmo: connect: …` / `pgmo: new server: …` (options refusals keep
`pgmo: connection options: …` alone). gosmo's `bound` (every statement also
cancelled by `Close`) is on every read and write path.
`server_test.go` drives `Connect`/`NewServer` offline against a pgproto3 fake
backend (simple protocol), so the refusal of an old server and the pool being
closed (its session `Terminate`d) are tested without a pre-15 cluster;
`TestLiveServerConnect`/`TestLiveNewServer` pass on pg15 and pg18.

`Server.Endpoint()` (`endpoint.go`) is the server connected to. pgx keeps the
whole host list in its configuration and does not say which host answered, so
over several hosts `Connect` first makes one connection to learn it, then
opens its pool on that host alone; `serverConfig` pins every later pool and
`OpenSession` to it (`ConnectionOptions.PinnedTo`, exported for a caller's own
second connection or a client tool). A `Server` therefore never reads two
servers, and does not follow a failover: that takes a new `Connect`.
`NewServer` pins nothing: its `Endpoint` is its configuration's only one, or
zero.

`ConnectionOptions` (`connection.go`, landed P2.1.1) is one field per libpq
parameter — `Host` (comma list), `Port`, `Database`, `User`, `Password`,
`Service`, `SSLMode`, `SSLRootCert`, `SSLCert`/`SSLKey`, `ApplicationName`,
`ConnectTimeout`, `TargetSessionAttrs` — plus `Params` (runtime parameters;
a key a field controls is refused) and `ConnString` (keyword/value or URI).
An empty field defers along libpq's order: field → `ConnString` → service
file → `PG*` → `.pgpass`. `SSLMode` and `TargetSessionAttrs` are typed
strings whose constants are tested against what `pgconn.ParseConfig` accepts.

Resolution (`connection_dsn.go`, landed P2.1.2): `poolConfig` validates the
fields first — each refusal is `ErrInvalidRequest` naming the field
(`ConnectionOptions.Port 70000 is outside 1-65535`) — then writes every set
field but `Password` *after* `ConnString`, in its own form (quoted
keyword/value, or percent-encoded URI query parameters), and hands the result
to `pgxpool.ParseConfig`. pgx keeps the last value of a repeated keyword, and a
URI query parameter over the URI's authority, so the field wins; pgx then
applies service file → `PG*` → `.pgpass` beneath. `Password` is set on the
parsed config instead (it outranks every source anyway), so it is never in a
string pgx could quote. A parse failure keeps pgx's redacted text and cause
(`fs.ErrNotExist` for a missing CA file) but not the `*pgconn.ParseConfigError`,
whose `ConnString` field is unredacted. `application_name` defaults to `pgmo`
when nothing names one.

`Params` takes setting names only (`[A-Za-z0-9_.]`), case-insensitively
refusing a field's keyword, a key given twice in different case, and
`connectionKeywords` — what pgx/pgxpool read themselves (`passfile`,
`pool_max_conns`, …) plus `options`, `replication` and URI `ssl`; those go in
`ConnString`. `TestConnectionKeywordsAreNotRuntimeParams` holds that list to
pgx.

Where pgx differs from libpq (accepted, not worked around): no system-wide
service file (`PGSYSCONFDIR`); one `.pgpass` lookup, for the first host, in a
multi-host connection; `sslmode` is not checked when the host is a Unix
socket; `servicefile` is accepted in the connection string; `sslrootcert` is
read while parsing in every `sslmode`, so a missing file fails even under
`disable`/`allow`/`prefer`/`require`, where libpq ignores it (checked with
psql 2026-11-21; pinned by `TestMissingRootCertFailsInEveryMode`).

The DSN tests assert what pgx parses, not the text pgmo writes (P2.1.3,
gosmo's lesson): `TestEveryFieldReachesPgx` sets each field over no
`ConnString` and over both forms naming another value — the file fields over
`ConnString` names of missing files — and must name every field, so a new
one not written into the string fails; `TestTLSReachesPgx` holds each
`sslmode`, with and without a root file, to its dial plan (primary and
fallback `tls.Config`s, `RootCAs`); `TestHostsReachPgx` covers host lists,
IPv6 literals, socket directories and `Port` across hosts.

Text in and out (`connection_string.go`, added for pgMS's Connect dialog,
P7.5): `ParseConnectionString` reads keyword/value or URI text into the
fields (runtime parameters to `Params`, whatever no field holds — a
connection keyword such as `passfile`, or hosts on different ports — left in
`ConnString`) without resolving anything; `ConnectionString(mask)` writes
`ConnString` with the fields over it as one keyword/value string, quoted only
where libpq needs it, the password as `MaskedPassword` on request. A parse
error says where the fault is ("keyword 2", "the port") and never quotes the
text there, which may be a piece of an unquoted password.
`ConnStringKeywords` lists what `ConnString` sets, and `IsConnectionKeyword`
says which of those are safe to show for the same reason. The parser
is pgx v5.13.0's keyword/value and URI parsers ported (pgx exports neither
without its env/service/passfile merge). `TestConnectionStringAgreesWithPgx`
is the oracle: pgx's `ParseConfig` of the input, of the parsed fields and of
the written text must name the same hosts, ports, database, user, password,
TLS plan and runtime parameters.

### Per-database pools

Landed P2.2.3 (`database_pools.go`). PostgreSQL binds a session to one
database, so this replaces gosmo's `USE [db]` and `perDatabaseExec`.
`newServer` reads `current_database()` with the version (`versionQuery`, one
round trip; `CurrentDatabase()`). `DatabaseQuerier(name)` is lookup-free: the
Server's own `Querier` for `CurrentDatabase`, else a handle that **leases**
that database's `Querier` from `Server.pools` for each statement — opening it
on the first, reopening it after an eviction — so the handle stays valid until
`Close`. Later `Database` handles (P3) read through it.

How another database is opened, in order: `WithDatabaseOpener`; else, after
`Connect`, its `ConnectionOptions` resolved again with `Database` replaced (so
a `.pgpass` line for that database applies, as in libpq); else, over a
`*pgxpool.Pool`, `pool.Config()` with the database replaced (hooks kept: a
`BeforeConnect` IAM token works for every database); else `ErrUnsupported`
(a single connection or a transaction cannot be cloned). A failed open is not
cached, but the statements already waiting on it share its error — unless it
failed because the opening statement's context ended, when one of them opens
again; a missing database fails the statement with the server's `3D000`.

Limits (settled 2026-11-21):

| Limit | Default | Option | Why |
|---|---|---|---|
| other databases open at once | 8 (`DefaultMaxDatabasePools`) | `WithMaxDatabasePools(n ≥ 1)` | an Object Explorer rarely has more expanded; reopening is cheap |
| connections per derived pool | 4 (`DefaultDatabasePoolMaxConns`), never above the Server's own `MaxConns` | `WithDatabasePoolMaxConns(n ≥ 1)` | 8 × 4 = 32 sessions beyond the Server's own pool, inside the default `max_connections` of 100 |
| eager connections per derived pool | 0 (`MinConns`, `MinIdleConns` cleared) | — | a pool opened for one read must not dial ahead, nor redial after eviction |

Eviction is least-recently-used (a lease counter) and **only of idle
entries**: no lease in flight and nothing holding a connection — a pool's
`Stat().AcquiredConns() == 0` (open `Rows`, a `Row` not yet scanned, a `Tx`
all hold one), or an opener's `Querier` with `Idle() bool` (pgmotest's
`Fake`); any other opener `Querier` is never evicted. The lease covers the
window from lookup to the pool call returning, after which a held connection
shows in `AcquiredConns`, so a pool is never closed under a statement. The
cap is therefore **soft**: when every open entry is busy another database
opens anyway, and the map shrinks back at the next open or lease end. Victims
are closed outside `Server.mu`; an open runs outside it too (per-entry
`ready` channel), so one slow dial does not block other databases.
`Close` closes every entry, then the Server's own `Querier`; a handle then
fails with `ErrInvalidRequest`, and an open still in flight closes its own
result.

Tests: `database_pools_test.go` drives real pgxpool pools against the
pgproto3 fake backend (a session per database and only on the first
statement, exact names, LRU of idle entries, busy entries kept over the cap,
reopen, caps and hooks of derived pools, Close, refusals); pgmotest's
`TestDatabasePoolsUnderConcurrency` runs 16 goroutines over 5 databases under
a cap of 2 with `-race`; `TestLiveDatabasePools` checks sessions in
`pg_stat_activity` on pg15–pg18.

### The `Querier` seam

Landed P2.2.2 (`querier.go`). pgmo's reads and writes go through `Querier`
— pgx's `Exec`, `Query`, `QueryRow`, `CopyFrom` and `Begin`, with pgx's
signatures — satisfied by `*pgxpool.Pool`, `*pgxpool.Conn`, `*pgx.Conn` and
`pgx.Tx` (compile-time asserted, so a pgx change breaks pgmo's build, not a
caller's). `Server` holds a `Querier`; `NewServer(ctx, Querier)` takes any of
them (a nil one, or a nil pointer in one, is refused with
`ErrInvalidRequest`). `Server.Querier()` returns it; `Server.Pool()` is the
same value as a `*pgxpool.Pool`, nil over anything else. `Close` ends it as
its type is ended (`releaseQuerier`): `Close()` on a pool or the fake,
`Close(ctx)` on a `*pgx.Conn`, `Release()` on a `*pgxpool.Conn`; a `pgx.Tx`
stays its caller's to end. A Server over one session is not safe for
concurrent use. `TestNewServerOverAConn`, `TestCloseLeavesATransactionToTheCaller`
offline; `TestLiveNewServerOverOneSession` on pg15 and pg18.

`pgmotest` (`pgmotest/pgmotest.go`) is a scripted `Querier`, gosmotest's
shape over pgx instead of a `database/sql` driver: `New(t)`, `On`/`OnExec`
(first rule whose text contains the match), `OnRegexp`, `OnFunc` (test rules
in order, before the defaults, matched outside the Fake's lock; each returns
the Fake so rules chain), `Rows`/`Fail`/`Tag` or a `Result` literal,
`Queries()`, `TxLog()` (pgx's own transaction statements only),
`Query.Bound()` (each `$N` the lexer finds replaced by its argument's
literal) and `Query.String()`, `Server()`. gosmotest's `Sets` has no
counterpart (a pgx `Query` returns one result), nor its `Connect`: a Server
closes its Querier, and pgmo code is handed a Server rather than dialling
one. Fidelity to pgx, each pinned by a test:

- rows are encoded under their column type (`Result.Types`, else pgx's type
  for the first non-nil value) and scanned with pgx's own scan plans, so a
  NULL into `*string` or an out-of-range integer fails as on a connection;
  `QueryRow` gives `pgx.ErrNoRows`; `Result.Err` with no rows fails `Query`,
  after rows ends them through `rows.Err`;
- pgx's leading options are applied as pgx applies them (`NamedArgs`
  rewritten; exec modes and, on `Query` only, result formats dropped);
- `Begin`/`Commit`/`Rollback` and savepoints are recorded as pgx's own
  statements (`begin`, `savepoint sp_N`, `release savepoint sp_N`, `rollback
  to savepoint sp_N`, `commit`, `rollback`), numbered per transaction
  (`Query.Tx`), with pgx's `ErrTxClosed` and `ErrTxCommitRollback`;
  `CopyFrom` as pgx's `copy … from stdin binary;` with its rows;
- a statement under a context already done is not sent (the context's
  error, not recorded); `Hold(release, r)` keeps an answer back until
  `release` is closed, or answers 57014 (`Canceled()`) when the statement's
  context ends, as a connection pgmo opened does (§ Cancel);
- rows never closed and transactions never ended fail the test at cleanup.

The version read (`versionQuery` in `server.go`: version and
`current_database()`) has a default rule answered from `Fake.Version` and
`Fake.CurrentDatabase` (`DefaultDatabase` `postgres`); a change to that read
keeps the rule in step. Every other database is a `Fake` of its own
(`Fake.Database(name)`: own rules and `Queries`, `Opens()` counted);
`Fake.Server(opts...)` wires it in through `WithDatabaseOpener`, which hands
the Server a new handle on that Fake per open, as a new pool. The Server
closes an evicted Querier outside its lock, so a reopen can overtake the
close: the handle closes only itself, and the Fake is `Closed()` while no
handle is open (`TestReopenOvertakesTheClose`; with the shared Fake returned,
`TestDatabasePoolsUnderConcurrency` failed intermittently with "closed pool").

### Sessions and notices

Landed P2.2.6 (`session.go`). pgx calls a connection's `OnNotice` from the
goroutine reading it, as each `NoticeResponse` is read, so a notice is
handled before the `DataRow`, `CommandComplete` or `ErrorResponse` the
server sent after it — in order with results by construction. But the hook
is fixed in the `pgconn.Config` at dial time and receives only the
`*PgConn`, so a pool cannot route one session's notices to one consumer.
Hence **`Server.OpenSession(ctx, database, SessionHandlers) (*pgx.Conn, error)`**:
a dedicated connection, outside the Server's pools, whose notices go to
`SessionHandlers.OnNotice` and whose LISTEN/NOTIFY notifications to
`OnNotification` (either may be nil; without the second pgx buffers
notifications without limit until `WaitForNotification` takes them). It is what a
query window needs (pgMS P9.4: one session per tab, session state kept,
notices shown with results); the caller owns it and closes it, and
`Server.Close` does not.

- Opened from `serverConfig` (shared with `databasePoolConfig`): `Connect`'s
  options re-resolved with `Database` replaced, else the wrapped pool's
  `Config()`; over anything else `ErrUnsupported`. A `DatabaseOpener` is not
  used — it returns `Querier`s, not configurations. `""` is
  `CurrentDatabase`.
- Run as pgxpool runs a new connection: `ConnectTimeout` defaulted to two
  minutes, `BeforeConnect` on the copy, `AfterConnect` after (its failure
  closes the session). An `OnNotice` or `OnNotification` already in the
  configuration is kept and called first (`chainNotices`,
  `chainNotifications`).
- After `Close`: `ErrInvalidRequest`. Errors are prefixed
  `pgmo: open session on "db": `.

Tests: `session_test.go` against the pgproto3 fake backend (a scripted
`respond` answers notices between rows and before an error): order with
rows, completion and error; isolation between two sessions and from the
pool; no handler; the database dialled; outside the pools and left open by
`Server.Close`; hooks and the configured `OnNotice` over `NewServer`; a
failing `AfterConnect` closes the session; `ErrUnsupported` over a
`*pgx.Conn` (8 mutations, all caught). `TestLiveSessionNotices`: a
`pg_temp` PL/pgSQL function raising per row, `INFO`/`WARNING` before
`RAISE EXCEPTION` (codes `00000`/`01000`, `DETAIL`, `HINT`, `Where`), the
pool's notices not reaching the handler — green on pg15–pg18.

**`Server.OpenListener(ctx, database, handler)`** (`listener.go`) is a session
that only listens. Nothing reads an idle `OpenSession`, so its notifications
wait for its next statement; a `Listener`'s goroutine owns its session and reads
it all the time, breaking off to run `Listen` and `Unlisten` (several channels
in one message, so all or none). It ends with `Close`, with the Server's (unlike
an `OpenSession`), or when the connection is lost: `Done`, then `Err`.

- **The wait is broken off by a read deadline, not a context.** Under
  `UseCancelRequests` a context ending sends a cancel request and waits for the
  statement's answer; an idle session has none, so the wait would last
  `cancelFallback` and take the session with it. pgconn keeps a session whose
  read timed out, and what it had read of a message.
- A channel name is exact, and one over 63 bytes is refused: LISTEN would cut it
  with a notice and listen to another channel.

Tests: `listener_test.go` (arrival while idle, a change while waiting with no
cancel request and well under `cancelFallback`, refusals, each way to end);
`TestLiveListener` on pg15 and pg19.

### Cancel

Landed P2.2.7 (`cancel.go`). A statement's context ending while the server
runs it — a Cancel button, a deadline — is a cancel. pgx's default
(`DeadlineContextWatcherHandler`) returns at once and closes the session,
sending a cancel request on its way out (`asyncClose`): the statement stops
but the session goes, with its `SET`s, temporary tables and transaction,
and a pool dials again. Checked on pg15 and pg18 (2026-11-21).

pgmo answers it as psql does instead: **`UseCancelRequests(*pgconn.Config)`**
installs `cancelHandler` — a cancel request on a
separate connection (TLS when the session is encrypted, as libpq 17), then
the session waits for the server's answer: the statement fails with **57014**
(`IsQueryCanceled`) and the session is left idle, or in a failed transaction
(`TxStatus` `'E'`) when the statement was in one. If the server has not
answered within `cancelFallback` (5 s) the net.Conn deadline fires and the
session is closed after all, so a dead network still ends the call.

- `poolConfig` sets it, so it covers everything built from
  `ConnectionOptions`: `Connect`'s pool, `DatabaseQuerier`'s derived pools and
  `OpenSession`'s sessions. A pool given to `NewServer` keeps its own
  configuration, and so does what pgmo opens from it (derived pools,
  sessions); its owner calls `UseCancelRequests` on its
  `ConnConfig.Config` to opt in.
- The server reports the cancel as 57014 alone, not as a context error.
  pgmo's statement helpers join `ctx.Err()` to a 57014 that `ctx` caused
  (`cancelCause`), so a caller tells "I cancelled" by
  `errors.Is(err, context.Canceled)` (or `DeadlineExceeded`) as under pgx's
  default; a 57014 with `ctx` still live (`statement_timeout`,
  `pg_cancel_backend`) is left alone. A raw session from `OpenSession` gives
  the 57014 alone: test `IsQueryCanceled`.
- 57014 is not retryable (§ Retry of reads). A cancel request is racy by
  nature: it may land after the statement ended. So the session is not used
  again until the server has acknowledged the request (closed its
  connection, the backend signalled) and `cancelSettle` (100 ms) has passed,
  bounded by `cancelFallback`. pgx's own
  `CancelRequestContextWatcherHandler` drops the wait when the statement
  ends and only pauses 100 ms: a server slower than that to act on the
  request cancelled the session's **next** statement
  (`TestLateCancelSparesTheNextStatement`, 2026-12-22). The cost: a
  statement that finished as it was cancelled, with cancel requests
  unanswered (a firewall), returns up to `cancelFallback` later
  (`TestUnansweredCancelRequestIsBounded`).
- `ConnectTimeout` bounds the dial, TLS and login of every connection pgmo
  opens and leaves no deadline on the socket (`connect_timeout_test.go`), so
  gosmo's `a95f5e3` connector has no counterpart here. It does not bound the
  version read, which is `ctx`'s.
- A context already done sends nothing: pgx returns its error before
  writing, and pgmotest's `Fake` does the same.

Tests: `cancel_test.go` against the pgproto3 fake backend (each session its
own process ID and key; `sleep` runs until a cancel request names it): the
pool's session kept through `queryRowScan`, `query` and `execScan`, by cancel
and by deadline; an `OpenSession` session and another database's pool kept;
the fallback closing the session when the server ignores the cancel;
`NewServer` keeping pgx's default unless `UseCancelRequests` was set;
`cancelCause` (9 mutations, all caught). pgmotest's `Hold` answers 57014 when
the statement's context ends (`TestHoldIsCancelledAsOnAConnection`).
`TestLiveCancel` cancels `pg_sleep(60)` on the pool (same backend PID after,
`pg_stat_activity` idle), another database's pool, a session (temporary table
kept) and inside a transaction (status `'E'`, rollback works) — green on
pg15–pg18, and fails with `UseCancelRequests` removed from `poolConfig`.

### Client encoding

`UseUTF8(*pgconn.Config)` (`client_encoding.go`) asks for `client_encoding =
UTF8` at startup, so the server converts a database of another encoding; pgx
sets none, and the server then speaks the database's own, whose bytes a Go
string holds as they come (2026-12-25: a LATIN1 database's names were not
found, and text written was stored as other text). `poolConfig` calls it; a
caller's own pool opts in, as with `UseCancelRequests`. A `client_encoding` the
caller names is kept. In a SQL_ASCII database the hook sets it back to
SQL_ASCII: the server cannot convert there and refuses to send a value that is
no UTF-8, which would fail a whole listing. Tests: `TestClientEncoding`,
`TestUseUTF8KeepsAfterConnect`, `TestLiveClientEncoding` (pg15–pg18).

### Name resolution (`search_path`)

Landed P2.2.4. pgmo never sets or trusts the session's `search_path` — it is
the caller's (a `Params` entry, the role's or database's default, or a `SET`
on a wrapped session). Every name a read resolves is written through its
schema instead, because the alternatives do not hold (checked on pg15 and
pg18):

- a schema listed ahead of `pg_catalog` shadows a bare function, relation or
  type — including types in casts and typed literals (`::text`, `::int4`,
  `::bool`, `::regclass`, `::json`, `date '…'`); only the grammar's keyword
  types (`integer`, `bigint`, `smallint`, `boolean`, `numeric`, `decimal`,
  `real`, `double precision`, `float`, `char`/`character`/`varchar`, `bit`,
  `interval`, `time`, `timestamp`) are mapped to `pg_catalog` by the parser;
- a temporary table shadows a bare catalog relation even under
  `search_path = ''` (`pg_temp` is searched first for relations), so pinning
  `search_path` at run time would not be enough, besides costing a round trip
  per read or changing the caller's session.

`TestCatalogReadsAreSchemaQualified` (`search_path_test.go`) reads every SQL
literal in the package's source through `pgsql.Spans` and flags a bare
function call, a bare relation after `FROM`/`JOIN`, any other bare `pg_`
name, and a cast or typed literal of a non-keyword type; CTE names, aliases
and grammar constructs (`COALESCE(`, `EXTRACT(… FROM …)`, `IS DISTINCT FROM`)
are exempt. `TestUnqualifiedNameScan` pins what it flags.
`TestLiveReadsIgnoreTheSessionSearchPath` connects under a `search_path`
whose look-alike `current_setting`/`current_database` would report
PostgreSQL 9.6 and checks `Version()`/`CurrentDatabase()` are the real ones.
Operators are not qualified (`OPEN-THREADS.md` § Name resolution).

### Source of truth (`pg_catalog`)

Landed P3.2. Every read pgmo makes goes to `pg_catalog`. `information_schema`
is the SQL standard's portable view, and on PostgreSQL it loses what a
management library needs (each point checked on pg15 and pg18):

- **It shows only what the role may use.** A table in a schema the role has
  `USAGE` on, with no privilege on the table itself, is in `pg_class` and
  missing from `information_schema.tables` and `.columns`. pgmo has to
  identify, list and drop objects whatever the role's privileges on them.
- **It covers only the standard's objects.** Materialized views are not in
  `information_schema.tables`. Indexes, extensions, publications and a
  relation's owner are not in it at all.
- **It has no OIDs, and it keys on names the standard assumes are unique.**
  `(constraint_schema, constraint_name)` is not unique in PostgreSQL: two
  tables' `CHECK` constraints with the same name come back from
  `constraint_column_usage` as one constraint over both tables' columns.
  Overloads are told apart only by `specific_name` (`name_oid`).
- **It names types the standard's way** (`ARRAY`, `USER-DEFINED`,
  `character varying`), not as `format_type` does.

It does not truncate names. `sql_identifier` is a domain over `name`, so it
has the same 63-byte limit as the catalog.

`TestCatalogReadsUsePgCatalog` (`catalog_source_test.go`) reads every SQL
literal in the package, using `sqlLiterals`, the walker it shares with
`TestCatalogReadsAreSchemaQualified`. It flags any name read from
`information_schema`: a view, a function or a type, or a `fmt` verb where the
name is built with `Sprintf`. The schema's name as a value
(`nspname = 'information_schema'`, needed to flag system schemas) is not a
read. A view is allowed only through `portableViews`, with the reason
nothing is lost. That map is empty: no read so far qualifies.
`TestInformationSchemaScan` pins the scan.

### Identity (`identity.go`)

Landed P3.3. Every object pgmo reads carries its `OID` (type `OID`, a
`uint32`: unique within its catalog, and within its database) and, if it
lives in a schema, `Schema` and `Name`. The OID keys every later read of the
object's parts; the qualified name is what DDL writes. Neither alone is
enough: an OID does not survive a dump and restore, and a name is unique only
per schema and catalog. A function, procedure or aggregate is unique only
with its input argument types — overloads share a name in one schema — so
the routine families embed `RoutineIdentity`:

| Field / method | From | Use |
|---|---|---|
| `OID`, `Schema`, `Name`, `Kind` | `pg_proc.oid`, `nspname`, `proname`, `prokind` | identity; `Kind.Keyword()` is `FUNCTION`/`PROCEDURE`/`AGGREGATE` (window → `FUNCTION`) |
| `ArgumentTypes []OID` | `proargtypes` (IN, INOUT, VARIADIC; an ordered-set aggregate's direct then aggregated) | exact match of one overload (`SameArguments`), the catalog's unique key with schema and name |
| `ArgumentTypeNames` | built in SQL from `proargtypes` | what `Signature()` writes, but for a procedure (`SignatureArguments()`: every argument with its mode, `IN text, OUT integer`; a list without modes can name two procedures, and is refused) |
| `IdentityArguments` | `pg_get_function_identity_arguments` | display only (modes, names, `ORDER BY`) |
| `Signature()` | | `schema.name(t1, t2)`, the DDL key |

`pg_get_function_identity_arguments` and `regprocedure` text render a type
through `format_type`, which leaves a type unqualified when the session's
`search_path` finds it (`x ty` under `idt, public`, `x idt.ty` under
`public`; checked on pg15 and pg18). Written into DDL and run under another
path, that names a different type or none. So pgmo builds the type names
itself (`typeName`/`typeJoins`, shared with the routine families): a
`pg_catalog` type is `format_type`'s name (`double precision`, `"char"`,
`text[]`); any other is `quote_ident(schema).quote_ident(name)`, and an array
of one (`typelem` whose `typarray` is the type, as `format_type` tests) the
element's name with `[]`. `proargtypes` has no typmods, so nothing is lost.
The type is joined, never looked up by a scalar subquery per type (§
Routines: the planner's estimate of the subquery form crosses
`jit_above_cost`).

`Signature()` is accepted after `ROUTINE` (`DROP`/`COMMENT ON`/`ALTER`/`GRANT
… ON ROUTINE`) for every kind, and after the kind's own keyword for every
routine but a zero-argument aggregate, which `AGGREGATE` writes `ag(*)`
(`ag()` is a syntax error there). An ordered-set aggregate's flat list
(`os(double precision, anyelement)`) is accepted by `AGGREGATE` and `ROUTINE`
alike. Checked on pg15–pg18.

`routineByName(ctx, q, schema, name, args)` — exported as
`Database.RoutineByName`, the lookup of any kind — reads the identity alone;
the families' by-name reads share its overload rule (`pickOverload`): an empty schema is `ErrSchemaRequired` before anything is
sent; names match exactly; with `args` nil a name with several overloads is
`ErrAmbiguous` (`ambiguousf`) naming each `Signature`, and with `args`
non-nil (empty for none) only the overload whose `ArgumentTypes` equal them
is returned. `TestLiveRoutineIdentity` reads every kind through a session
whose `search_path` finds the fixture's types and replays each `Signature`
under one that finds look-alike types of the same names: each resolves to
its own OID (`to_regprocedure`) and `COMMENT ON` lands on it, while the
server's own `regprocedure` text does not resolve there.

### Name matching (`names.go`)

Landed P3.5. **Names are matched exactly, with no case-insensitive
fallback** — gosmo's `matchName` falls back to `strings.EqualFold` because
SQL Server compares names under the instance's (usually case-insensitive)
collation; PostgreSQL folds only *unquoted input*, at parse time, and stores
the result as is. `orders`, `"Orders"` and `"ORDERS"` are three tables side
by side in one schema, so a folded match is a wrong answer (or an
`ErrAmbiguous` the server would never give) waiting for the second one.

| Where | How |
|---|---|
| SQL | `=` on the name column (`p.proname = $2`); never `lower()`/`upper()`/`ILIKE`/`~*` |
| Go, over a list already read | `matchName[T](items, name, key)`: exact; none → `ErrNotFound`, more than one → `ErrAmbiguous`, both bare for the caller to wrap |
| A name a person typed | `pgsql.FoldIdent` first — the server's `parse_ident` on one part: trim, `"…"` unquoted, otherwise ASCII `A`–`Z` lowered only (`ÄbC` means `Äbc`); no truncation. The caller's step: only it knows the text was typed |

Checked on pg15–pg18: `parse_ident` lowers ASCII only in a UTF8 database,
trims white space outside quotes, does not truncate past 63 bytes, and
refuses `U&"…"`. A filter's text (P3.6, § Object filters) is folded the
same way and then matched exactly — no `ILIKE`/`lower()` there either.

Guard (`names_test.go`): `TestNoCaseFoldingOfNames` refuses, in the non-test
Go of the root, `pgsql/` and `pgmotest/`, any call of a case-folding
function (`strings`/`bytes` `EqualFold`, `ToLower`, `ToUpper`, `ToTitle`, …,
`unicode.ToLower`/`SimpleFold`, `x/text/cases`), and in every SQL literal's
code `lower(`/`upper(`/`initcap(`/`casefold(`, `ILIKE` and `~*`/`~~*` (and
their negations), skipping literals, quoted identifiers and comments.
`caseFoldingAllowed` lists the exceptions by `file:function` with why the
text is not a name — one so far, `connection_dsn.go:validateParams` (setting
names are case-insensitive); an entry matching nothing fails. SQL has its
own list, `sqlCaseFoldingAllowed`, by file: `setting.go`, which matches a
parameter's name the server's way (`lower(… COLLATE "C")`, ASCII only —
§ Settings).
`TestSQLCaseFoldingScan` and `TestGoCaseFoldingScan` pin both scans.
`TestMatchName`, `TestFoldIdent` and `FuzzNames`
(`FoldIdent(QuoteIdent(n)) == n`) pin the helpers; 13 mutations of helpers
and guard, all caught. Live: `TestLiveFoldIdentMatchesServer` (`parse_ident`
on a corpus of bare, quoted, non-ASCII, keyword, padded and over-long input)
and `TestLiveNamesDifferingByCase` (six tables differing only by case — ASCII
and `Ä`/`ä` — are six OIDs; `to_regclass` of each typed form lands on the
table `FoldIdent` names; `matchName` finds each by stored name), green on
pg15–pg18.

### Object filters (`object_filter.go`)

Landed P3.6. `ObjectFilter` narrows a catalog listing **at the server**, as
gosmo's does — the Object Explorer folder filter is built on it. A family
maps its columns (`filterColumns`: name, schema, a system condition) and
appends `clause(cols, args)` to its `WHERE`; the filter's parameters follow
the query's own (`$len(args)+1` on). A zero filter narrows nothing.

| Field | SQL |
|---|---|
| `Name`, `Schema` `[]TextCriterion` (AND-ed) | contains `pg_catalog.strpos(col, $n) > 0`, does not contain `= 0`, equals `col = $n::pg_catalog.text`, does not equal `<>` |
| `System *bool` (nil: both) | `systemSchema(nsp)`: `starts_with(nsp, 'pg_') OR nsp = 'information_schema'`; `false` negates it |
| `ExtensionMember *bool` (nil: both) | `isExtensionMember(catalog, oid)`: `EXISTS` a `pg_depend` deptype `'e'` row to a `pg_extension` (§ System objects); `false` negates it |

Where gosmo compares `LOWER()` of both sides, pgmo **folds the criterion's
text with `pgsql.FoldIdent` and matches exactly** — psql's `\d` pattern rule:
`cust`/`CUST` find `customers`, `"Cust"` finds `Customers` alone, `ÄB` means
`Äb`. A filter so never lists an object the same text typed into a statement
would not name, and needs no case folding in SQL (which under the catalog's
`"C"` collation would fold ASCII only anyway). A caller holding a stored name
passes `pgsql.QuoteIdent(name)`; `NameEquals(name)` is the equals criterion
over it. Text empty once folded is no criterion.

`strpos` and `=`, not `LIKE`: `%`, `_` and `\` in a name match literally with
no escape to get wrong (an `ESCAPE '\'` literal depends on
`standard_conforming_strings`). The value binds as `text`, never `name`, so
one over 63 bytes is not truncated onto a 63-byte name. The `pg_` prefix is
reserved for schemas (`CREATE SCHEMA pg_x` → 42939), so `systemSchema`
covers `pg_catalog`, `pg_toast` and every session's `pg_temp_N` /
`pg_toast_temp_N`. An unknown `TextOp` is refused (`ErrInvalidRequest`),
also on a column the family lacks; a criterion on a column it lacks is
dropped. gosmo's `Created` and `MemoryOptimized` do not carry over
(PostgreSQL's catalog records no creation date).

Tests: `object_filter_test.go` asserts each operator's SQL and arguments in
full, the numbering after the query's own arguments (without writing into
the caller's array), dropped columns and refusals; `TestLiveObjectFilter`
runs the clause on the server over tables differing only by case or holding
`%`, `_`, `\`, `"`, non-ASCII and a 63-byte name, and splits system from
user schemas — green on pg15–pg18. 13 mutations, all caught.

### System objects (`system_objects.go`)

Landed P3.7. Every family embeds `Origin`, two independent flags:

| Field | Rule | SQL |
|---|---|---|
| `IsSystem` | the object's schema is `information_schema` or named `pg_*` (`pg_catalog`, `pg_toast`, every session's `pg_temp_N`/`pg_toast_temp_N` — the session's own temporary objects included); a schema's own name for a schema | `systemSchema(nsp)`; Go: `IsSystemSchema(name)` |
| `Extension` | the extension the object is a member of, `""` for none (`IsExtensionMember()`) | `extensionOf(catalog, oid)`: `pg_depend` `classid = catalog`, `objid = oid`, `objsubid = 0`, `refclassid = pg_extension`, `deptype = 'e'` |

A family reads both with `originColumns(nsp, catalog, oid)` into
`scanOrigin(&x.Origin)`, and sets its `filterColumns` from `systemSchema`
and `isExtensionMember` on the same expressions, so `ObjectFilter.System` /
`ExtensionMember` select exactly the rows whose flags say so. `catalogTable`
(`pg_class`, `pg_proc`, `pg_type`, `pg_namespace` so far) is written into the
SQL as a literal, so only its constants are values.

**An extension member is not a system object** (pgMS `docs/decisions.md`).
It lives where it was installed — usually a user schema (`pg_stat_statements`
in `public`, pg_cron's `cron` schema, itself a member) — psql's `\d` lists it
without `S`, and the user installed it. What sets it apart is that its DDL is
the extension's: `pg_dump` writes `CREATE EXTENSION`, and `DROP` of a member
alone is refused (2BP01). An extension installed into `pg_catalog`
(`plpgsql`) has members with both flags set. Only membership counts:
deptype `'x'` (`ALTER … DEPENDS ON EXTENSION`) is a dependency, not
membership, and leaves the object a user one. An object is a member of one
extension at most; `objsubid` is always 0 for a member.

Tests: `system_objects_test.go` pins `IsSystemSchema` (exact case:
`PG_CATALOG` is a user schema) and the membership SQL in full;
`object_filter_test.go` the `ExtensionMember` clause. `TestLiveSystemObjects`
builds a throwaway database with `citext` and `seg`, a table and a schema
added by `ALTER EXTENSION … ADD`, a function that only `DEPENDS ON
EXTENSION`, and a temporary table, and checks each `Origin` for relations,
functions, types and schemas; that `IsSystemSchema` agrees with the SQL rule
on every schema; and that the four `System` × `ExtensionMember` filters
partition the relations as their Origins do — green on pg15–pg18. 14
mutations, all caught.

### Retry of reads

Landed P2.2.5. A read is idempotent, so a transient failure (`IsRetryable`,
§ Errors) is answered by running it again on a fresh session: `withRetry`
(`retry.go`) makes `readRetryAttempts` (3) tries, 50 ms × n apart, stopping
at once on any other error or a done `ctx` (whose error is joined with the
transient cause). The helpers in `statement.go` are the only way pgmo sends
a statement:

| Helper | Retried | For |
|---|---|---|
| `query[T](ctx, q, scan, sql, args…)` | yes | a list read's raw form, `pgx.CollectRows` with a `pgx.RowToFunc`; called only by `scanRows` (§ Row iteration) |
| `queryRow(ctx, q, scan, sql, args…)` | yes | a single-row read with its own scan; called only by `queryRowScan` and `readByName` |
| `queryRowScan(ctx, q, sql, args, dest…)` | yes | a single-row read into destinations; the version read |
| `execScan(ctx, q, stmt, args, dest…)` | never | a write reading a value back (`RETURNING`) |

- **The retried unit is the whole read**, rows scanned and `Err` checked.
  pgx returns `Rows` before the statement has run to the end, and a
  deadlock, a terminated backend or a dropped connection during execution
  arrives through `Rows.Err`; a retry around `Query` alone would see none of
  them. What a failed attempt scanned is discarded, so a scan callback must
  have no effect beyond its value. `pgx.ErrNoRows` is not retried.
- **Never on a `pgx.Tx`** (`retries`): a `40001`/`40P01` has aborted the
  transaction, a broken connection has ended it, and a fresh session is
  outside it. Only the whole transaction may be retried, by its owner.
  `InTransaction` reaches the helpers through its `pgx.Tx` (§ Transactions).
- **Never a write.** A connection lost after the server ran a write is
  exactly the failure a read retries on, so a retried write runs twice.
  `TestNoWriteGoesThroughARetryingRead` reads the SQL handed to every read
  helper (following consts and locals, literals and comments blanked
  through `pgsql.Spans`) and flags DML, DDL, utility commands and the
  built-in functions with effects (`nextval`, `set_config`,
  `pg_terminate_backend`, advisory locks, …); `TestWriteInSQLScan` pins the
  scan and `TestReadHelperGuardSeesEachCallForm` the call forms.
- A pool hands a dead idle session back only within a second of its last
  use (pgxpool pings one idle longer); the retry covers that window and a
  session lost mid-statement. `TestLiveReadRetriesATerminatedSession`
  terminates the pool's one session and checks a bare statement fails
  retryably, `queryRowScan` and `query` recover, and `execScan` does not
  retry (green on pg15 and pg18).
- The version read goes through `queryRowScan`, so `Connect` tries a refused
  or dropped first connection up to three times (gosmo's `loadInfo` does the
  same). A `ConnectTimeout` expiring is not retried — pgx reports it as
  `context.DeadlineExceeded` — so an unreachable host costs one timeout
  (checked against an unroutable address).

### Row iteration (`rows.go`)

Landed P3.4: gosmo's `scanRows`/`readByName`/`foundRow`, over pgx and the
retrying helpers above. Every catalog read ends in one of three shapes:

| Helper | For |
|---|---|
| `scanRows[T](ctx, q, what, scan, sql, args…)` | a list read; `scan(func(...any) error) (T, error)` builds one row's value |
| `readByName[O, T](ctx, q, o, scanX, sql, args, notFound, what)` | a single-row read by name, the row built by the family's `scanX(owner, scan)` |
| `foundRow(v, err, notFound, what)` / `rowErr(err, notFound, what)` | the tail of any other single-row read where no row means absent; `rowErr` when the read fills in more after the row |

- **One wrap for every failure.** The query's error, a scan's and the rows'
  `Err` come back as one error, wrapped `pgmo: <what>: %w` (`wrapRead`) — so
  a failure mid-iteration names the read instead of surfacing as a bare
  `context deadline exceeded`. An empty `what` returns it bare, for an
  unexported reader whose caller names the operation (`routineByName`).
- **`pgx.ErrNoRows` → the caller's `notFound`** (built with `notFoundf`),
  matched with `errors.Is`, and never retried. Any other error is wrapped, so
  a permission or connection failure never reads as absence.
- **Owner and Querier are separate parameters** of `readByName`, unlike
  gosmo's (where `*Server`/`*Database` is both): the statement runs on what
  `s.on(ctx)`/`s.onDatabase(ctx, name)` answers — a transaction, a pool —
  while the object points back to its owner.
- **A scan never queries.** It runs while the rows hold their connection (on
  a pool: one held per row while acquiring another — exhaustion under load)
  and again on a retry. It is handed only the row's `Scan`; a family fetches
  children in one query ordered by parent and groups them in Go.
- An empty list is a nil slice (`query` normalises `pgx.CollectRows`'
  empty non-nil one).
- A single-row read whose row always exists (`Server.Info`, `Capabilities`'
  `current_user` row) stays on `queryRowScan` with its own wrap: no row there
  is not absence of the object asked for. `TestCapabilitiesNoRow` pins its
  `pgx.ErrNoRows`.

Guards (`rows_test.go`): `TestRowIterationGoesThroughTheHelpers` refuses a
`Query`/`QueryRow` method call, a `Next()` loop, a `pgx` row collector, or a
direct `query`/`queryRow` call outside the files allowed them
(`rawRowAccess`: `statement.go`, `rows.go`, and `database_pools.go`'s
forwarding `Querier`). `TestNoQueryInsideARowScan` reads every scan handed to
`scanRows`/`readByName`/`query`/`queryRow` — a func literal or a package
function by name, following the package functions it calls — and flags a
statement helper, the routing (`on`, `onDatabase`, `DatabaseQuerier`), a
`Querier` method, or any call passed the read's `ctx`. Each has a planted
self-test; `TestNoWriteGoesThroughARetryingRead` covers the two new helpers'
SQL. 13 mutations of the helpers and guards, all caught.

### Transactions

Landed P2.3.1 (`transaction.go`). **`Server.InTransaction(ctx, fn)`** begins
a transaction on the Server's own Querier, runs `fn` with a context carrying
it, and commits when `fn` returns nil; `fn`'s error, a panic (re-raised
after), or `ctx` — or the Server, by `Close` — ending first rolls back.
PostgreSQL's DDL is transactional, so a multi-step change lands whole.

- **Routing is by context.** Every pgmo method sends through
  `s.on(ctx)` (its own database) or `s.onDatabase(ctx, name)` — never
  `s.q` or `DatabaseQuerier` directly — so its statements join the
  transaction `ctx` carries. Reads too: they must see the transaction's
  uncommitted writes. Inside it the helpers see a `pgx.Tx` and do not retry
  (§ Retry of reads).
- **One database.** A session is bound to its database (no `USE`), so
  `onDatabase` refuses any other with `ErrUnsupported`; it does not run the
  statement outside the transaction.
- **No nesting** (unlike gosmo, which joins the outer call): `InTransaction`
  with a context already inside one — on this Server or another — is
  `ErrInvalidRequest` before anything is sent. An inner "commit" that commits
  nothing hides where atomicity ends; compose the steps in one `fn`, with a
  savepoint for a step allowed to fail. `~/go/pgms/docs/decisions.md`.
- **A tolerated failure is not committed.** A failed statement aborts the
  transaction on the server (25P02 after it); `fn` returning nil anyway gets
  `COMMIT` answered with `ROLLBACK`, reported as `pgmo: commit transaction:
  …` wrapping `pgx.ErrTxCommitRollback`. The server decides, so a failure
  `fn` rolled back to its own savepoint does not count — gosmo's `fail`
  bookkeeping is not needed.
- **Ending.** `fn`'s context is `ctx` bound to the Server's lifetime
  (`Server.bound`), so `Close` cancels a statement in flight (cancel
  request, 57014) instead of waiting for the pool's acquired connection; it
  is cancelled when `InTransaction` returns. `fn` returning nil on an ended
  context rolls back (pgx would not send `COMMIT` and would close the
  session). `ROLLBACK` runs on `context.WithoutCancel`, bounded by
  `txRollbackTimeout` (5 s); a failed rollback closes the session (pgx),
  which ends the transaction on the server too.
- **Over a `pgx.Tx`** (`NewServer` on one) it is a savepoint — pgx's `Begin`
  on a `Tx` — released or rolled back to; the outer transaction stays the
  caller's.
- `refuseInTx(ctx, s, op)` is the `ErrUnsupported` refusal for statements
  PostgreSQL refuses in a transaction block (`CREATE DATABASE`,
  `CREATE INDEX CONCURRENTLY`, `VACUUM`, `ALTER SYSTEM`) and methods that need
  a session of their own; each such method calls it before sending.
- `fn`'s statements share one session: no concurrent calls with its
  context. `Querier()`, `Pool()` and `OpenSession` are outside it.

Tests: `transaction_test.go` (external, over `pgmotest`; `export_test.go`
exposes `on`, `onDatabase`, `refuseInTx`): commit, rollback on error and
panic, `ErrTxCommitRollback`, begin/commit failures, `ctx` ending, `Close`
cancelling a held statement, nesting refused both ways, database routing,
`refuseInTx`, the savepoint form; 12 mutations, 11 caught first time, the
survivor (refusal text) caught after tightening. `TestLiveInTransaction`
(throwaway schema): one session that sees its own uncommitted table while
another session does not; rollback on `fn`'s error; a tolerated 42P07 not
committed; `Close` cancelling `pg_sleep(60)` promptly — green on pg15–pg18,
and fails three ways with routing removed.

### Script mode (`WithScript`)

Landed P2.3.2 (`script.go`). **`WithScript(ctx)`** returns a context and a
`*ScriptCollector`; every write issued with it is captured instead of sent,
and returns as if it had succeeded (a zero `CommandTag`). `Scripting(ctx)`
tells a caller so. Reads are unaffected and go to the server.

- **The write chokepoints** are `s.exec(ctx, stmt, args...)` (the Server's
  own database, through `s.on`) and `s.execIn(ctx, name, stmt, args...)`
  (through `s.onDatabase`). Every write method goes through one of them,
  never `Querier.Exec` directly; both run once, never retried, bounded by
  the Server's lifetime (`bound`), errors unwrapped for the caller to name.
  A write reading a value back (`execScan`) checks `Scripting` itself,
  captures through `s.capture`, and returns its handle (`createdObject`).
- **Refusals are the same while scripting**: `execIn` asks `onDatabase`
  before capturing, so a script never holds a statement the real call
  would have refused.
- **`ScriptEntry{Database, SQL}`**: the database whose session would run it
  (no `USE` — a multi-database script runs in pieces), and the statement
  with its arguments bound. No server name: a collector shared by two
  Servers is told apart by database only (`OPEN-THREADS.md`).
- **`String()`** terminates each entry once (a `;` already there kept; one
  after a trailing `--` comment on its own line), a blank line between, and
  — when entries span databases — a `-- database <name>` line
  (`CommentSafe`) opening each run.
- **`bindScriptArgs`** replaces each `$N` the lexer reads as a parameter
  (`pgsql.Spans`' `SpanParam`) — never one inside a literal, identifier,
  comment or dollar-quoted body — with `scriptLiteral(arg)`. Every `$N`
  needs an argument and every argument a `$N` (`ErrInvalidRequest`); a value
  with no literal form is `ErrUnsupported`. Errors are prefixed `script:`,
  the write adds `pgmo: <op>:`.
- **`scriptLiteral`** renders what pgx would have bound, in the same
  position: strings, `[]byte` (`'\x…'`), `[]string` (array text) and times
  as untyped literals through `QuoteLiteral` (so `E'…'` when a backslash is
  in it: the script reads the same under either
  `standard_conforming_strings`); negative numbers parenthesised (`x - (-1)`,
  never `x --1`); NaN, ±Infinity and −0 as typed literals; a time in its own
  zone with its offset (`'… 10:30:00.123456+01:00:00'`), which a
  `timestamptz` reads as the instant and a `timestamp` as the wall clock —
  exactly as pgx binds each; pointers and `driver.Valuer` followed, nil →
  `NULL`; a space after `U&` so a literal does not become a Unicode-escape
  one. Anything else is refused, never guessed.
- **`InTransaction` under `WithScript`** sends nothing: it captures `BEGIN`,
  `fn`'s writes and `COMMIT` — `ROLLBACK` when `fn` fails or panics — so the
  script applies whole or not at all (unlike gosmo, which scripts no
  transaction; `~/go/pgms/docs/decisions.md`). `fn`'s context carries a
  `serverTx` with a nil `tx`, so nesting, another database and `refuseInTx`
  refuse as for real, while `on`/`onDatabase` send `fn`'s reads to the
  Server's own Querier.
- **`WithStatementObserver(ctx, fn)`** (added for pgMS's P8.5 apply
  pipeline, after gosmo's) is the executing twin: `fn` hears of every
  statement the chokepoints (`exec`, `execIn`, `execSecret`, the signal
  functions) ran successfully, as `WithScript` would have captured it —
  args bound, a password as `PasswordPlaceholder` even under
  `WithScriptSecrets`. Inside `InTransaction` the reports are held on the
  `serverTx` and fired in order after `COMMIT` succeeds; a rollback reports
  none. Never under `WithScript`; observers stack, the outer first. A COPY's
  data, and the Scripter's own `SET`s, are not reported. A pgMS dialog uses
  it to tell which pages reached the server before one failed.
- **`WithNotices(ctx, fn)`** (`notices.go`) hands `fn` what the server raises
  while `execOn` runs a write: a GRANT that granted nothing is a `WARNING` and
  no error. pgx fixes a connection's notice hook at dial and hands it only the
  `*PgConn`, so `UseNoticeRouting` (set by `Connect`; a caller's own pool sets
  it itself, as `UseCancelRequests`) installs one that looks the running
  write's handler up by connection, and `execNoticed` acquires the pool's
  connection first to know it. Not through `execScanIn`, nor for reads.
- `setIfApplied`/`setPtrIfApplied` (a write mirroring its change onto its
  receiver; `TestEverySetterMirrorsItsField` lists the setters that
  deliberately do not) and `createdObject` (a create returning its Ref under
  `Scripting`, or on a read-back hidden from the role) as gosmo.

**Script Changes coverage** (P5.6, `script_changes_test.go`,
`script_changes_internal_test.go`). A pgMS dialog's Script Changes runs the
same apply code as its OK, under `WithScript`, so every exported write is
held to four rules there: it succeeds and captures from handles alone (an
object an earlier page only scripted exists as its Ref); it sends nothing —
no write, no read, no connection to another database; it leaves its
receiver as it was (`setIfApplied`), so the Apply after a Script Changes is
built from a handle that does not believe the scripted change happened; a
create returns a handle naming what it created (`createdObject`).
`ScriptableWrites` enumerates the writes from the source — every exported
method of an exported type, and exported function, whose go/types call
graph reaches `exec`, `execIn`, `execSecret` or `capture` (a method value or
function literal counting as its user's edge), so `ScriptOptions.drop`
(text) is not `ddlObject.drop` (a write) and the Scripter is no write;
`TestScriptableWritesScan` is its self-test on planted code.
`TestEveryWriteHasAScriptChange` holds the `scriptChanges` table (143
writes) against it both ways; `TestEveryWriteScriptsChanges` runs each on
a Fake answering only the connect, comparing the receiver printed by value
before and after (a slice edited in place shows), with the state a reset
clears seeded (`Settings`, `DatabaseSettings`, `Labels`) — a bare Ref
leaves nil as nil. `TestScriptChangesThroughCreatedHandles` is a New-X
dialog: a create, writes through the handle it returned, in a scripted
`InTransaction`, every statement in page order; both scripts ran as
captured on pg15 and pg18. 12 mutations (`createdObject` reading back,
`setIfApplied` and three hand mirrors unconditional, `InTransaction` and
`execIn` sending, `capture` recording nothing, the password verifier read,
a case removed, a chokepoint or every edge dropped from the enumerator):
10 caught first time, 2 (a reset's and an in-place mirror) after the
seeding and the by-value snapshot were added.

Tests: `script_test.go` (external, over `pgmotest`; `export_test.go`
exposes `exec`/`execIn`): capture vs. send, bind failures capture nothing,
scripted `InTransaction` (commit, error, panic) and its refusals, `String`,
8 goroutines × 50 captures under `-race`. `script_bind_test.go`:
`bindScriptArgs` positions and refusals, every `scriptLiteral` form,
`setIfApplied`, `createdObject`. 19 mutations, 18 caught first time, the
survivor (`onDatabase` handing a scripted read the nil `tx`) caught after a
test was added. `TestLiveScriptLiteralsMatchBinding` runs each value bound
and as its scripted literal (simple protocol) and compares the text read
back, with `standard_conforming_strings` on and off, under a non-UTC
`TimeZone`; it found −0 and `timestamp` (both fixed). `TestLiveScriptRunsAsCaptured`
runs a captured transaction's `String()` and finds the bound row. Green on
pg15–pg18.

### Secrets and passwords

Landed P2.3.3 (`secret.go`, `internal/scram`). A secret reaches the server
and nothing else; a password does not even reach the server.

- **`s.execSecret(ctx, stmt, shown)`** is `exec` for a statement carrying a
  secret: `stmt` runs; `shown` — the same statement built by the same code
  with the placeholder in the secret's place — is what `WithScript`
  captures, unless the context carries **`WithScriptSecrets(ctx)`**, which
  captures `stmt` (for a script a machine runs). A secret statement is DDL
  and binds no arguments. When `stmt` is not needed (scripting without
  secrets) the caller passes `""` and skips building it — for a password,
  the server read and the PBKDF2. gosmo's `redactSecrets` (rewrite a built
  statement's literals) is not ported: building both forms is simpler and
  cannot miss. No statement observer yet (`OPEN-THREADS.md`).
- **`PasswordPlaceholder`** (`<insert password here>`) is written **bare**,
  not as a literal: `ALTER ROLE app PASSWORD <insert password here>` fails
  to parse when run unreplaced, where a quoted placeholder would run and set
  a password anyone can read in pgmo's source (`~/go/pgms/docs/decisions.md`).
- **Passwords are sent as SCRAM-SHA-256 verifiers** computed here
  (`passwordClause` → `passwordVerifier`), as psql's `\password`: a fresh
  16-byte salt, the session's `scram_iterations` (read on `s.on(ctx)`, so a
  `SET LOCAL` inside `InTransaction` applies; `current_setting(…, true)` is
  NULL on 15, whose fixed count is the setting's default 4096 — no version
  gate needed). The server stores a verifier as it is, so the cleartext is in
  no log line, `pg_stat_statements` entry, `pg_stat_activity` row or error.
  Always SCRAM, whatever `password_encryption` says: md5 is deprecated in 18,
  and a SCRAM verifier serves an `md5` `pg_hba.conf` line too.
- **`scram.Normalize` is PostgreSQL's `pg_saslprep`** (`src/common/saslprep.c`),
  not pgx's login preparation: ASCII as is; C.1.2 → space, B.1 dropped
  (C.1.2 first: U+200B is in both); NFKC (`x/text/unicode/norm`); a
  prohibited (C.1.2–C.9), unassigned-in-3.2 (A.1) or bidi-violating (D.1/D.2)
  character — checked on the *mapped* password, as PostgreSQL checks it —
  or an empty result falls back to the password as is. The six tables
  (`tables.go`) are generated from Python's `stringprep` (`gen_tables.py`)
  and were checked code point for code point against PostgreSQL 15's and
  18's `saslprep.c`. pgx prepares a login password with PRECIS OpaqueString
  (NFC), so a password NFKC changes (full-width letters, ligatures,
  superscripts) logs in with psql, not pgx — whether pgmo or the server
  hashed it (`OPEN-THREADS.md`).
- **Refused** before anything is sent (`ErrInvalidRequest`): an empty
  password (PostgreSQL clears rather than sets it, and checks a verifier of
  `""` too), one holding NUL (no client can send it), a `scram_iterations`
  that is not a positive count.
- **`s.alterRolePassword(ctx, role, password)`** (`ALTER ROLE … PASSWORD
  '<verifier>'`) is `Role.SetPassword`; `Server.CreateRole` builds its
  `PASSWORD` clause through the same `passwordClause` (§ Role writes).

Tests: `internal/scram` — verifier vectors computed independently (Python
`hashlib`), every SASLprep step and fallback (`normalizeCases`, including a
case per refusal where normalizing would have changed the password), table
edges, `Parse`. `secret_redaction_test.go`: `secretWrites` lists every write
sending a password — a new one goes there — and
`TestSecretsNeverCapturedOrSent` holds each to the policy (capture: the bare
placeholder, nothing sent, not even the read; `WithScriptSecrets`: a
verifier at the server's count; run: a verifier sent, 4096 on 15; a failed
write's error names neither). 18 mutations, all caught but one equivalent
(`pg_saslprep`'s UTF-8 check: U+FFFD is prohibited anyway), three of them
after cases were added. `TestLiveRolePasswordMatchesServer`: for 24
passwords across every SASLprep branch, the server's own hash of the
cleartext, recomputed here with its salt, is the same string; pgmo's stored
verifier verifies; pgx logs in with it and not with a wrong one; `SET LOCAL
scram_iterations` applies; the cleartext is in no `pg_stat_statements`
entry. Green on pg15–pg18.

### Capabilities of the connected role

Landed P2.4.1 and P2.4.2 (`capabilities.go`). gosmo's `Capabilities`
reduced to what PostgreSQL checks at the cluster scope, and its
`DatabaseCapabilities` to the three database privileges.

- **`Server.Capabilities(ctx)`** is one read (`capabilitiesQuery`, through
  `s.on(ctx)`, so inside `InTransaction` a `SET LOCAL ROLE` is honoured) of
  **`current_user`** — the role privileges are checked against, not
  `session_user`. `pg_roles`, since `pg_authid` is superuser-only.
- **Attributes** `Superuser`, `CreateRole`, `CreateDB`, `Replication`,
  `BypassRLS` as stored: a superuser's `CreateDB` may be false; ask
  `IsSuperuser` first. From 16 `CREATEROLE` manages only roles the role
  holds `ADMIN OPTION` on.
- **`PredefinedRoles`** maps each `ProbedPredefinedRoles` name *the server
  defines* to `pg_has_role(current_user, r, 'USAGE')`: membership, direct or
  nested, whose privileges are inherited — what the server checks
  (`has_privs_of_role`). A `NOINHERIT` member (or a 16+ grant `WITH INHERIT
  FALSE`) reads false; `'MEMBER'` would answer true (checked on pg15 and
  pg18). A superuser reads true for every role, as the server answers. A role
  the server does not define (`pg_maintain` before 17) has no key
  (`Defines`), found by the catalog rather than a version gate.
- **`Roles`** (pgms P8.6) maps *every* role defined at the probe to a
  `RoleAccess`: `Privileges` is `pg_has_role(current_user, r, 'USAGE')` —
  ownership, since ALTER/DROP/COMMENT/GRANT on an object need its owner's
  privileges, inherited (a `NOINHERIT` member is refused "must be owner",
  checked on pg15 and pg18) — and `Admin` is `pg_has_role(…, 'MEMBER WITH
  ADMIN OPTION')`: GRANT/REVOKE of the role, and from 16 the other half,
  with `CREATEROLE`, of ALTER ROLE, COMMENT ON ROLE and ALTER ROLE … SET.
  `Superuser` is that role's own `rolsuper` (pgms P11.3): a superuser
  role's sessions are a superuser's to signal, `pg_signal_backend`
  notwithstanding. Four arrays aggregated in one scan of `pg_roles` (a
  `LATERAL`), so they line up; arrays of different lengths are refused.
  `HoldsPrivilegesOf`, `AdminOf` and `IsSuperuserRole` report a role
  missing from the map (created since) as unknown.
- **Fail open.** No three-way `CapabilityState`: every answer here is a
  boolean the server gives without NULLs. `Probed()` is false for a nil or
  zero value, where every accessor reads false — a gate checks `Probed`
  before withholding (`~/go/pgms/docs/db-rules.md` § Permission gating).

- **`Server.DatabasePrivileges(ctx)`** maps every database's name to its
  `DatabasePrivileges` for `current_user`, in one read
  (`databasePrivilegesQuery`, through `s.on(ctx)` like `Capabilities`):
  `Create`, `Connect`, `Temporary` are `has_database_privilege(oid, …)` —
  inherited, PUBLIC's included, a `NOINHERIT` member's group grant not —
  and `AllowConnections` (`datallowconn`), `Invalid` (`datconnlimit = -2`,
  an interrupted `DROP DATABASE`) the catalog's own refusals. `pg_database`
  is shared, so the Server's own database answers for all of them: no
  per-database pool is opened. This is gosmo's `DatabaseAccess`, not its
  `Database.Capabilities`: schema and object privileges are asked where
  they are gated, not probed up front.
- **`CanConnect`** = `Connect && AllowConnections && !Invalid`: what to ask
  before expanding a database or opening a pool on it. A superuser holds
  every privilege yet cannot connect to `template0` or an invalid database
  either. `pg_hba.conf` and connection limits are not visible; the server
  may still refuse.
- No `Probed`: an error is the "nothing known" answer, and a database
  missing from the map (created since the read) is the caller's to treat as
  unknown — fail open.

Tests: `capabilities_test.go` (pgmotest: every field from its own column,
`$1` is `ProbedPredefinedRoles`, nil-safety, the error prefixed once, the
read joins the transaction, no row is `pgx.ErrNoRows`, each role's two
answers, unknown roles, misaligned arrays refused); 13 mutations, all
caught. `TestLiveCapabilities`: the superuser, a role with every attribute
in `pg_monitor` (holds `pg_read_all_settings`/`pg_read_all_stats` by
nesting), a `NOINHERIT` member of `pg_signal_backend` (defined, not held),
`pg_maintain` defined from 17 — green on pg15–pg18. Database privileges:
`TestDatabasePrivileges*` (each column its own field, `CanConnect`'s three
terms, empty is an empty map, the error prefixed once, the read joins the
transaction); 10 mutations, all caught. `TestLiveDatabasePrivileges`: three
throwaway databases (CONNECT/TEMPORARY revoked from PUBLIC with CREATE to a
group; `ALLOW_CONNECTIONS false`; marked invalid), as the superuser, an
inheriting and a `NOINHERIT` member of the group; the closed and invalid
ones refuse a connection — green on pg15–pg18.

### Server info

Landed P3.1 (`server_info.go`). gosmo's `ServerInfo` adapted: gosmo loads
it once at connect and caches it (`Server.Info()`); pgmo reads it on demand,
**`Server.Info(ctx) (*ServerInfo, error)`**, afresh each call — a standby's
`InRecovery` flips on promotion and `ConfigLoadTime` on a reload. The
constructor still reads only `versionQuery`. One row (`serverInfoQuery`,
through `s.on(ctx)`, so inside `InTransaction` a `SET LOCAL ROLE` decides
what is shown):

- `Version` (`server_version_num`), `VersionString` (`server_version`, with
  the packager's suffix — the label), `Banner` (`version()`, too long for a
  label row).
- `InRecovery` (`pg_is_in_recovery()`), `MaxConnections`,
  `SuperuserReservedConnections`, `StartTime`
  (`pg_postmaster_start_time()`), `ConfigLoadTime` (`pg_conf_load_time()`),
  `ClusterName`, `Encoding` (`server_encoding`), `DataChecksums`. Every one
  readable by any role (checked as a plain role on pg15 and pg18).
- **Paths** `DataDirectory`, `ConfigFile`, `HBAFile` from **`pg_settings`**,
  not `current_setting`: for a role without superuser or
  `pg_read_all_settings`, `current_setting('data_directory')` raises 42501
  while the view returns the row with `setting` NULL — so one read survives
  every role. NULL → empty and `PathsHidden` (gosmo's
  `SysInfoUnavailable` rule: empty means "not shown", not "none").
- **`Managed`** (`ManagedService`: `rds`, `aurora`, `azure`, `cloudsql`,
  `alloydb`, `""`) from the administrator role each service creates
  (`managedRoles`: `rds_superuser`, `azure_pg_admin`, `cloudsqlsuperuser`,
  `alloydbsuperuser`, sent as `$1`), Aurora told from RDS by an
  `aurora_version` function. A hint, not proof; untested against a real
  service (none in the lab) — the P16.2 managed-PostgreSQL work confirms it.

**`Server.SystemIdentifier(ctx) (uint64, error)`** is the cluster's identity
whatever address reached it (`pg_control_system()`), shared by its physical
copies. Apart from `Info` because EXECUTE on the function can be revoked.

Tests: `server_info_test.go` (pgmotest: every field from its own column,
`$1` is the sorted role names, NULL paths → hidden, each service, the error
prefixed once, nil-safe `IsManaged`); mutations (two scan destinations
swapped, Aurora-first dropped, `PathsHidden` constant) all caught.
`TestLiveServerInfo` holds every field to the server's own answer read on the
admin pool, as the superuser, a plain role (paths hidden) and a
`pg_read_all_settings` member (paths shown) — green on pg15–pg18.
`InRecovery = true` is fake-tested only: the lab has no standby.

### Databases (`database.go`)

Landed P4.1 (reads; the writes are P4.13.1). gosmo's `Database` adapted:
`Server.Databases(ctx, ObjectFilter)`, `Server.DatabaseByName(ctx, name)`
(exact, `ErrNotFound`), `Server.DatabaseRef(name)` (lookup-free, `Name`
only), `Database.Server()`. One read, `databaseSelect(num)`, over
`pg_database` joined to `pg_tablespace`, through **`s.on(ctx)`** for every
database — `pg_database` is a shared catalog, and the database described may
take no connections (template0, `ALLOW_CONNECTIONS false`, an invalid one).

| Field | Source |
|---|---|
| `OID`, `Name` | `oid`, `datname` |
| `Owner` | `pg_get_userbyid(datdba)` |
| `Encoding` | `pg_encoding_to_char(encoding)` |
| `LocaleProvider` | `datlocprovider`, the catalog letter (`c`/`i`/`b`; `String()` names it) — reused by collations (P4.11) |
| `Collate`, `CType` | `datcollate`, `datctype` |
| `Locale` | `daticulocale` (15–16) / `datlocale` (17+), `colSince`; empty under libc |
| `ICURules` | `daticurules` (16+), `colSince`; empty on 15 |
| `CollationVersion` | `datcollversion`; empty when the provider reports none (libc `C.UTF-8` on the lab) |
| `IsTemplate`, `AllowConnections` | `datistemplate`, `datallowconn` |
| `ConnectionLimit` | `datconnlimit` as stored: -1 none, -2 invalid (`IsInvalid()`) |
| `Tablespace` | `pg_tablespace.spcname` of `dattablespace` |
| `Settings` | `pg_db_role_setting.setconfig` with `setrole = 0` (`ALTER DATABASE … SET`), split at the first `=` into `ParameterSetting{Name, Value}`; nil for none |
| `Privileges`, `PrivilegesDefault` | `aclexplode(COALESCE(datacl, acldefault('d', datdba)))` (`aclLateral`), `datacl IS NULL`; added for pgMS's Database Properties (P8.5b) |
| `Comment` | `shobj_description(oid, 'pg_database')` |

Not gosmo's: no state, recovery model, compatibility level, read-only flag
or creation date — PostgreSQL has none. Every column is readable by any role
(checked as a plain role on pg15 and pg18; `pg_db_role_setting` included),
so the listing shows every database whatever the role's privileges —
`Server.DatabasePrivileges` says which it may connect to. An `ObjectFilter`
narrows by name only (`d.datname`); a database has no schema and is not a
system object by pgmo's rule, so `Schema`/`System`/`ExtensionMember` narrow
nothing.

**`Database.Size(ctx)`** is `pg_database_size` on demand, not a listing
column: the server walks every file of the database on each call (psql's `\l`
leaves it to `\l+` for the same reason). Read through `pg_database` by the
bound name, so a missing database is `ErrNotFound` rather than `3D000`, and
it works on a `DatabaseRef`. The server answers a role holding `CONNECT` or
the privileges of `pg_read_all_stats`, and refuses any other with 42501
(`IsPermissionDenied`), which `Size` passes through.

**`Database.SpaceByKind(ctx)`** → `DatabaseSpace` splits that size by what
holds it, in one statement in the database's own pool: `Total`
(`pg_database_size(current_database())`), then the `main`/`fsm`/`vm`/`init`
forks summed over `pg_class` by kind — `Tables` (`r`, `m`, the catalogs
included), `Indexes` (`i`, TOAST indexes included, as `pg_indexes_size`
counts them), `TOAST` (`t`). The shared catalogs (`relisshared`) are left
out: every database's `pg_class` lists them but their files are in
`global/`, outside `pg_database_size` — counted, `Other` went negative on
the lab clusters. `Other()` is the rest (sequences, the relation map,
PG_VERSION, orphans), clamped at 0 since the forks are stat'ed after the
total. pgMS's SPACE BY KIND chart (P8.4c2).

Tests: `database_test.go` (pgmotest: every field from its own column, the
name bound as `$1` and compared exactly, the filter pushed down, NULL
settings, `ErrNotFound`, the error wrapped once, `Size`'s three outcomes,
`DatabaseRef` reading nothing); eleven mutations, ten caught, one equivalent
(`IsInvalid` as `< -1`: no `datconnlimit` is below -2). `TestLiveDatabases`
on pg15–pg18: an ICU template (rules on 16+) taking no connections, with an
owner, a limit, a comment, a list setting holding `=`, and a role-in-database
setting that must not appear; two names differing only by case (builtin
provider on 17+); `Size` as superuser, through `PUBLIC`'s `CONNECT`, refused
without it, and answered for a `pg_read_all_stats` member. Dropping the
`setrole = 0` condition is caught live.

### Database writes (`database_write.go`)

Landed P4.13.1, the first family of writes. Every statement goes through
`s.exec` — the Server's own database: a database is a cluster-wide object,
written from any session but its own.

| Method | Statement | Notes |
|---|---|---|
| `Server.CreateDatabase(ctx, CreateDatabaseRequest)` | `CREATE DATABASE n WITH OWNER = … TEMPLATE = … ENCODING = '…' STRATEGY = … LOCALE_PROVIDER = … LOCALE = '…' LC_COLLATE = '…' LC_CTYPE = '…' ICU_LOCALE = '…' ICU_RULES = '…' BUILTIN_LOCALE = '…' TABLESPACE = … ALLOW_CONNECTIONS = … CONNECTION LIMIT = … IS_TEMPLATE = …` | only the fields set, in that order; read back by `DatabaseByName` (`createdObject`) |
| `Database.Drop(ctx, DropDatabaseOptions)` | `DROP DATABASE n [WITH (FORCE)]` | `Force` opt-in, never a default |
| `Database.Rename(ctx, newName)` | `ALTER DATABASE n RENAME TO m` | mirrors `Name` |
| `Database.SetOwner(ctx, role)` | `ALTER DATABASE n OWNER TO r` | mirrors `Owner` |
| `Database.SetTablespace(ctx, ts)` | `ALTER DATABASE n SET TABLESPACE t` | mirrors `Tablespace` |
| `Database.Alter(ctx, DatabaseChanges)` | `ALTER DATABASE n WITH ALLOW_CONNECTIONS = … CONNECTION LIMIT = … IS_TEMPLATE = …` | the fields set; empty sends nothing; mirrors each |
| `Database.SetParameter(ctx, name, values...)` | `ALTER DATABASE n SET name = 'v1'[, 'v2'…]` | not mirrored |
| `Database.ResetParameter(ctx, name)` | `ALTER DATABASE n RESET name` | not mirrored |
| `Database.ResetAllParameters(ctx)` | `ALTER DATABASE n RESET ALL` | mirrors `Settings = nil` |

- **Names** (database, owner, template, tablespace, parameter) go through
  `QuoteIdent`; locale, encoding and parameter values through
  `QuoteLiteral`. A custom parameter's dotted name is quoted whole
  (`"myext.opt"`), as pg_dump writes it: one identifier holding the dot is
  the parameter's name. The server folds a built-in parameter's name itself,
  so `"DateStyle"` and `"WORK_MEM"` reach the right one.
- **Fields are options, not derived.** `Locale`, `Collate`, `CType`,
  `ICULocale`, `BuiltinLocale` are the five options as the grammar has them;
  pgmo does not fill one from another (`LOCALE` sets the ICU locale itself
  from 16, the builtin one from 17).
- **Gates** (checked on the lab): `ICU_RULES` 16+, the builtin provider and
  `BUILTIN_LOCALE` 17+ — `ErrUnsupportedVersion` before anything is sent.
  `CREATE DATABASE` cannot be probed in a transaction, so the inventory's
  statement gates stand on `CREATE COLLATION`'s forms of the same features
  ("ICU tailoring rules", "builtin collation provider").
- **Refusals before sending**: `CREATE DATABASE`, `DROP DATABASE` and `SET
  TABLESPACE` under `InTransaction` (`refuseInTx`, `ErrUnsupported`; the
  others run on the transaction); `DROP`, `RENAME` and `SET TABLESPACE` of
  the Server's own database (`ErrInvalidRequest` — the server's 55006/0A000
  would only come after the script was written); a connection limit below
  -1, an unknown strategy or provider, `LocaleProviderDefault` (a
  collation's alone), an empty name or value.
- **Pgmo's own sessions are released first.** `DROP`, `RENAME` and `SET
  TABLESPACE` need the database free of sessions, and a read through
  `DatabaseQuerier` leaves pgmo's own idle pool connected to it.
  `releaseDatabase` (`database_pools.go`) closes that pool when it is idle
  and drops it from the map, so the next statement there opens afresh; a
  pool in use (a lease, open rows, a transaction) is the caller's session
  and is left — the server then reports it as any other (55006, or `FORCE`
  terminates it). Nothing is closed under `WithScript`. The server waits up
  to five seconds for an exiting backend (`CountOtherDBBackends`), so the
  closed sessions ending a moment later do not fail the statement. Without
  the release, the live rename fails with 55006 (mutation-checked).
- **Parameter values.** `pg_db_role_setting` stores a `GUC_LIST_QUOTE`
  parameter (`search_path`, `temp_tablespaces`, the preload libraries,
  `output_plugin_libraries`, `oauth_validator_libraries`,
  `unix_socket_directories`) as its elements double-quoted where needed —
  `"a b", "$user", ""` — and any other as the text it was given.
  `ParameterSetting.Values()` splits the first kind as pg_dump's
  `SplitGUCList` does and returns the second whole, so
  `SetParameter(ctx, p.Name, p.Values()...)` stores the setting identically
  (held live for each kind). The flag is not exposed in SQL
  (`pg_settings_get_flags` omits it), so the list is pg_dump's
  `variable_is_guc_list_quote`: an extension's list-quoted parameter reads
  as one value, pg_dump's limit too. `Settings` is not mirrored by `SetParameter`/`ResetParameter`:
  the server stores the canonical name and flattened value; read again.

Tests: `script_database_write_test.go` — the exact statement of every write
and option, through quote-hostile names (`My "DB"`, `user`, `o'brien`,
`a\b`), captured as run in the Server's database with nothing sent (the
first `script_*_write_test.go`; its `runScriptCases` is the harness later
families reuse). `database_write_test.go` — every refusal under both send
and `WithScript`, nothing sent; the 16/17 gates; `InTransaction` refusals
and the ALTERs on the transaction; mirroring only when applied; the
read-back (found, hidden, refused write); the pool release (idle closed and
reopened, in use left, scripted untouched, other writes untouched);
`Values` over every list-quoted parameter and each malformed form. 32
mutations, all caught. `TestLiveDatabaseWrites` (pg15–pg18): an ICU
database with every option (rules on 16+) read back field by field; the
statement captured under `WithScript` run by hand makes the same database
(builtin provider on 17+); rename and set tablespace (in-place) right after a
read through `DatabaseQuerier`; owner, connection options, template refused
by drop; five parameters — a hostile `search_path`, `temp_tablespaces`,
`work_mem`, `DateStyle`, a custom one — stored and read back through
`Values`, reset all, written back identically, one reset by a differently
cased name; drop refused with a session connected (55006), forced past it,
then 3D000.

### Roles (`role.go`)

Landed P4.2 (reads; the writes are P4.13.2). PostgreSQL's one principal
replaces gosmo's `Login` and `ServerRole` (and has no database-user
counterpart): `Server.Roles(ctx, ObjectFilter)`, `Server.RoleByName(ctx,
name)` (exact, `ErrNotFound`), `Server.RoleRef(name)` (lookup-free, `Name`
only), `Role.Server()`. One read, `roleSelect(num)`, over `pg_roles` (any
role may read it; `pg_authid` is superuser-only and adds only the password
hash, so whether a role has a password is not read), through **`s.on(ctx)`**
— `pg_authid`, `pg_auth_members` and `pg_db_role_setting` are shared.

One row per role carries everything: the per-database settings and the
membership grants in both directions are `array_agg`s in three `LEFT JOIN
LATERAL` subqueries — parallel arrays sharing one `ORDER BY` per subquery,
zipped in Go (`membershipArrays.grants`, `groupDatabaseSettings`; arrays of
different lengths are an error, never a panic). One statement, one snapshot,
no query in a scan.

| Field | Source |
|---|---|
| `OID`, `Name` | `oid`, `rolname` |
| `Superuser`, `Inherit`, `CreateRole`, `CreateDB`, `CanLogin`, `Replication`, `BypassRLS` | `rolsuper`, `rolinherit`, `rolcreaterole`, `rolcreatedb`, `rolcanlogin`, `rolreplication`, `rolbypassrls` |
| `ConnectionLimit` | `rolconnlimit`, -1 none |
| `ValidUntil` | `rolvaliduntil` scanned as `pgtype.Timestamptz`: NULL and `infinity` → zero `Time`, `-infinity` → `ValidUntilNegativeInfinity` (4714-11-24 BC); `PasswordExpired(now)` |
| `Settings` | `rolconfig` (`pg_db_role_setting` with `setdatabase = 0`), `ParameterSetting`s |
| `DatabaseSettings` | `pg_db_role_setting` with `setrole = oid` and a database, unnested `WITH ORDINALITY`, grouped by database name |
| `MemberOf`, `Members` | `pg_auth_members` with `member = oid` / `roleid = oid`, as `RoleMembership{Role, Member, Grantor, Admin, Inherit, Set}`, ordered by the other role's name then the grantor's OID |
| `Comment` | `shobj_description(oid, 'pg_authid')` |

Membership by release: 16 allows the same role granted more than once by
different grantors (each its own `RoleMembership`) and records a
superuser's grant as the bootstrap superuser's. `inherit_option` and
`set_option` are 16+: before, `Inherit` is the **member's** `rolinherit` —
`inheritOption(num, alias)`, a `hasColumnSince` branch, since it is a
different column rather than a rename — and `Set` is `true`. `Grantor` is a
`LEFT JOIN` to `pg_roles`: on 15 a grantor may have been dropped (its name is
then empty); from 16 the server refuses that drop.

`IsPredefined()` is `OID < 16384 && OID != 10` (initdb's roles but the
bootstrap superuser; no `CREATE ROLE` or `RENAME` can take a `pg_` name, and
`pg_upgrade` refuses a `pg_` user role), `IsBootstrapSuperuser()` is
`OID == 10`; both derived, false on a `RoleRef`. An `ObjectFilter` narrows by
name (`r.rolname`) and **`System` selects the predefined roles**
(`predefinedRoleCondition`); `Schema`/`ExtensionMember` narrow nothing.

Tests: `role_test.go` (pgmotest: every field, both directions and the
database grouping; the filter's exact tail and `System false`; the pre-16
substitutes and the 16+ columns; `ValidUntil` for NULL, ±infinity, past and
future; malformed arrays wrapped once; `RoleRef`; the OID boundaries);
fourteen offline mutations, thirteen caught, one equivalent (`infinity` not
mapped explicitly: pgx leaves `Time` zero for an infinite value). Live,
`TestLiveRoles` on pg15–pg18: every attribute, settings in every database
and in a throwaway one (whose own setting must not appear), a NOINHERIT
member, two grants by different grantors (16+) or a dropped grantor (15),
±infinity, case-only names, the bootstrap superuser, `pg_monitor`'s grants,
`System` both ways, and the listing read again as a plain role, identical.
`JOIN` for the grantor's `LEFT JOIN` and a reversed grantor order are caught
live.

### Role writes (`role_write.go`)

Landed P4.13.2. A role is cluster-wide, so every statement goes through
`s.exec` (or `s.execSecret` when it carries a password) on the Server's own
database, and every one may run inside `InTransaction` — role DDL is
transactional, and a rolled-back create leaves nothing (held live).

| Method | Statement | Notes |
|---|---|---|
| `Server.CreateRole(ctx, CreateRoleRequest)` | `CREATE ROLE n WITH [NO]SUPERUSER [NO]INHERIT [NO]CREATEROLE [NO]CREATEDB [NO]LOGIN [NO]REPLICATION [NO]BYPASSRLS CONNECTION LIMIT n PASSWORD '<verifier>' VALID UNTIL '…' IN ROLE … ROLE … ADMIN …` | only the fields set, pg_dumpall's order; `Password` via `passwordClause`/`execSecret`; read back by `RoleByName` (`createdObject`) |
| `Role.Drop(ctx)` | `DROP ROLE n` | |
| `Role.Rename(ctx, newName)` | `ALTER ROLE n RENAME TO m` | mirrors `Name` |
| `Role.Alter(ctx, RoleAttributes)` | `ALTER ROLE n WITH …` | the attributes set; empty sends nothing; mirrors each |
| `Role.SetPassword(ctx, password)` | `ALTER ROLE n PASSWORD '<verifier>'` | `alterRolePassword` (§ Secrets and passwords) |
| `Role.ClearPassword(ctx)` | `ALTER ROLE n PASSWORD NULL` | |
| `Role.SetParameter(ctx, name, values...)` | `ALTER ROLE n SET name = 'v1'[, …]` | `parameterAssignment`, shared with `Database.SetParameter`; not mirrored |
| `Role.SetDatabaseParameter(ctx, db, name, values...)` | `ALTER ROLE n IN DATABASE d SET …` | not mirrored |
| `Role.ResetParameter(ctx, name)` / `ResetDatabaseParameter(ctx, db, name)` | `ALTER ROLE n [IN DATABASE d] RESET name` | not mirrored |
| `Role.ResetAllParameters(ctx)` | `ALTER ROLE n RESET ALL` | mirrors `Settings = nil` |
| `Role.ResetAllDatabaseParameters(ctx, db)` | `ALTER ROLE n IN DATABASE d RESET ALL` | drops `d` from `DatabaseSettings` |
| `Role.AddMember(ctx, member, MembershipOptions)` | `GRANT n TO m [WITH ADMIN … , INHERIT … , SET …] [GRANTED BY g]` | not mirrored (the server picks the grantor) |
| `Role.RemoveMember(ctx, member, RevokeMembershipOptions)` | `REVOKE [ADMIN\|INHERIT\|SET OPTION FOR] n FROM m [GRANTED BY g] [CASCADE]` | not mirrored |

- **`RoleAttributes`** is shared by the create (embedded in
  `CreateRoleRequest`) and `Alter`: `*bool` per attribute, written as `X` or
  `NOX` when set, so a create leaves the server's defaults (only `INHERIT`
  on) and an alter leaves the rest unchanged. Names match `Role`'s fields.
- **`ValidUntil`** is a `*time.Time`: the zero `Time` writes `'infinity'`
  and `ValidUntilNegativeInfinity` `'-infinity'` — the two values the read
  maps them from — so a round trip is exact. Any other time is written in
  UTC with a `Z` and microseconds (finer truncated, and mirrored truncated,
  as stored); years outside 1–9999 are refused. Checked on the lab: `Z`,
  `infinity`, `-infinity` and BC dates are all taken.
- **Membership options by release** (checked on 15, 16, 18): 15's `GRANT`
  knows only `WITH ADMIN OPTION`, and a plain re-grant leaves an existing
  admin option; 16+ takes `WITH ADMIN|INHERIT|SET TRUE|FALSE`, and a re-grant
  by the same grantor updates only the options named. So on 15 `Admin`
  false, `Inherit`, `Set`, and revoking the INHERIT or SET option are
  `ErrUnsupportedVersion` before sending (the inventory's "GRANT role WITH
  INHERIT/SET" gate); `RemoveMember` with `MembershipAdmin` is 15's way to
  clear the admin option. `GRANTED BY` and `CASCADE` exist on 15 too. From 16
  the role named by `GRANTED BY` must itself hold ADMIN — a superuser does
  not (42501).
- **The server's own refusals are left to it** (each held live with its
  SQLSTATE): a predefined role altered or renamed (42939) or dropped
  (2BP01), a `pg_` name (42939), a duplicate (42710), a role holding a
  privilege dropped (2BP01; `REASSIGN OWNED`/`DROP OWNED` per database
  clear it — not written yet), a membership cycle (0LP01), `NOSUPERUSER` on
  the bootstrap superuser (0A000, 16+ only: **15 takes it**). Not tested
  live but checked on the lab: the session or current user renamed (0A000)
  or dropped (55006).
- **Rename and passwords.** An MD5 verifier is salted with the role name,
  so the server clears one on rename; SCRAM ones survive (held live).

Tests: `script_role_write_test.go` — every statement and option, through
quote-hostile names and values, and 15's membership forms.
`role_write_test.go` — every refusal under both send and `WithScript`,
nothing sent or captured; the 16/17/18 membership forms; every write on the
`InTransaction` transaction; mirroring only when applied (and `ValidUntil`
truncated); empty `Alter`; the create's read-back. `secretWrites` gained
`Role.SetPassword` and `CreateRole` with a password.
42 mutations of `role_write.go`, all caught offline.
`TestLiveRoleWrites` (pg15–pg18): a role with every attribute, a nanosecond
expiry, a password and all three membership lists read back (verifier
checked against `pg_authid`); the statement captured under
`WithScript`+`WithScriptSecrets` run by hand makes the same role and
password; three alters, each read back equal to the mirror; rename keeping
the password; set and clear password; three parameters in every database
and in one, through `Values`, reset and written back; every membership
option the release has, the others refused; the server refusals above;
drop refused while a privilege is held, then done, then 42704; a create,
alter and grant rolled back with their transaction.

### Object writes (`object_write.go` and the `*_write.go` files)

Landed P4.13.3: the writes of every database-scoped family with a read,
and of tablespaces, plus the comments. Each is a method on the family's
handle, so it works on a `…Ref` as on a read object.

| Family | Create | On the handle |
|---|---|---|
| Schema | `Database.CreateSchema(CreateSchemaRequest{Name, Owner})` | `Drop`, `Rename`, `SetOwner`, `SetComment` |
| Table | `Database.CreateTable(CreateTableRequest)` — `Columns []ColumnSpec`, `Constraints []ConstraintSpec`, `Unlogged`, `Inherits`, `PartitionBy`, `PartitionOf` + `PartitionBound`, `Tablespace`, `Options` | `Drop`, `Rename`, `SetSchema`, `SetOwner`, `SetComment`; `AddColumn`, `DropColumn`, `RenameColumn`, `AlterColumn(name, ColumnChanges)`, `SetColumnComment`; `AddConstraint`, `DropConstraint`, `RenameConstraint`, `ValidateConstraint`, `SetConstraintComment`; `CreateIndex`, `DropIndex`, `RenameIndex`, `SetIndexComment`; `SetOptions`/`ResetOptions` (storage parameters), `SetTablespace`, `SetIndexOptions`/`ResetIndexOptions`, `SetIndexTablespace` (P8.5c) |
| View | `Database.CreateView(CreateViewRequest)` — `OrReplace`, `Columns`, `CheckOption`, `SecurityBarrier`, `SecurityInvoker` | `Alter(ViewChanges{CheckOption, SecurityBarrier, SecurityInvoker})` (SET, then RESET for a check option removed), `Drop`, `Rename`, `SetSchema`, `SetOwner`, `SetComment` |
| Materialized view | `Database.CreateMaterializedView(…)` — `Columns`, `NoData`, `Tablespace`, `Options` | `Refresh(RefreshMaterializedViewOptions{Concurrently, NoData})`, the index writes, `SetOptions`/`ResetOptions`, `SetTablespace`, `Drop`, `Rename`, `SetSchema`, `SetOwner`, `SetComment` |
| Function, procedure | `Database.CreateFunction`/`CreateProcedure` — `OrReplace`, `Arguments []RoutineArgumentSpec`, `Returns`/`ReturnsSet` (or `ArgumentTable` columns), `Language`, `Body`, the attributes, `Settings` | `Function.Alter(FunctionChanges)`, `Procedure.Alter(ProcedureChanges)`, `SetParameter`/`ResetParameter` (SET clauses), `Drop`, `Rename`, `SetSchema`, `SetOwner`, `SetComment` — all by `Signature()` |
| Sequence | `Database.CreateSequence(CreateSequenceRequest{…, Unlogged, SequenceOptions})` | `Alter(SequenceChanges{SequenceOptions, Restart})`, `Drop`, `Rename`, `SetSchema`, `SetOwner`, `SetComment` |
| Type | `Database.CreateEnumType`, `CreateCompositeType`, `CreateRangeType` | `AddEnumValue(label, EnumValuePosition)`, `RenameEnumValue`, `Drop`, `Rename`, `SetSchema`, `SetOwner`, `SetComment` |
| Domain | `Database.CreateDomain(CreateDomainRequest)` | `SetDefault`, `SetNotNull`, `AddConstraint`, `DropConstraint`, `ValidateConstraint`, `Drop`, `Rename`, `SetSchema`, `SetOwner`, `SetComment` |
| Trigger | `Database.CreateTrigger(CreateTriggerRequest)` — `OrReplace`, `Constraint` (+ deferral), timing, events, `UpdateColumns`, transition tables, `ForEachRow`, `When`, `Function`, `Arguments` | `SetEnabled(TriggerEnabled)` (`ALTER TABLE … ENABLE/DISABLE TRIGGER`), `Drop`, `Rename`, `SetComment` — named `name ON table` |
| Event trigger | `Database.CreateEventTrigger(CreateEventTriggerRequest{Name, Event, Tags, Function})` — `login` 17+ | `SetEnabled`, `Drop`, `Rename`, `SetOwner`, `SetComment` |
| Extension | `Database.CreateExtension(CreateExtensionRequest{Name, Schema, Version, Cascade})` | `Update(version)`, `SetSchema`, `Drop`, `SetComment` |
| Tablespace | `Server.CreateTablespace(CreateTablespaceRequest{Name, Owner, Location, Options})` | `Drop`, `Rename`, `SetOwner`, `SetOptions`, `ResetOptions`, `SetComment` |
| Database, role | — | `Database.SetComment`, `Role.SetComment` |
| Foreign data wrapper | `Database.CreateForeignDataWrapper` | `Alter(ForeignDataWrapperChanges)`, `Drop`, `Rename`, `SetOwner`, `SetComment` |
| Foreign server | `Database.CreateForeignServer` | `Alter(ForeignServerChanges)`, `ImportSchema` (IMPORT FOREIGN SCHEMA), `Drop`, `Rename`, `SetOwner`, `SetComment` |
| User mapping | `Database.CreateUserMapping` | `AlterOptions`, `Drop` |
| Foreign table | `Database.CreateForeignTable` (`ColumnSpec.FDWOptions` per column) | `AlterOptions`, `AlterColumnOptions`, `Drop`, `Rename`, `SetSchema`, `SetOwner`, `SetComment` |
| Collation | `Database.CreateCollation` (a locale, or `From`) | `RefreshVersion`, `Drop`, `Rename`, `SetSchema`, `SetOwner`, `SetComment` |
| Language | `Database.CreateLanguage` | `Drop`, `Rename`, `SetOwner`, `SetComment` |
| Cast | `Database.CreateCast` | `Drop`, `SetComment` |
| Operator | `Database.CreateOperator` | `Alter(OperatorChanges)`, `Drop`, `SetSchema`, `SetOwner`, `SetComment` |
| Text search | `Database.CreateTextSearchParser`, `…Template`, `…Dictionary`, `…Configuration` | `Drop`, `Rename`, `SetSchema`, `SetComment`; `SetOwner` on the last two; a dictionary's `AlterOptions`; a configuration's `AddMapping`, `AlterMapping`, `ReplaceDictionary`, `DropMapping` |

The rows from foreign data wrapper on landed as P4.13.5 (`foreign_data_write.go`,
`collation_write.go`, `language_write.go`, `cast_write.go`,
`operator_write.go`, `text_search_write.go`):

- **`OptionChanges{Add, Set, Drop}`** is ALTER … OPTIONS, one statement: the
  server refuses an ADD of an option there is (42710) and a SET or DROP of one
  there is not (42704), so the caller says which. An option named twice or
  holding `=` is refused here.
- **A user mapping's secret** (`IsSecretOption`) goes through `execInSecret`:
  sent as it is, captured and observed as `PasswordPlaceholder`.
- **An operator's name is written unquoted**, so `checkOperatorName` refuses
  any but operator characters.
- Tests: `script_catalog_write_test.go` (statements), `catalog_write_test.go`
  (refusals, mirroring, secrets), `TestLiveCatalogWrites` on pg15–pg19.

- **Where each runs.** A schema-scoped object's statement goes through
  `Database.exec` → `execIn(d.Name)`: the database's own pool, or inside
  `InTransaction` the transaction when it is bound to that database (any
  other is refused, `ErrUnsupported`). A tablespace's, a database's and a
  role's comment go through `s.exec` — they are cluster-wide.
- **The shared forms** (`object_write.go`): `ddlObject` is an object as
  DROP/ALTER/COMMENT ON name it (keyword + DDL name + session), and
  `dropObject`/`renameObject`/`moveObject`/`ownObject`/`commentObject` the
  five forms every handle forwards to, mirroring the changed field through
  `setIfApplied`. `DropOptions{Cascade}` is the one drop choice — CASCADE
  only when asked (P8.7's Delete offers it explicitly). `COMMENT … IS NULL`
  for `""`: the server stores no empty comment, and `Comment` reads `""` for
  none.
- **Names and SQL.** Every name is `QuoteIdent`/`QualifiedName`; a routine
  is named by `Signature()`; a value (enum label, trigger argument, storage
  parameter, extension version, tablespace location) is `QuoteLiteral`. SQL
  the caller writes — a type, a default, a check, a generation or partition
  clause, a view's query, a WHEN, an index expression or predicate — is
  written as given; its field says so. `sqlText` adds a newline after a
  trailing `--` comment, which would swallow the rest of the statement
  without an error (a view's CHECK OPTION, a column's NOT NULL). A routine body is dollar-quoted by
  `pgsql.QuoteDollar` (pg_dump's `appendStringLiteralDQ`: `$$`, then `$_$`,
  `$__$`… — the first whose opening part is not in the body; fuzzed against
  the scanner in `FuzzNames`). Storage parameters are written
  `name = 'value'`, a `toast.` prefix as a qualifier.
- **A schema is required**, never defaulted (`ErrSchemaRequired`): on a
  create, a handle, a referenced table, a parent, a trigger's function, a
  sequence's `OWNED BY` table.
- **Refused before sending** (`ErrInvalidRequest` unless noted): a field the
  constraint's `Kind` does not take (INCLUDE on a check, DEFERRABLE on a
  check, NOT VALID/NOT ENFORCED on a key…); `ConstraintNotNull` (it is the
  column's); a column with more than one of default, identity and
  generation; `NOT VALID` in `CreateTable` and `CreateDomain` — checked on
  15 and 18, CREATE TABLE accepts the table-level words and stores the
  constraint validated anyway; `DropIndexOptions{Concurrently, Cascade}`
  together (the server's 0A000); REFRESH CONCURRENTLY WITH NO DATA; a
  partition with columns or parents, a bound without a parent. A virtual
  generated column and `NOT ENFORCED` before 18 are `ErrUnsupportedVersion`
  (inventory: "virtual generated column", "NOT ENFORCED constraint"), and
  so is the `login` event trigger before 17 ("login event trigger").
- **Not in a transaction block** (checked on 15 and 18, 25001): `CREATE
  INDEX CONCURRENTLY`, `DROP INDEX CONCURRENTLY`, `CREATE TABLESPACE`, `DROP
  TABLESPACE` — `refuseInTx` (`ErrUnsupported`). `REFRESH MATERIALIZED VIEW
  CONCURRENTLY`, `ALTER TYPE … ADD VALUE` and `CREATE EXTENSION` run in one.
- **Left to the server**, each held live with its SQLSTATE: a drop with
  dependents (2BP01: a view over a table, a trigger on a function, a column
  of an extension's type, a non-empty schema, a key a foreign key uses, a
  constraint's index dropped as an index); a tablespace holding a table
  (55000); a NOT VALID check validated against a bad row (23514); REFRESH
  CONCURRENTLY of an unpopulated view (0A000); a trigger on a view
  enabled/disabled (42809, not tested live).
- **Read-back.** Each `CreateX` returns `XByName`'s object (`createdObject`);
  under `WithScript`, or when the read finds nothing, the `…Ref` handle.
  `CreateFunction`/`CreateProcedure` read by schema and name: with overloads
  sharing them, the new one cannot be told from the request's type text
  (`int` is `integer`), so `ErrAmbiguous` becomes the handle too
  (`unlessAmbiguous`), whose `Signature()` names it. An index and a
  constraint are parts — `CreateIndex`/`AddConstraint` return only an error;
  read `Indexes`/`Constraints`.
- **Mirroring**: name, schema, owner, comment on every handle; `Populated`
  after `Refresh`; an enum's `Labels` (inserted where `EnumValuePosition`
  puts them); a sequence's options; a domain's `Default`/`NotNull`; a
  trigger's `Enabled`; an extension's `Version` (when named) and `Schema`.
  Not mirrored: parts (columns, constraints, indexes), a domain's
  constraints, tablespace options.

Tests: `script_table_write_test.go` and `script_object_write_test.go` — the
exact statement of every write and option (156 cases), through
quote-hostile names, captured as run in the object's database (or the
Server's for the cluster-wide ones) with nothing sent to either
(`runScriptCasesIn`). `object_write_test.go` — every refusal, scripting or
not, sending and capturing nothing; the 18 gates; the four statements
refused in a transaction block and a write to another database refused
inside `InTransaction`, the rest on the transaction; mirroring only when
applied (the cluster-wide comments and an event trigger's state too);
empty changes send nothing; the read-backs (handle when hidden or
scripted, error wrapped once). `object_write_internal_test.go` —
`unlessAmbiguous`. `TestLiveObjectWrites` (pg15–pg18), on a throwaway
database written from a Server on postgres: every family created and read
back field by field; the CREATE TABLE captured under `WithScript`, run by
hand in another schema, makes an identical table (columns and constraints);
every ALTER read back equal to the mirror; a NOT VALID check refused then
validated; partitions (a default one, a sub-partitioned one) and
inheritance; CREATE/DROP INDEX CONCURRENTLY for real; an overloaded
function's handle; every trigger and event trigger state, a login event
trigger on 17+, an event trigger refused a plain owner (42501); citext created at 1.5 and updated;
an in-place tablespace (a Server with `allow_in_place_tablespaces`); the
server refusals above; writes rolled back with `InTransaction` leaving
nothing. 56 offline mutations of the write files: 55 caught, the one
survivor (`Database.SetComment`'s mirroring) caught after
`TestClusterCommentsMirrorOnlyWhenApplied` was added.

### Privilege writes and row-level security (`privilege_write.go`, `policy_write.go`)

Landed P4.13.4: gosmo's `ApplyPermission` for PostgreSQL, default
privileges, and row-level security.

| What | API |
|---|---|
| GRANT / REVOKE on an object in a database | `Database.ApplyPrivileges(ctx, Securable, PrivilegeChange)` |
| … on a database, a tablespace, a parameter | `Server.ApplyPrivileges(ctx, Securable, PrivilegeChange)` |
| ALTER DEFAULT PRIVILEGES | `Database.AlterDefaultPrivileges(ctx, DefaultPrivilegeScope{Roles, Schemas, ObjectType}, PrivilegeChange)` |
| Row-level security | `Table.SetRowSecurity(enabled)`, `Table.SetForceRowSecurity(force)` |
| Policies | `Database.CreatePolicy(CreatePolicyRequest{Schema, Table, Name, Restrictive, Command, Roles, Using, WithCheck})`; on the handle `Alter(PolicyChanges{Roles, Using, WithCheck})`, `Rename`, `SetComment`, `Drop` — named `name ON table` |

- **`PrivilegeChange`** is one statement: `Action` (`ActionGrant`,
  `ActionRevoke` — PostgreSQL has no DENY), `Privileges` or `All` (ALL
  PRIVILEGES; exactly one), `Grantees` (`""` is PUBLIC, written `PUBLIC`;
  every other name quoted, so `"current_user"` is a role of that name),
  `GrantOption` (WITH GRANT OPTION on a GRANT, GRANT OPTION FOR on a REVOKE)
  and `Cascade` (REVOKE only, never a default).
- **`Securable`** is `Kind` (the ON keyword: TABLE — which also takes
  views, materialized views and foreign tables — SEQUENCE, DATABASE,
  DOMAIN, FOREIGN DATA WRAPPER, FOREIGN SERVER, FUNCTION, PROCEDURE,
  ROUTINE, LANGUAGE, LARGE OBJECT, PARAMETER, SCHEMA, TABLESPACE, TYPE),
  `Schema` (required exactly for the schema-scoped kinds), `Name` (a large
  object's OID in decimal, a parameter's name — quoted whole, which the
  server lowercases and accepts dotted), `Arguments` (a routine's
  `ArgumentTypeNames`, required: a routine is always named by its
  signature), `Columns` (TABLE only: `GRANT SELECT (a, b)`) and
  `AllInSchema` (`ON ALL TABLES|SEQUENCES|FUNCTIONS|PROCEDURES|ROUTINES IN
  SCHEMA`). Every family's handle gives its own with `Securable()`; an
  aggregate's is a FUNCTION.
- **The allowlist.** A privilege is a keyword, never quoted, so each kind
  takes only its own (`securableKinds`; a column SELECT/INSERT/UPDATE/
  REFERENCES; the default-privilege object types the matching kind's) and
  anything else — a lower-case or injected text included — is
  `ErrInvalidRequest` before sending. MAINTAIN before 17 and default
  privileges on LARGE OBJECTS before 18 are `ErrUnsupportedVersion`
  (inventory: "MAINTAIN privilege", "default privileges on large
  objects"); ALL PRIVILEGES is the server's to expand on any release.
- **Refused before sending** (`ErrInvalidRequest`): an unknown action or
  kind; no grantees; no privileges, or both a list and All; CASCADE on a
  GRANT; a shared kind through `Database.ApplyPrivileges` or the other way
  round; a missing schema (`ErrSchemaRequired`) or name; a schema on a kind
  outside one; columns on anything but one table, or an empty column list
  (nil is the whole table); a routine without argument types, arguments on
  anything else; ALL … IN SCHEMA for a kind without the form, or naming an
  object; a large object that is not a canonical non-zero 32-bit OID; an
  empty FOR ROLE or IN SCHEMA list (nil is the connected role, database-wide).
- **`GRANTED BY` is not offered**: checked on 15–18, a GRANT or REVOKE
  accepts only the current user there (0A000), which is what it records
  anyway. 19 also accepts a role the current user is a member of, or any for
  a superuser, and records it. A superuser's grant is recorded as the owner's.
- **Left to the server**, each held live with its SQLSTATE: an unknown role
  (42704); a sequence named as `SecurableSequence` that is a table (42809);
  a routine's argument types matching none (42883); WITH GRANT OPTION to
  PUBLIC (0LP01); IN SCHEMA on default privileges for schemas (0LP01); a
  used grant option revoked without CASCADE (2BP01); a policy or row-level
  security on a view or foreign table (42809); USING on an INSERT policy or
  WITH CHECK on a SELECT/DELETE one (42601).
- **Where each runs.** `Database.ApplyPrivileges`,
  `AlterDefaultPrivileges` and the policy writes through `Database.exec` (the
  database's own session, the transaction inside `InTransaction` when bound
  to it); `Server.ApplyPrivileges` through `s.exec`. Every one runs in a
  transaction block.
- **Mirroring**: `RowSecurity`, `ForceRowSecurity`, a policy's `Name` and
  `Comment`. Not mirrored: a grant (the server merges it into one ACL item
  per grantee and grantor — read `Privileges` again) and `Policy.Alter`
  (the server renders the expressions, and stores a role list holding
  PUBLIC as PUBLIC alone). An empty `PolicyChanges` sends nothing;
  ALTER POLICY cannot remove an expression, so `""` is refused. A policy's
  command and AS RESTRICTIVE cannot be altered.
- **Read-back.** `CreatePolicy` returns `PolicyByName`'s policy, the
  `PolicyRef` under `WithScript` or when hidden. `Policy` now carries its
  table's `Schema`/`Table` and its `Database()`, from `Table.Policies` too.

Tests: `script_privilege_write_test.go` — the exact statement of every kind,
modifier, default-privilege form, row-level security and policy write (56
cases), quote-hostile, captured in the object's database or the Server's.
`privilege_write_test.go` — every refusal above, scripting or not, sending
and capturing nothing; the gates on 15–18; a write to another database
refused inside `InTransaction` and the rest (a shared object's grant too) on
the transaction; mirroring only when applied; an empty `Alter`; the policy
read-back; every handle's `Securable()`. `TestLivePrivilegeWrites`
(pg15–pg18), on a throwaway database: every privilege of every kind in a
database granted with grant option to two roles (one quote-hostile) and ALL
to PUBLIC, read back through the family's own `Privileges`, a grant option
then everything revoked; column grants; ALL … IN SCHEMA; the captured GRANT
run by hand giving the same ACL; a grant option passed on, refused revoking
without CASCADE (2BP01), revoked with it; the database's, an in-place
tablespace's and a custom parameter's ACLs (the server drops a parameter's
row once back at the default); a large object; default privileges read back
by `DefaultPrivileges` and given to a table the role creates afterwards,
large objects on 18; row-level security and policies — a plain role seeing
0, 2, 1, 0 rows through default deny, a permissive policy, its alter and a
restrictive one, the owner filtered only when forced, a captured CREATE
POLICY run by hand; the server refusals above; a rolled-back
`InTransaction` leaving nothing. A live test never grants on a
pre-existing object: a revoke back to the default leaves an explicit ACL
where there was NULL (a first version did this to `pg_default`, which the
sweep caught). 39 offline mutations of `privilege_write.go`,
`policy_write.go` and `policy.go`: 37 caught, the two survivors
(`RowSecurity` mirrored under `WithScript`, `PolicyByName` without its name
condition) caught after the tests were tightened.

### Schemas and privileges (`schema.go`, `privileges.go`)

Landed P4.3 (reads; the writes are P4.13.3 and P4.13.4). gosmo's `Schema`
(ID, name, owner) plus what SQL Server keeps elsewhere:
`Database.Schemas(ctx, ObjectFilter)`, `Database.SchemaByName(ctx, name)`
(exact, `ErrNotFound`), `Database.SchemaRef(name)` (lookup-free, `Name`
only), `Schema.Database()`. `pg_namespace` is per database, so the read goes
through **`s.onDatabase(ctx, d.Name)`** — the database's own pool, or the
transaction's when it is that database. One statement, `schemaSelect`, with
the ACL and the default privileges as parallel arrays in two `LEFT JOIN
LATERAL`s, zipped in Go.

| Field | Source |
|---|---|
| `Origin` | `originColumns` over `pg_namespace`: `IsSystem` the schema's own name; `Extension` an extension's schema (`ALTER EXTENSION … ADD SCHEMA`, or created by its script — not `CREATE EXTENSION … SCHEMA s`) |
| `OID`, `Name`, `Owner` | `oid`, `nspname`, `pg_get_userbyid(nspowner)` (`public` is `pg_database_owner`'s) |
| `Privileges` | `aclexplode(COALESCE(nspacl, acldefault('n', nspowner)))` `WITH ORDINALITY`: one `PrivilegeGrant{Grantee, Grantor, Privilege, Grantable}` per privilege, in the server's ACL order; PUBLIC is `Grantee ""` |
| `PrivilegesDefault` | `nspacl IS NULL`: never granted or revoked (a GRANT then REVOKE back to the same value leaves it false) |
| `DefaultPrivileges` | `pg_default_acl` with `defaclnamespace = oid`, by role name, type code, ACL order, grouped per (role, type) |
| `Comment` | `obj_description(oid, 'pg_namespace')` |

`privileges.go` is shared by every later family: `aclLateral(acl, alias)` /
`aclColumns` / `privilegeArrays` read any `aclitem[]` expression;
`defaultPrivilegeLateral`/`defaultPrivilegeArrays` a schema's
`pg_default_acl` entries. pgmo never parses `aclitem` text (its role-name
quoting is its own); `aclexplode` gives OIDs, named through
`pg_get_userbyid`. A family reads `COALESCE(acl, acldefault(kind, owner))`
so `Privileges` are what the server checks, and says apart a never-set ACL.

`Database.DefaultPrivileges(ctx)` reads every entry of the database, the
database-wide ones (`Schema` empty) with them; by role, database-wide first,
schema, type code. A database-wide entry *replaces* the type's hard-wired
default (so `REVOKE ALL … FROM` the owner reads as an entry with no
`Grants`); an IN SCHEMA one adds to it. Keyed on the name, it works on a
`DatabaseRef`. `DefaultPrivilegeObjectType` is the catalog code; `String()`
is the ON clause (`TABLES` … `LARGE OBJECTS`, 18+). All orders are the
catalog's own types (`name`, `"char"`), so byte order whatever the
database's collation.

An `ObjectFilter`'s `Name` and `Schema` both match the schema's name,
`System` the system-schema rule, `ExtensionMember` the schema's own
membership.

`Database.SchemaSizes(ctx, f)` → `[]*SchemaSize` (OID, name, `Size`) reads
every schema `f` keeps in one round trip, on demand: the sum of
`pg_total_relation_size` over its `r`/`m`/`S`/`t` relations — each with its
indexes and TOAST table, wherever that lives; `pg_toast`'s own is its TOAST
tables, counted again under their owners' schemas (pgMS's Schemas folder
Details, W10).

Tests: `schema_test.go` (pgmotest: every field, routed to the schema's
database, the name bound; the filter's exact tail and `ExtensionMember`;
not found, a server error and each short array wrapped once; `SchemaRef`;
`DefaultPrivileges` with an emptied entry and an unknown code; `String`).
Sixteen mutations, all caught (the `PUBLIC` mapping live only). Live,
`TestLiveSchemas` on pg15–pg18: grants with and without GRANT OPTION and to
PUBLIC, IN SCHEMA entries by two roles, database-wide entries including an
emptied one, case-only names, a never-set and a reset ACL, an adopted
extension schema, `public`, `System` and `ExtensionMember`, and the listing
read again as a plain role, identical. The sweep reads `app` (ACL, IN
SCHEMA entry, comment), `public` and the database's entries.

### Tables (`table.go`, `table_column.go`, `table_constraint.go`, `index.go`, `trigger.go`, `policy.go`)

Landed P4.4 (reads; the writes are P4.13.3). gosmo's lean `Table` plus
reads of its parts: `Database.Tables(ctx, ObjectFilter)`,
`Database.TableByName(ctx, schema, name)` (exact; an empty schema is
`ErrSchemaRequired`, never resolved through `search_path`; a view or
sequence of that name is `ErrNotFound`), `Database.TableRef(schema, name)`
(lookup-free, names only), `Table.Database()`, `QualifiedName()`. A table is
a `pg_class` row of kind `r` or `p` — partitions included — read through
**`s.onDatabase`**, one statement with the ACL as an `aclLateral`.

| Field | Source |
|---|---|
| `Origin` | `originJoinColumns` over `pg_class`: temporary tables (`pg_temp_N`) are `IsSystem` |
| `OID`, `Schema`, `Name`, `Owner` | `oid`, `nspname`, `relname`, `pg_get_userbyid(relowner)` |
| `Kind` | `relkind` as `RelationKind` (every code, `String()` as psql names it; reused by P4.5/P4.12) |
| `Persistence` | `relpersistence`: permanent, `UNLOGGED`, `TEMPORARY` |
| `IsPartition`, `PartitionKey`, `PartitionBound` | `relispartition`, `pg_get_partkeydef(oid)`, `pg_get_expr(relpartbound, oid)` (`"DEFAULT"`: `IsDefaultPartition()`) |
| `Parents` | `pg_inherits` by `inhseqno`, as `[]ObjectName{Schema, Name}` |
| `Tablespace` | `spcname` of `reltablespace`, empty for the database's default |
| `Options` | `reloptions`, then the TOAST table's prefixed `toast.`, as `ParameterSetting`s |
| `RowSecurity`, `ForceRowSecurity` | `relrowsecurity`, `relforcerowsecurity` |
| `ReplicaIdentity` | `relreplident`; `ReplicaIdentityIndex` is the index with `Index.ReplicaIdentity` (`indisreplident`) |
| `IdentityIndex` | `identityIndexJoin`: the index `relreplident` names is there, which `REPACK (CONCURRENTLY)` needs |
| `RowEstimate` | `reltuples::bigint`; -1 never vacuumed or analyzed |
| `Privileges`, `PrivilegesDefault` | `aclexplode(COALESCE(relacl, acldefault('r', relowner)))`, `relacl IS NULL` |
| `Comment` | `pg_description`, joined (`classCommentJoin`) |

The listing (`tableListSelect`) reads the parents through one grouped join
(`tableParentsJoin`) and by name (`tableSelect`) through a subquery, which a
grouped read of all of `pg_inherits` would make slower. With a subquery per row
for the extension, the comment and the parents, 30,000 tables took 5.1 s on pg15
and pg18, half of it JIT (§ Routines); joined, 0.8 s, estimated at 30,000 rather
than 829,000.

The parts are read on demand, one statement each keyed by the OID bound as
`$1`; a `TableRef` (OID 0) is refused with `ErrHandleNotLoaded` before
anything is sent — as gosmo's `requireLoaded`, so an empty list always means
none:

| Read | Catalog | Notes |
|---|---|---|
| `Columns` → `[]*Column` | `pg_attribute` (`attnum > 0`, not dropped) + `pg_attrdef`, `pg_type`, `pg_collation`, `attacl` | `Type` is `format_type(atttypid, atttypmod)` for a `pg_catalog` type and schema-qualified otherwise (the element's schema for an array), whatever the path; `Default` vs `GenerationExpression` split on `attgenerated` (`v`, virtual, 18+); `Collation` only when not the type's own (psql's rule); `StatisticsTarget` `COALESCE(attstattarget, -1)` — the column is `int4` on 15–16 and a nullable `int2` from 17, the same read on both; `IsLocal`/`InheritCount`; `DefaultStorage` (`typstorage`), `Compression`, `Options` (`attoptions`); `IdentitySequence`, the sequence depending on the column (`pg_depend` `i`), its ACL and comment included; `Inherited`, the first parent's column of the name; the column ACL with no default (NULL is none) |
| `Constraints` → `[]*Constraint` | `pg_constraint` (`contype <> 't'`) | `pg_get_constraintdef`; `conkey`/`confkey` named in key order; `Enforced` is `conenforced` from 18 and `true` before (`colSince`, golden `constraint.sql`); 18's NOT NULL rows (`contype 'n'`) are listed; a key's copies for the partitions of the table it references (`conparentid` on the same table) are not; `Index` for `p`/`u`/`x`; FK actions and match type as `ForeignKeyAction`/`ForeignKeyMatch`, empty for other kinds |
| `ReferencingForeignKeys` → `[]*Constraint` (`Database.ForeignKeysReferencing(ctx, oids)` for several tables) | `pg_constraint` (`contype = 'f'`, `confrelid = ANY($1)`) | the keys on other tables, and a self-reference; `Constraint.Table` is the one each is on; a referencing partition's copy of its parent's key is left out, a referenced partition's kept; golden `referencing_foreign_keys.sql` |
| `Indexes` → `[]*Index` | `pg_index` + `pg_class`, `pg_am`, `pg_constraint`, `pg_tablespace`, `pg_inherits` | `pg_get_indexdef` (table always qualified); `KeyColumns`/`IncludedColumns` per column from `pg_get_indexdef(oid, k, true)` over `indnkeyatts`/`indnatts`; `Predicate`; `Valid`; `NullsNotDistinct` (15); `Constraint` it enforces; `Parent`, the partitioned index a partition's is attached to (P5.1), and `Root`, the topmost one (`pg_partition_root`); `ColumnStatistics`, the `attstattarget` set on its expressions |
| `Triggers` → `[]*Trigger` | `pg_trigger` (`NOT tgisinternal`) + `pg_proc` | the trigger family's read keyed by the table's OID (§ Triggers and event triggers) |
| `Policies` → `[]*Policy` | `pg_policy` | `Schema`/`Table` (the table's), `Command`, `Permissive`, `Roles` in stored order (PUBLIC `""`), `Using`/`WithCheck`; one by name: `Database.PolicyByName(schema, table, name)`, `PolicyRef` (P4.13.4) |
| `Rules` → `[]*Rule` (`rule.go`, P5.2) | `pg_rewrite` (`ev_type <> '1'`: a view's `_RETURN` rule is its definition) | `Event` (`RuleEvent`), `Instead`, `Enabled` in a trigger's codes (`TriggerEnabled`), `Definition` = `pg_get_ruledef` (relation always qualified, `;` included), the relation's `Origin`; also `View.Rules`; one by name: `Database.RuleByName(schema, table, name)`, `RuleRef` |
| `StatisticsObjects` → `[]*StatisticsObject` (`statistics.go`, P5.2) | `pg_statistic_ext` | its own `Schema`/`Name`/`Owner`/`Origin` (`catalogStatisticExt`), `Table`, `Kinds` (`StatisticsKind`), `Columns` by `stxkeys` order, `Expressions` (`pg_get_statisticsobjdef_expressions`), `StatisticsTarget` `COALESCE(stxstattarget, -1)` (`int4` 15–16, nullable `int2` 17+), `Definition` = `pg_get_statisticsobjdef` (its own name always qualified); also `MaterializedView.StatisticsObjects`; one by name: `Database.StatisticsObjectByName(schema, name)`, `StatisticsObjectRef` |
| `ColumnStatistics` → `[]*ColumnStatistics` (`column_statistics.go`) | `pg_attribute` LEFT JOIN `pg_stats` by names | every column in `attnum` order, twice where ANALYZE gathered the table with its children (`Inherited`); `Visible` is `pg_stats`'s own test (`has_column_privilege` SELECT, `row_security_active`), so hidden reads apart from never analyzed (`Analyzed`); `NullFraction`, `AvgWidth`, `DistinctValues` (`n_distinct`), `Correlation`/`HasCorrelation`, `CommonValues`, `HistogramBounds` (array lengths), `StatisticsTarget` `COALESCE(attstattarget, -1)`; also `MaterializedView.ColumnStatistics` |
| `ExtendedStatistics` → `[]*ExtendedStatistics` (`column_statistics.go`) | `pg_statistic_ext` LEFT JOIN `pg_stats_ext` by names | each statistics object in `StatisticsObjects`' order, twice where inherited too; `Visible` is `pg_stats_ext`'s test (`pg_has_role` on the table owner, `row_security_active`), `Built` a `pg_stats_ext` row; `NDistinct`/`Dependencies` as the server prints them (keyed by column number), `CommonValues`; expression statistics (`pg_stats_ext_exprs`) not read; also `MaterializedView.ExtendedStatistics` |
| `Children` → `[]ChildTable` | `pg_inherits` (`inhparent = oid`) | direct only; `Kind` may be a foreign table; `PartitionBound`, `DetachPending`; the child's own `Owner` and ACL (`Privileges`), not the parent's |
| `Descendants` → `[]ChildTable` | `pg_inherits`, recursive | every level, each table once: what a statement on the table without `ONLY` reaches |
| `Size` → `TableSize` | `pg_table_size`, `pg_indexes_size`, `pg_total_relation_size` | on demand (stats files); any role may call them; 0 for a partitioned table; a dropped table is `ErrNotFound` |
| `Database.TableSizes(ctx, f)` → `[]*TableSizeRow` | the same three, over every `r`/`p` relation `f` keeps (`relationFilterColumns`) | `Size` for a whole listing in one round trip (pgMS's Tables folder Details, P8.4c2); a table dropped mid-read is 0 |
| `IndexSizes` → `[]*IndexSize` | `pg_index` + `pg_class`, `pg_table_size(indexrelid)` (psql's `\di+`) | each index's every fork, in `Indexes`' order, one round trip; also `MaterializedView.IndexSizes` (pgMS's Indexes folder Details, W10) |

**Rendered text follows the session's `search_path`.** `pg_get_expr`,
`pg_get_constraintdef`, `pg_get_triggerdef` and the expressions inside
`pg_get_indexdef` leave a name visible on the path unqualified
(`nextval('s'::regclass)` vs `nextval('app.s'::regclass)` — checked on pg15
and pg18), as psql's `\d` shows. pgmo does not set the caller's path; the
structured fields (`Column.Type`, `Collation`, `Constraint.ReferencedTable`,
`Trigger.Function`, `Parents`) are qualified whatever it is. The P5
scripter must render under a fixed path (`OPEN-THREADS.md` § Tables).

An `ObjectFilter`'s `Name` matches `relname`, `Schema` `nspname`, `System`
the system-schema rule, `ExtensionMember` the table's own membership. Order
is schema then name, byte order (`name` columns).

Tests: `table_test.go` (pgmotest: every field of each type from its own
column, with a field-count guard per type; routed to the table's database,
names bound as `$1`/`$2`, parts keyed by the OID; the filter's exact tail;
`ErrSchemaRequired` and every part's `ErrHandleNotLoaded` before anything
is sent; not found, server errors and short arrays wrapped once;
`conenforced` by version; `tgtype` decoding; each code's `String`).
Thirty mutations: twenty-one caught offline, seven only live (the collation and type-qualification rules, the partial-index predicate's pretty form, `tgparentid`, the policy role order, `inhparent`, `pg_total_relation_size`), and the parents' order once the fixture's two parents were in different schemas; one equivalent — joining an array's element type for its schema — and that join was removed, since an array type is always in its element's schema. Live, `TestLiveTables` on pg15–pg18: identity, an
extension's type, defaults, stored (and on 18 virtual) generated columns,
an enum array, `COLLATE "C"` with `EXTERNAL` storage and a statistics
target, a column grant and comment, a sequence default, a domain; a
`NOT VALID` check (and on 18 a `NOT ENFORCED` one and the NOT NULL rows); a
deferrable `MATCH FULL` foreign key with actions, an exclusion constraint,
storage parameters on a table and its TOAST table, a partial expression
index with `INCLUDE` and a fillfactor, an `ENABLE REPLICA` trigger on
`UPDATE OF` with `WHEN`, a deferrable constraint trigger (and no foreign-key
trigger), forced RLS with a restrictive and a permissive policy; range
partitions with a DEFAULT, a partitioned index and an inherited trigger;
two-parent inheritance with an inherited check; an unlogged extension
member; case-only names; a temporary table; every `TableRef` read refused;
and the listing with every part read again as a plain role, identical.

### Views and materialized views (`view.go`)

Landed P4.5 (reads; the writes are P4.13.3). Two types, as CREATE VIEW and
CREATE MATERIALIZED VIEW are two statements and pgMS shows two folders:
`Database.Views` / `ViewByName` / `ViewRef` (`pg_class` kind `v`) and
`Database.MaterializedViews` / `MaterializedViewByName` /
`MaterializedViewRef` (kind `m`), each with `Database()` and
`QualifiedName()`. Through **`s.onDatabase`**, one statement each, the ACL
an `aclLateral` (`acldefault('r', …)`: a view takes a table's privileges).
Each by-name read finds its own kind alone — a table, view or materialized
view of the name is `ErrNotFound` to the others — and an empty schema is
`ErrSchemaRequired`. The listings take `relationFilterColumns`, the
tables' filter (renamed from `tableFilterColumns`).

| Field | View | MaterializedView | Source |
|---|---|---|---|
| `Origin`, `OID`, `Schema`, `Name`, `Owner` | ✓ | ✓ | as `Table`; `information_schema`'s views are `IsSystem` |
| `Definition` | ✓ | ✓ | `pg_get_viewdef(oid)`, non-pretty as `pg_dump`: leading space to closing `;` |
| `CheckOption` | ✓ | | `check_option` from `pg_options_to_table(reloptions)`: `""`, `local`, `cascaded` (`ViewCheckOption`, `String()` NONE/LOCAL/CASCADED) |
| `SecurityBarrier`, `SecurityInvoker` | ✓ | | the parameter cast `::boolean` server-side, so `on`, `1`, `true` agree; `false` when unset |
| `Options` | ✓ | ✓ | `reloptions` as stored (a view's includes the three above); a materialized view's then its TOAST table's, `toast.`-prefixed (`relationOptions`) |
| `Populated` | | ✓ | `relispopulated`: false after `WITH NO DATA` |
| `Tablespace`, `RowEstimate` | | ✓ | as `Table` |
| `Privileges`, `PrivilegesDefault`, `Comment` | ✓ | ✓ | as `Table` |

Parts, on demand and keyed by the OID with the tables' own queries — a Ref
is `ErrHandleNotLoaded` before anything is sent: `View.Columns` and
`MaterializedView.Columns` (`columnsQuery`; a view's column may carry a
`DEFAULT`, grants and a comment, its `Storage` is its type's and means
nothing), `MaterializedView.Indexes` (`indexesQuery`) and
`MaterializedView.Size` (`tableSizeQuery`, a `TableSize`) and
`MaterializedView.IndexSizes` (`indexSizesQuery`, as `Table.IndexSizes`).
`Database.MaterializedViewSizes(ctx, f)` is `TableSizes` over `m` relations
(`relationSizes`, the same `TableSizeRow`).

**The definition follows the session's `search_path`** as every rendered
expression (§ Tables): `FROM app.t` reads `FROM t` once `app` is on the
path — checked on pg15 and pg18, and pinned by the live test.

Tests: `view_test.go` (pgmotest: every field of both types from its own
column with a field-count guard; names bound as `$1`/`$2`, routed to the
view's database; each option's exact fragment; both filters' exact tail;
`ErrSchemaRequired`, not found, server errors and a short ACL wrapped once;
every Ref part refused before sending; parts keyed by the OID; a dropped
materialized view's size `ErrNotFound`; `ViewCheckOption.String`). Live,
`TestLiveViews` on pg15–pg18: both security parameters written as `on`
and `1` with a cascaded check option, a local check option over a view, a
column default, grants to PUBLIC and on a column, comments, a case-only
name, an extension member with an extension's type, `information_schema`
as system; a materialized view `WITH NO DATA` with its own and its TOAST
table's parameters, and a populated, analyzed one with a unique index; the
definition under two paths; each by-name read refusing the other kinds;
every Ref refused; and both listings with their parts read again as a
plain role, identical.

### Sequences (`sequence.go`)

Landed P4.7 (reads; the writes are P4.13.3). `Database.Sequences` /
`SequenceByName` / `SequenceRef` (`pg_class` kind `S` joined to
`pg_sequence`), with `Database()`, `QualifiedName()` and the derived
`IsOwned()`. What the `pg_sequences` view shows, read from the catalogs
beneath it, plus what it leaves out. Through **`s.onDatabase`**, one
statement; the extension, the owning column and the comment are joins
(`originJoin`, `pg_description`), not a subquery per row — the estimate
over 3,000 sequences is ~1.2 k, 0.15 s on pg15 and pg18. The ACL is an
`aclLateral` over `acldefault('s', …)`. A by-name read finds a sequence
alone (a table or view of the name is `ErrNotFound`); an empty schema is
`ErrSchemaRequired`. The listing takes `relationFilterColumns`; every
session's temporary sequences are `IsSystem` (`pg_temp_N`), and another
session's are listed, as `Tables` lists its temporary tables.

| Field | Source |
|---|---|
| `Origin`, `OID`, `Schema`, `Name`, `Owner` | as `Table` |
| `Persistence` | `relpersistence` (`Persistence`, shared with `Table`) |
| `DataType` | `format_type(seqtypid, NULL)`: `smallint`, `integer`, `bigint` — always `pg_catalog`'s |
| `Start`, `Increment`, `MinValue`, `MaxValue`, `Cache`, `Cycle` | `pg_sequence`; the bounds are stored even for `NO MINVALUE`/`NO MAXVALUE`; every value fits an `int64` (no decimal sequences, unlike SQL Server) |
| `OwnedBy`, `OwnedByColumn`, `Identity` | the sequence's one `pg_depend` row on a `pg_class` column, deptype `'a'` (OWNED BY, serial) or `'i'` (identity); checked on pg15/pg18 that a sequence has no other dependency on a relation |
| `Privileges`, `PrivilegesDefault`, `Comment` | as `Table`, the default `acldefault('s')` (the owner's SELECT, UPDATE, USAGE) |

**The last value is read on demand, not listed**: `Sequence.LastValue(ctx)
(value, called, err)`, keyed by the OID (a Ref is `ErrHandleNotLoaded`, a
dropped sequence `ErrNotFound`). `pg_sequence_last_value` opens the
sequence and answers differently by version — found on the lab: without
SELECT or USAGE, pg15 raises 42501 where pg18 answers NULL; for another
session's temporary sequence both answer NULL; NULL also means "not called
since CREATE / RESTART / `setval(…, false)`". So `pg_sequences.last_value`
cannot tell the cases apart, and a listing carrying it would differ by role.
The read asks the three questions first (`has_sequence_privilege(…,
'SELECT,USAGE')`, `pg_is_other_temp_schema`, unlogged in recovery) and
calls the function only past them: no privilege →
`unsupportedf(…, ErrDefinitionHidden)`; another session's temporary, or an
unlogged sequence on a standby → `ErrUnsupported`; NULL → `called` false.
The value is the one stored in the sequence, which a session's `CACHE`
runs ahead of: one `nextval` under `CACHE 5` stores the fifth value.

Tests: `sequence_test.go` (pgmotest: every field from its own column with a
field-count guard; names bound as `$1`/`$2`, routed to the sequence's
database; each join's exact fragment; the filter's exact tail;
`ErrSchemaRequired`, not found, server errors and a short ACL wrapped once;
the Ref refused before sending; `LastValue` keyed by the OID with each
guard's fragment, and each case of its row: called, never called, no
privilege, another session's temporary, unlogged on a standby, dropped, a
server error). Live, `TestLiveSequences` on pg15–pg18: defaults, a
descending smallint `CYCLE` with bounds and `CACHE`, a serial, an identity
and an OWNED BY column (checked against `pg_get_serial_sequence`), unlogged,
a case-only name, an extension member, another session's temporary
sequence; grants WITH GRANT OPTION and to PUBLIC and a never-set ACL; every
listed sequence equal to `pg_sequences`' row; the last value through
`nextval`, `setval` both ways and `RESTART`; each refusal; and the listing
read again as a plain role, identical, its last values following its
privileges. 14 mutations, all caught offline; live, 11 — of the other
three, the unlogged-on-a-standby guard needs a standby the lab lacks, and
the SQL's other-temp guard is equivalent on 15–18 (the function answers
NULL there and the Go check refuses it).

### Types and domains (`type.go`, `domain.go`)

Landed P4.8 (reads; the writes are P4.13.3). Two types, as two statements
and two OE folders (Types, Domains), both from `pg_type` through
**`s.onDatabase`**, sharing `typeFilterColumns` (`t.typname`, `n.nspname`,
the system schema, `isExtensionMember(catalogType, …)`). A by-name read
finds its own family alone; an empty schema is `ErrSchemaRequired`; a Ref
holds the names.

**`Type`** (`Database.Types` / `TypeByName` / `TypeRef`) is every kind but
a domain: `Kind` (`TypeKind`: base, composite, enum, pseudo, range,
multirange). Left out, as psql's `\dT` does, because each is part of
another object: the array the server makes beside every type (`_name`, its
element's `typarray`, tested on the `te` join `typeJoins` already makes for
`Element`) and a relation's row type (`typrelid` of a relkind other than
`c`). A multirange is listed — a column can be declared with it and CREATE
TYPE … AS RANGE names it — though it is created and dropped with its range.
Checked on the lab: every `pg_type` row is a listed Type, a domain, an
implicit array or a row type (`TestLiveTypes` counts them).

| Field | Source |
|---|---|
| `Origin`, `OID`, `Schema`, `Name`, `Owner` | as `Table`, the origin over `catalogType` |
| `Kind`, `Category`, `Preferred`, `Shell` | `typtype`, `typcategory` (`TypeCategory`, the documentation's names), `typispreferred`, `NOT typisdefined` (a shell type, `CREATE TYPE name;`, stored as a pseudo-type) |
| `Input` … `Subscript` | the eight `regproc` columns as `ObjectName`s (`procedureJoin`); every type has an input and output function, CREATE TYPE names them for a base type alone |
| `InternalLength`, `PassedByValue`, `Alignment`, `Storage`, `Delimiter` | `typlen` (-1 varlena, -2 cstring), `typbyval`, `typalign` (`TypeAlignment`), `typstorage` (`StorageKind`, shared with `Column`), `typdelim` |
| `Element` | `typelem` by `typeName` — a base type's ELEMENT (point's `double precision`); never an implicit array's, those are not listed |
| `Default`, `HasDefault`, `Collatable` | `typdefault` (an empty literal is a default), `typcollation <> 0` |
| `Labels` | `pg_enum` by `enumsortorder` — not creation order once `ADD VALUE BEFORE/AFTER` ran |
| `Attributes` | the composite relation's live `pg_attribute` rows: name, type OID, `typeNameWithModifier`, a collation only when not the type's own, comment |
| `Subtype`, `SubtypeOperatorClass`, `Collation`, `Canonical`, `SubtypeDiff`, `Multirange` | `pg_range` on `rngtypid`; the operator class is stored even when defaulted |
| `Range` | `pg_range` on `rngmultitypid`: a multirange's range |
| `Privileges`, `PrivilegesDefault`, `Comment` | `typacl` over `acldefault('T')` (PUBLIC's USAGE and the owner's); `pg_description` |

Each kind's children are one grouped read joined by OID — `typeEnumLabels`
over `pg_enum`, `typeAttributes` over the composite relations' attributes —
not a subquery per type (§ Routines). The listing of pg_catalog's 107 types
is estimated at ~1.3 k (far under `jit_above_cost`), ~40 ms to run and ~65
ms to plan its ~50 joined relations on pg15 and pg18.

**`Domain`** (`Database.Domains` / `DomainByName` / `DomainRef`), `typtype
'd'`: `BaseTypeOID`/`BaseType` (`format_type(typbasetype, typtypmod)`
qualified by `typeNameWithModifier` — the shared form of `columnTypeName`,
so `varchar(10)` keeps its modifier and a user type its schema whatever the
path); `NotNull` (`typnotnull`); `Default` (`pg_get_expr(typdefaultbin,
0)`, as pg_dump, so a renamed object is named as it is now — rendered under
the session's `search_path`, like every expression); `Collation` only when
it differs from the base type's (a domain over a domain inherits it);
`Constraints []DomainConstraint{Name, Kind, Definition, Validated, Comment}` from
`pg_constraint` on `contypid`, one grouped read, by name; ACL and comment as
`Type`. **Found on the lab: from 17 a domain's NOT NULL is also a named
`pg_constraint` row** (contype `'n'`, `d_not_null` unless `CONSTRAINT name
NOT NULL` named it — the name given is lost on 15 and 16), so
`Constraints` holds it there beside the CHECKs while `NotNull` reads alike on
every release. A domain over a domain has no constraints of its own; the
base's apply. No gate: the catalogs' columns are identical on 15–18.

Tests: `type_test.go`, `domain_test.go` (pgmotest: every field from its own
column with a field-count guard; names bound as `$1`/`$2`, routed to the
type's database; each join's and grouped read's exact fragment; the
filter's exact tail; `ErrSchemaRequired`, not found, server errors, short
attribute / constraint arrays and ACLs wrapped once; the Refs; every
`String()`). Live, `TestLiveTypes` and `TestLiveDomains` on pg15–pg18 —
enums in sort order, empty enum and composite, a dropped attribute,
attribute collations and modifiers, ranges with a diff function, a
collation and a named multirange, citext's base type, pg_catalog's
`int4range`/`point`/`box`/`varchar`/`text`/`anyelement`; what is no Type
refused; every `pg_type` row accounted for; domains with collation,
default, NOT NULL (the 17+ rows), a NOT VALID CHECK, over a domain, over an
enum array; information_schema's as system; a case-only name; grants; the
listings read again under a `search_path` holding `app` and as a plain
role, identical. Sweep: `Type`/`Domain` swept types, `sweepTypes`.

### Triggers and event triggers (`trigger.go`, `event_trigger.go`)

Landed P4.9 (reads; the writes are P4.13.3). Two families, as SQL Server's
DML and DDL triggers are (gosmo's `Trigger` and `DatabaseTrigger`).

**Triggers** were a table's part from P4.4; P4.9 made them a family of the
database: `Database.Triggers(ctx, ObjectFilter)` (every relation kind that
takes one — table, partitioned table, view, foreign table),
`TriggerByName(ctx, schema, table, name)`, `TriggerRef(schema, table,
name)`, and the per-relation reads `Table.Triggers` and `View.Triggers` —
one select (`triggerSelect`), narrowed by `tgrelid` for a relation. A
trigger has **no schema of its own**: its name is unique on its relation,
and DDL names it `name ON schema.relation`, so it is addressed by three
names and `Trigger.QualifiedTable()` gives the relation. Its `Origin` is
the relation's (a trigger is created, dumped and dropped with it; `ALTER
EXTENSION … ADD` takes no TRIGGER), and the filter's Schema/System/
ExtensionMember are the relation's too; Name is the trigger's. Internal
triggers (`tgisinternal`, a foreign key's) are never read — by name either.

| Field | Source |
|---|---|
| `Origin`, `Schema`, `Table`, `TableKind` | the relation's `pg_class` row (`originJoin`), `relkind` |
| `OID`, `Name`, `Definition` | `pg_get_triggerdef(oid)` (non-pretty: table qualified) |
| `Timing`, `Events`, `ForEachRow` | `tgtype` decoded (server order) |
| `UpdateColumns` | `tgattr` named in the order given (`UPDATE OF b, a` stays `b, a`) |
| `Function` | `tgfoid`; a trigger function takes no arguments, so `FunctionByName(…, []OID{})` finds it |
| `Arguments` | `tgargs`, split server-side (below) |
| `Enabled`, constraint flags, `Inherited`, `ParentEnabled` | `tgenabled`, `tgconstraint`/`tgdeferrable`/`tginitdeferred`, `tgparentid <> 0`, the parent trigger's `tgenabled` |
| `OldTable`, `NewTable` | `tgoldtable`, `tgnewtable` (REFERENCING) |
| `HasCondition` | `tgqual IS NOT NULL`; the text is in `Definition` alone — `pg_get_expr(tgqual, tgrelid)` refuses it ("expression contains variables of more than one relation", pg15 and pg18) |
| `Comment` | `pg_description` join |

**Arguments.** `tgargs` is a `bytea` of each argument's bytes in the
database's encoding, each followed by a NUL (`convert_from` refuses it
whole: a NUL is no character). It is split as text: `encode(…, 'escape')`
writes a NUL as `\000`, a backslash as `\\` and a high byte as `\ooo`;
every `\\` is rewritten `\134` (the same byte), so every backslash left
starts a three-digit escape and `\000` is found only where a NUL was; each
piece is `decode`d and `convert_from` the database's encoding, so the
server converts it to the client's as any text. Checked on the lab against
an independent split in Go of the raw bytes, with a quote, an empty
argument, `a\000b`, multibyte text, a LATIN1 database, and
`standard_conforming_strings` off (the literals are `E''`). The first form
split with `generate_series` over the bytes: the planner prices each call
at 15, ~52 k over 3,000 triggers — 6,000 would cross `jit_above_cost`. As
`unnest` the estimate over 6,000 is ~5–6 k (0.5 s through psql on pg15
and pg18); a relation's read pushes `tgrelid` into both grouped
joins (keyed `(oid, tgrelid)`), cost ~100, 6 ms.

**`Definition` follows the session** twice over: its names the
`search_path` (§ Tables), and its argument literals
`standard_conforming_strings` — off, `'a\000b'` is rendered `'a\\000b'`
(found on the lab; pinned by `TestLiveTriggers`). `Arguments` do not.

**Event triggers**: `Database.EventTriggers(ctx, ObjectFilter)`,
`EventTriggerByName(ctx, name)`, `EventTriggerRef(name)`, from
`pg_event_trigger` through the database's own pool (one statement;
extension and comment are joins). An event trigger has no schema
(`QualifiedName()` is the quoted name; a Schema criterion is ignored);
`pg_event_trigger` is readable by every role, so the listing is the same
for all. Fields: `Origin` (`IsSystem` = `oid < 16384`, the rule for a
schema-less object — no built-in row exists; `Extension` by `pg_depend` on
the new `catalogEventTrigger`, set by `ALTER EXTENSION … ADD EVENT
TRIGGER`), `OID`, `Name`, `Owner`, `Event` (`EventTriggerEvent`:
`ddl_command_start`, `ddl_command_end`, `sql_drop`, `table_rewrite`,
`login` — 17+, refused by 15–16's parser, a value not a column so no
gate), `Function`, `Enabled` (`TriggerEnabled`, shared), `Tags` (`evttags`
as stored — upper case — nil for every command), `Comment`. Checked on the
lab first: `pg_trigger` and `pg_event_trigger` identical on pg15–pg18.

Tests: `trigger_test.go` (pgmotest: every field of three triggers — on a
system-schema extension member's table, a view, a foreign table — with a
field-count guard; each join's exact fragment; the per-table and per-view
reads keyed by the OID; the listing's filter tail and order; by-name names
bound as `$1`–`$3`, `ErrSchemaRequired`, not found, server errors wrapped
once; the Ref), `event_trigger_test.go` (likewise; a Schema criterion
pushes nothing). Live, `TestLiveTriggers` on pg15–pg18: UPDATE OF out of
table order with WHEN and REPLICA, arguments as above, transition tables,
DISABLE, a comment, a case-only name, a foreign key's triggers left out
(by name too), a constraint trigger, a view's INSTEAD OF and statement
triggers, a partition's inherited one, a foreign table's, an extension
member table's; every non-internal `pg_trigger` row listed once; filters;
the listing again under `standard_conforming_strings` off and as a plain
role; a LATIN1 database. `TestLiveEventTriggers`: every event (login on
17+), tags, ENABLE ALWAYS/DISABLE, an extension member, a case-only name,
matched to `pg_event_trigger` row for row, identical as a plain role, none
seen from another database. 25 mutations, all caught (4 live only; UPDATE
OF's order after the fixture put its columns out of table order).

### Extensions (`extension.go`)

Landed P4.10 (reads; the writes — CREATE, ALTER … UPDATE / SET SCHEMA,
DROP — are P4.13.3). SQL Server has no counterpart. Three reads, all
through the database's own pool and the same for every role
(`pg_extension` is readable by all; `pg_available_extensions()` and
`pg_available_extension_versions()` are executable by PUBLIC — checked on
pg15 and pg18):

- **Installed**: `Database.Extensions(ctx, ObjectFilter)`,
  `ExtensionByName(ctx, name)`, `ExtensionRef(name)`. An extension has no
  schema of its own (its name is the database's; `QualifiedName()` is the
  quoted name), but `Schema` is where its objects are, and the filter's
  Schema criterion matches it. `Origin.IsSystem` is the schema-less rule,
  `oid < 16384` — plpgsql alone, which initdb installs; `Origin.Extension`
  is always empty (`ALTER EXTENSION … ADD` takes no extension), so
  `ExtensionMember: true` keeps none (the filter column is `false`).
- **Members**: `Extension.Members(ctx)` → `[]ExtensionMember`, keyed by the
  OID (a Ref → `ErrHandleNotLoaded`), by type then identity.
- **Update targets**: `Extension.UpdateTargets(ctx)` → the versions
  `pg_extension_update_paths` reaches from the installed one (`path IS NOT
  NULL`), in `compareExtensionVersions` order; called through
  `pg_available_extensions` (LATERAL) so a control file gone reads none, not
  the function's 0A000 (pg15, pg18). A Ref → `ErrHandleNotLoaded`. Added for
  pgMS's Extension Properties (P8.5b).
- **Available**: `Database.AvailableExtensions(ctx, ObjectFilter)` (Name
  only) and `AvailableExtensionByName(ctx, name)`, one row per version of
  the two views joined, grouped in Go. They read the server's extension
  directory, so they are the same in every database but for
  `InstalledVersion` / `Installed`, which are the database read's — hence
  a Database method, not a Server one.

| Field | Source |
|---|---|
| `Origin`, `OID`, `Name`, `Owner` | `oid < 16384`; `extname`; `pg_get_userbyid(extowner)` |
| `Schema`, `Version`, `Relocatable` | `extnamespace`, `extversion`, `extrelocatable` |
| `DefaultVersion` | `pg_available_extensions()` joined by name (the function, not its view, which joins `pg_extension` again); empty when the control file is gone |
| `Requires` | `pg_depend` deptype `'n'` from the extension to another, grouped by name |
| `ConfigTables` | `extconfig` × `extcondition` by `ROWS FROM (unnest(…), unnest(…)) WITH ORDINALITY`, in marking order (pg_dump's); a sequence has no condition |
| `Comment` | `pg_description` join |
| `ExtensionMember` | `pg_depend` deptype `'e'` to the extension: `Catalog` (`classid`'s relname), `OID` (`objid`), `Type` and `Identity` from `pg_identify_object` |
| `AvailableExtension` | `pg_available_extensions`: `name`, `default_version`, `installed_version`, `comment` |
| `AvailableExtensionVersion` | `pg_available_extension_versions`: every column but the name |

**Members are named, not read.** An extension can own any kind of object
— casts, operator classes, languages, schemas, foreign data wrappers —
most of which pgmo has no family for yet, so a member is its catalog and
OID (the key a family's read takes) and `pg_identify_object`'s identity:
schema-qualified and quoted whatever the `search_path`, routines and
operators with their argument types, `(source AS target)` for a cast,
`… USING method` for an operator class — what `ALTER EXTENSION … DROP
<type>` takes. Its `schema` and `name` columns are **not** read: they come
back quoted (`"E s"`), so they are no stored names (found on pg15 and
pg18); `pg_identify_object_as_address`'s `object_names` quote a type's
name and nothing else's. **From 17 an extension type's implicit array is a
member too** (`"E s".earth[]`; 15–16 record no array — found on the lab,
pinned by `TestLiveExtensions`).

**Versions are opaque to PostgreSQL** — names related only by the update
scripts there are — and `pg_available_extension_versions()` returns them
in directory order (pg18 gave citext's as 1.8, 1.4, 1.6, 1.7, 1.5). An
`AvailableExtension`'s versions are sorted in Go by
`compareExtensionVersions`, a reading aid: runs of digits compared as
numbers (1.9 before 1.10), other runs as bytes, a number before text at
the same place, a prefix first (1.4 before 1.4-1); total, equal only for
equal strings.

`ConfigTables` cannot be set by a fixture — `pg_extension_config_dump`
runs only inside an extension's script — so `TestLiveExtensions` checks
them against the connected database's `pg_cron` when it has one (the lab's
does: `cron.job`, `cron.jobid_seq`, `cron.job_run_details`,
`cron.runid_seq`). The listing's cost is ~51 on pg15 and pg18 (an
extension list is short; the configuration grouping is the largest part).

Tests: `extension_test.go` (pgmotest: every field of two extensions — one
with every array NULL — with field-count guards; each join's exact
fragment; the filter tail, `ExtensionMember: true` as `AND false`;
misaligned configuration arrays refused; by-name bound as `$1`, not found,
server errors wrapped once; the Ref; members keyed by the OID with a Ref
refused before sending; the available rows grouped, versions sorted, an
extension with no version, the Name criterion alone pushed down;
`compareExtensionVersions` over every pair of an ordered list). Live,
`TestLiveExtensions` on pg15–pg18: plpgsql, cube and earthdistance (which
requires it) in `"E s"`, citext at 1.5 below the default, commented,
holding a table and a function `ALTER EXTENSION … ADD` gave it; the
listing matched to `pg_extension` and each default to
`pg_available_extensions`; filters; members matched to `pg_depend` +
`pg_identify_object`, identical under a `search_path` holding `"E s"`;
the available listing matched to both views; a plain role identical;
another database with plpgsql alone and citext not installed; a dropped
extension with no members; `pg_cron`'s configuration tables. 30
mutations: 29 caught (all offline; grouping by name only after the
fixture gave two neighbours one comment), 1 equivalent (an empty
`Requires` set to nil: `array_agg` never gives one; removed).

### Tablespaces, collations, text search, languages, casts, operators

Landed P4.11 (reads; P4.13.3 writes tablespaces, P4.13.5 the rest: § Object
writes). Six families, nine types,
each as the earlier families: a listing taking an `ObjectFilter` pushed
into its query, an exact by-name read (`ErrNotFound`), a lookup-free
`Ref`, `Origin` on every type, every row the same for every role (none of
these catalogs hides a row, and none but tablespaces and languages has an
ACL). Each listing joins rather than subquerying per row; the costliest,
pg_catalog's ~800 operators, is planned at ~890 on pg15 and pg18, far
below `jit_above_cost`.

- **Tablespaces** (`tablespace.go`): `Server.Tablespaces`,
  `TablespaceByName`, `TablespaceRef`, and `Tablespace.Size(ctx)` on
  demand (`pg_tablespace_size`, keyed on the name, so it works on a Ref).
  A shared catalog, read through the Server's own connection as databases
  and roles are. `IsSystem` is `oid < 16384` (pg_default, pg_global);
  never an extension member, so `ExtensionMember: true` is `AND false`.
  `Size` is answered to a role holding CREATE on the tablespace or
  `pg_read_all_stats`, and to any role for its session's database's
  default tablespace; otherwise 42501.
- **Collations** (`collation.go`): `Database.Collations`,
  `CollationByName(ctx, schema, name)`, `CollationRef`. The catalog may
  hold one name per encoding (`pg_import_system_collations` imports a
  locale's alias for each encoding it supports); the listing returns them
  all, ordered by encoding, and the by-name read the one the database can
  use — its encoding's before any-encoding's (`collencoding -1`), as the
  server resolves a name. Gated: `colliculocale` → `colllocale` (17),
  `collicurules` (16; golden file `testdata/version_gates/collation.sql`).
  `LocaleProviderDefault` (`'d'`) is the `default` collation's alone.
- **Text search** (`text_search.go`): four families sharing
  `listTextSearch`/`textSearchByName` — `TextSearchParsers`,
  `TextSearchTemplates` (neither has an owner: a superuser's C
  functions), `TextSearchDictionaries`, `TextSearchConfigurations`, each
  with `…ByName(ctx, schema, name)` and `…Ref`. A configuration's
  `Mappings` are read in the same statement: `pg_ts_config_map` aggregated
  per configuration by token type then position, the aliases from
  `ts_token_type` called once per *parser* (a derived table, not a lateral
  per configuration), grouped by token type in Go. A dictionary's
  `Options` is `dictinitoption` verbatim.
- **Languages** (`language.go`): `Database.Languages`, `LanguageByName`,
  `LanguageRef`. Schema-less; `IsSystem` is `oid < 16384` — internal, c,
  sql and plpgsql (the last also an extension member). ACL USAGE, default
  `acldefault('l', owner)`.
- **Large objects** (`large_object.go`): `Database.LargeObjectByOID` alone —
  owner, ACL (SELECT, UPDATE; default `acldefault('L', owner)`), comment
  (classoid `pg_largeobject`). No listing (a database may hold millions), no
  data. A parameter's ACL is `Server.ParameterPrivileges` (`setting.go`):
  `pg_parameter_acl` has a row only while something is granted, names in
  lower case.
- **Casts** (`cast.go`): `Database.Casts`, `CastByTypes(ctx, source,
  target OID)`, `CastRef(source, target string)`, `Cast.Signature()` →
  `(source AS target)`; `FunctionArguments` (P5.1, `typeName` over the
  function's `proargtypes`, one grouped read `castFunctionArguments`) and
  `FunctionSignature()` name the conversion function as `CREATE CAST …
  WITH FUNCTION` takes it. A cast has no name, schema or owner: the filter's
  Name and Schema criteria are ignored, System is `oid < 16384`.
  `Source`/`Target` are `typeName` (§ Identity): qualified outside
  pg_catalog whatever the `search_path`. **`CREATE TYPE … AS RANGE` makes
  a cast of its own** — range to multirange, explicit, by the multirange's
  constructor, `pg_depend` deptype `'i'` on both types — so every user
  range brings a user cast (found on the lab, pinned by the sweep).
- **Operators** (`operator.go`): `Database.Operators`,
  `OperatorByName(ctx, schema, name, left, right OID)` (left 0 for a
  prefix operator — the catalog's unique key), `OperatorRef(schema, name,
  left, right string)`. `QualifiedName()` quotes the schema and not the
  name (an operator name is no identifier); `Signature()` is `schema.op
  (left, right)`, `NONE` for a prefix operator's left. A shell operator (a
  COMMUTATOR/NEGATOR named before its definition) has no function and
  result type 0.
- **Conversions** (`conversion.go`): `Database.Conversions`,
  `ConversionByName`, `ConversionRef`. In a schema, with an owner; the function's
  arguments are fixed, so only its name is read.
- **Transforms** (`transform.go`): `Database.Transforms`,
  `TransformByType(ctx, type OID, language)`, `TransformRef(type, language)`,
  `Transform.Signature()` → `FOR type LANGUAGE language`. No name, schema or
  owner, as a cast.
- **Scripting them and publications** (`scripter_publication.go`): a
  publication's tables are written `TABLE ONLY`, as pg_dump does, and only the
  options that are not the server's defaults.
- **Access methods** (`access_method.go`): `Database.AccessMethods`,
  `AccessMethodByName(ctx, name)`, `AccessMethodRef(name)`; no schema, owner or
  ACL. `IsSystem` is by OID.
- **Operator classes and families** (`operator_class.go`):
  `Database.OperatorClasses`, `OperatorFamilies`, `Operator{Class,Family}ByName(ctx,
  schema, name, method)`, `Operator{Class,Family}Ref`; `Signature()` is
  `schema.name USING method`. `pg_amop` and `pg_amproc` rows are a family's; a
  class owns those with a `pg_depend` edge to it, and the rest are the family's
  loose members (`OperatorFamily.Operators`, `Functions`) — a GiST or GIN class's
  operators among them. initdb records no edges, so its classes own the rows on
  their input type both sides (two classes on one type share them). Members are
  one read each over every family listed, sorted by number and type names.

| Type | Catalog | Notes |
|---|---|---|
| `Tablespace` | `pg_tablespace` + `pg_tablespace_location`, `pg_shdescription` | `Location` empty for pg_default/pg_global, `pg_tblspc/<oid>` for an in-place one; `Options` from `spcoptions`; ACL CREATE, default `acldefault('t', owner)` |
| `Collation` | `pg_collation` | `Encoding` empty for any (`-1`); `Collate`/`CType` libc's, `Locale` ICU's and builtin's |
| `TextSearchParser`, `TextSearchTemplate` | `pg_ts_parser`, `pg_ts_template` | functions as `ObjectName`s, zero for an optional one unset |
| `TextSearchDictionary`, `TextSearchConfiguration` | `pg_ts_dict`, `pg_ts_config` + `pg_ts_config_map` | `Template`, `Parser` as `ObjectName`s |
| `Language` | `pg_language` | handler, inline, validator as `ObjectName`s |
| `Cast` | `pg_cast` | `Context` (`e`/`a`/`i`), `Method` (`f`/`i`/`b`) as the catalog's letters |
| `Operator` | `pg_operator` | operand and result types as OIDs and `typeName` text; commutator and negator as `ObjectName`s |
| `AccessMethod` | `pg_am` | `Kind` (`i`/`t`) as the catalog's letters; handler as an `ObjectName` |
| `OperatorClass`, `OperatorFamily` | `pg_opclass`, `pg_opfamily` + `pg_amop`, `pg_amproc` | `Storage` empty where it is the input type; `Classes` what `DROP OPERATOR FAMILY` takes along |

Tests: one offline file per source file (pgmotest: every field of two
rows with field-count guards; each join's fragment; the filter tail; the
by-name binding; not found and server errors wrapped once; the Ref; for
text search one table over the four families and misaligned mapping
arrays refused). Live on pg15–pg18: `TestLiveTablespaces` (an in-place
tablespace via `allow_in_place_tablespaces`, options, comment, a grant and
a table; the listing matched to `pg_tablespace`; a plain role's listing
identical, `pg_global`'s and the new one's size refused it, the grantee's
answered) and, over one fixture database (`live_catalog_objects_test.go`),
`TestLiveCollations`, `TestLiveTextSearch` (every configuration's mappings
matched to `pg_ts_config_map` × `ts_token_type`), `TestLiveLanguages`,
`TestLiveCasts`, `TestLiveOperators` (every operator's `Signature`
matched to `regoperator`) — each listing matched to its catalog, and
identical as a plain role and under a `search_path` holding the fixture's
schema. 32 mutations, all caught offline.

### Foreign data: wrappers, servers, user mappings, foreign tables (`foreign_data.go`, `foreign_table.go`)

Landed P4.12 (reads; the writes are P4.13.5, § Object writes; scripting P5). SQL/MED objects are
a database's, read through its own pool; wrappers, servers and user
mappings have no schema. Four families, each as the earlier ones: a
listing taking an `ObjectFilter` pushed into its query, an exact by-name
read (`ErrNotFound`), a lookup-free `Ref`, `Origin` on every type.

- **Wrappers** (`Database.ForeignDataWrappers`, `ForeignDataWrapperByName`,
  `ForeignDataWrapperRef`): handler and validator as `ObjectName`s (zero
  for none), `Options`, ACL USAGE (`acldefault('F', owner)`), comment.
  `IsSystem` is `oid < 16384` — initdb creates none; postgres_fdw's is an
  extension member. `ForeignDataWrapper.Servers(ctx)` is the server
  select narrowed by the wrapper's name, so it works on a Ref.
- **Servers** (`ForeignServers`, `ForeignServerByName`,
  `ForeignServerRef`): `Wrapper` by name, `Type`/`Version` (free text,
  empty for none), `Options`, ACL USAGE (`acldefault('S', owner)`),
  comment; can be an extension member (`ALTER EXTENSION … ADD SERVER`).
  `ForeignServer.UserMappings(ctx)` keys on the name likewise.
- **User mappings** (`UserMappings`, `UserMappingByName(ctx, server,
  user)`, `UserMappingRef`; `""` is PUBLIC, as `PrivilegeGrant.Grantee`;
  `Signature()` → `FOR role SERVER srv`). No name, owner or comment, never
  system or a member: the filter's Name and Schema are ignored, System and
  ExtensionMember true keep none. **Read from the `pg_user_mappings` view,
  not `pg_user_mapping`**, which only a superuser may read (its options
  hold passwords). The view lists every mapping to every role and shows a
  mapping's options only to the mapped role holding USAGE on the server
  (or membership in its owner), to a member of the owner for PUBLIC's, and
  to a superuser; otherwise NULL — the same NULL as a mapping with none.
  `OptionsHidden` restates the view's condition over what any role can
  read (`pg_roles.rolsuper` for the view's `pg_authid`), so "withheld" and
  "none" are told apart; it is never set where options are shown. The
  view's definition is identical on 15–18; the live test holds the
  restatement to it, role by role.
- **Foreign tables** (`ForeignTables`, `ForeignTableByName(ctx, schema,
  name)`, `ForeignTableRef`): `pg_class` kind `f` joined to
  `pg_foreign_table` and the server — `Server`, `Options`, partition and
  inheritance (`IsPartition`, `PartitionBound`, `Parents` — the table
  read's `tableParents`), a table's ACL and comment; the relation filter
  columns. Parts on demand, keyed by the OID with a table's queries:
  `Columns`, `Constraints` (CHECK; NOT NULL rows from 18; a CHECK may be
  NOT ENFORCED from 18), `Triggers` (`relationTriggers`). `Database.Tables`
  still lists kinds `r` and `p` only.
- **`Column.FDWOptions`** (`attfdwoptions`) is read for every relation's
  columns — nil but on a foreign table's.

Options everywhere are `text[]` `name=value` entries split on the first
`=` (`parseSettings`), as `pg_options_to_table` splits them. A user
mapping's password is shown as stored, cleartext, to whoever the view
shows it to.

| Type | Catalog | Notes |
|---|---|---|
| `ForeignDataWrapper` | `pg_foreign_data_wrapper`, `pg_description` | ACL USAGE, default the owner's alone |
| `ForeignServer` | `pg_foreign_server` + its wrapper, `pg_description` | ACL USAGE, default the owner's alone |
| `UserMapping` | `pg_user_mappings` (view) + `pg_foreign_server` | `OptionsHidden`; user `""` / OID 0 for PUBLIC |
| `ForeignTable` | `pg_class` (`f`) + `pg_foreign_table` + `pg_foreign_server` | parts as a table's; `Column.FDWOptions` |

Each listing is planned under 460 on pg15 and pg18. Tests: offline
`foreign_data_test.go`, `foreign_table_test.go` (every field of two rows
with field-count guards; each fragment; the filter tails; the by-name
bindings; not found and server errors wrapped once; Refs; parts keyed by
name or OID, a Ref's OID-keyed part refused; `conenforced` read from 18);
live `TestLiveForeignData` on pg15–pg18 (wrappers, servers and foreign
tables identical as a plain role; user mappings read as four roles —
superuser, plain, the mapped role, a non-superuser server owner — each
option matched to `pg_user_mappings` as that role, `OptionsHidden` exactly
where it withholds options the catalog holds; case-only names; a
partition, an inheriting foreign table, NOT ENFORCED on 18). 20 mutations,
all caught (one, the version handed to the constraint read, after a test
was added for it).

### Routines: functions, procedures, aggregates (`routine.go`)

Landed P4.6 (reads; the writes are P4.13.3). Three types, as CREATE
FUNCTION, CREATE PROCEDURE and CREATE AGGREGATE are three statements with
different clauses and pgMS shows three folders: `Database.Functions` /
`FunctionByName` / `FunctionRef` (`prokind` `f` and `w`),
`Database.Procedures` / `ProcedureByName` / `ProcedureRef` (`p`) and
`Database.Aggregates` / `AggregateByName` / `AggregateRef` (`a`, with its
`pg_aggregate` row), each embedding `Origin` and `RoutineIdentity` (§
Identity) and with `Database()`. `Database.RoutineByName` reads the
identity of any kind. Through **`s.onDatabase`**, one statement each; the
ACL an `aclLateral` over `acldefault('f', …)` (EXECUTE to PUBLIC and the
owner when never set).

By-name reads take `args []OID` and pick an overload by `pickOverload`, as
`routineByName`: nil → the name must be unique in the family (`ErrNotFound`
/ `ErrAmbiguous` naming each `Signature`), non-nil (empty for none) → the
exact input types. A routine of another family of the name is
`ErrNotFound`; an empty schema `ErrSchemaRequired`. A Ref takes the argument
type *names* as DDL writes them (`FunctionRef(schema, name,
[]string{"integer"})`) — it is for writes, and `Signature` writes them as
given.

| Field | Function | Procedure | Aggregate | Source |
|---|---|---|---|---|
| `Origin`, `RoutineIdentity`, `Owner` | ✓ | ✓ | ✓ | `ArgumentTypeNames` are the input `Arguments`' `Type`s, checked against `proargtypes` |
| `Language` | ✓ | ✓ | | `pg_language.lanname` |
| `Arguments []RoutineArgument` | ✓ | ✓ | ✓ | every argument: `Mode` (`proargmodes`, NULL → IN; `IsInput()`), `Name`, `TypeOID`, `Type` (`typeName`), `Default` (`pg_get_function_arg_default`) |
| `ReturnType`, `Result` | ✓ | | ✓ | `typeName(prorettype)`; `pg_get_function_result` (display) |
| `ReturnsSet` | ✓ | | | `proretset` (SETOF, TABLE) |
| `Volatility`, `Strict`, `Leakproof`, `Cost`, `Rows`, `SupportFunction` | ✓ | | | `provolatile`, `proisstrict`, `proleakproof`, `procost`, `prorows`, `prosupport` |
| `Parallel` | ✓ | | ✓ | `proparallel` (`ParallelSafety`) |
| `SecurityDefiner`, `Settings` | ✓ | ✓ | | `prosecdef`; `proconfig` as `ParameterSetting`s (`search_path=app, pg_temp`) |
| `ObjectFile`, `SQLStandardBody` | ✓ | ✓ | | `probin` (a C routine's library); `prosqlbody IS NOT NULL` (BEGIN ATOMIC / RETURN) |
| `AggregateKind`, `DirectArguments` | | | ✓ | `aggkind` (normal, ordered-set, hypothetical-set), `aggnumdirectargs` |
| transition / final / combine / serial / deserial / moving functions, state types and spaces, final extra / modify, initial conditions | | | ✓ | `pg_aggregate`; functions as `ObjectName`, zero for none; `InitialCondition` + `HasInitialCondition` (an empty one is not none) |
| `SortOperator` | | | ✓ | `OPERATOR(schema.op)`, the form `SORTOP` takes whatever the path |
| `Privileges`, `PrivilegesDefault`, `Comment` | ✓ | ✓ | ✓ | `proacl`; `pg_description` |

**Bodies are on demand**: `Function.Body` / `Procedure.Body` → a
`RoutineBody{Source, Definition}` (`prosrc`; `pg_get_functiondef`, whose C
form ends `AS 'obj', 'sym'`), keyed by OID and the family's kinds, a Ref
`ErrHandleNotLoaded`, a dropped routine `ErrNotFound`. A listing of pg15's
own 3,106 functions carries 577 KB of definitions; a database of PL/pgSQL
many times that. An aggregate has no body (`pg_get_functiondef` refuses
one); the P5 scripter writes `CREATE AGGREGATE` from the fields.

**No subquery per row.** The first form — a `LATERAL` per routine for its
arguments, a scalar subquery per type name, `obj_description`, the
extension subquery of `originColumns` — listed pg_catalog's functions in
5 s on pg15 and pg18: the planner estimates ten rows per `unnest` and an
index scan per subquery, the total (1.3 M) crosses `jit_above_cost`
(100 000), and 4 s of it was JIT compilation (1 s with `jit = off`). So:
types are joined (`typeJoins`), the arguments are one grouped read of every
routine of the family's kinds joined by OID (`routineArguments`; a by-name
read narrows it to the name, `$2`), the comment joins `pg_description`, the
extension joins through `originJoin`/`originJoinColumns` (the same
membership condition as `originColumns`), the aggregate's functions,
types and sort operator are joined (`procedureJoin`). Estimated 7.8 k, the
full listing runs in 0.2–0.35 s, a by-name read in ~20 ms (an aggregate's
~60 ms, most of it planning its thirty-odd joins). A family whose listing
can be as long should do the same.

**Rendered text follows the session's `search_path`**, as every expression
(§ Tables): `Result`, `IdentityArguments`, a `Default` (`'{a}'::mood[]`
for `app.mood[]` with `app` on the path) and `Body`'s definition. The
structured names — `Arguments[].Type`, `ReturnType`, `ArgumentTypeNames`,
the aggregate's functions, types and operator — are qualified whatever it
is; pinned by the live test.

Tests: `routine_test.go` (pgmotest: every field of the three types from its
own column with field-count guards; the identity's names derived from the
inputs; names bound as `$1`/`$2`, the argument read narrowed to `$2`,
routed to the database; each family's join fragments; the three filters'
exact tail, the argument read's kinds; overloads ambiguous, picked and
missed; `ErrSchemaRequired`, not found, server errors wrapped once;
malformed ACL and argument arrays, inputs that are not `proargtypes`; Refs
and `Body` refused before sending; `Body` keyed by OID and kinds, dropped
`ErrNotFound`; `RoutineByName` on the database's pool; every code's
`String`). Live, `TestLiveRoutines` on pg15–pg18: overloads with
`DEFAULT`, `VARIADIC`, `OUT`, `RETURNS TABLE`, an odd-named composite and
an enum array; STABLE STRICT LEAKPROOF; IMMUTABLE SECURITY DEFINER PARALLEL
SAFE COST ROWS with `SET search_path`; a SQL-standard body; `SUPPORT`; a
grant `WITH GRANT OPTION` and a revoke from PUBLIC; a case-only name;
citext's C function and pg_catalog's `row_number` (window); a PL/pgSQL and
a BEGIN ATOMIC procedure; `ag(*)`, a moving aggregate with every function,
a `SORTOP` one, an ordered-set one and pg_catalog's hypothetical `rank`;
each by-name read refusing the other families; structured vs rendered names
under a path finding the types; a `Signature` replayed in `COMMENT ON`;
**every routine of the database** (pg_catalog's included) listed with the
identity `routineIdentityColumns` reads for it; and the listings with their
bodies read again as a plain role, identical.

### Dependencies and search (`dependency.go`, `object_address.go`, `search.go`)

Landed P4.14: gosmo's `Dependencies`/`Dependents`/`Search`/
`SearchDefinitions`, plus the objects-owned writes the role open thread
waited on.

**Addresses.** An object is named as `pg_depend` names it:
`ObjectAddress{Catalog, OID}` (`pg_class`, `pg_proc`, `pg_authid`…).
Every family handle has `Address()` (`object_address.go`, as every handle
has `Securable()`), and so do `Dependency`, `ExtensionMember` and
`SearchResult`, so the graph is walked from any of them. A Ref's OID is
zero: the reads refuse it with `ErrHandleNotLoaded`. `IsShared()` is the
catalogs of roles, databases, tablespaces and `pg_parameter_acl`.

**Reads.**

| Call | Reads | Object |
|---|---|---|
| `Database.Dependencies(ctx, addr)` | `pg_depend` + this database's `pg_shdepend` rows leaving it | in the database; a shared one is `ErrInvalidRequest` |
| `Database.Dependents(ctx, addr)` | `pg_depend` + this database's `pg_shdepend` rows entering it | in the database, or a role/tablespace (its objects here) |
| `Server.Dependencies` / `Server.Dependents` | `pg_shdepend` with `dbid = 0` | shared only; anything else `ErrInvalidRequest` |
| `Server.DependentDatabases(ctx, addr)` | `pg_shdepend` grouped by `dbid` | shared only: the databases whose `Dependents` find more |
| `Database.RolePrivileges(ctx, role)` / `Server.RolePrivileges` | every ACL of the database (relations, columns, schemas, routines, types, languages, large objects, FDWs, servers) / of the shared catalogs (databases, tablespaces, `pg_parameter_acl`), `aclexplode`d | the privileges granted to the role or by it; an owner's self-entry (grantor = grantee) is ownership and left out. The role is `$1`; one statement, `pg_identify_object` naming each object. `DependentDatabases` says which databases to ask (an ACL naming a role is a `pg_shdepend` `a` edge). Checked on pg15/pg18, cost ~540 |
| `Database.EffectivePrivileges(ctx, role)` / `Server.EffectivePrivileges` | `has_database_privilege`/`has_schema_privilege` on the connection's database and its non-system schemas / `has_database_privilege`, `has_tablespace_privilege`, `has_parameter_privilege` (the `pg_parameter_acl` rows) and `pg_has_role` (USAGE, MEMBER) cluster-wide | what the role holds once memberships, PUBLIC, ownership and superuser are resolved — the server's own answer, no impersonation, any role may ask. The role is `$1`, looked up in each source (no CTE); only true rows. Checked on pg15/pg18, NOINHERIT member included |

One statement each, through `s.onDatabase` (the database's pool) or
`s.on` (the Server's). The address is bound (`$1` catalog name, resolved in
`pg_catalog` by `pg_class`; `$2` OID). The statement returns one row even
for no edge — `pg_identify_object`'s identity of the object, LEFT JOINed to
the edges — so "no such object" (`ErrNotFound`: a NULL identity, or no row
for a catalog that is no `pg_catalog` table) and "no edges" (nil) are one
round trip.

**Folding.** `pg_depend` records an edge on the piece holding it, not on
the object a person names: a view's references are its `_RETURN` rule's,
a foreign key its constraint's, a default a `pg_attrdef` row's; a table's
row and array types, its TOAST table and a constraint's index are objects
of their own. The query folds both ends: `parts` (recursive, down from the
object) is it and everything folded into it, `up` (recursive, from each far
end) climbs to the object that end is folded into. An edge folds when it is
**internal** (`'i'`) from anything but a sequence, or **automatic** (`'a'`)
from a default, constraint, rule, trigger, policy or index — never from an
object to itself: **a partition key column has an internal edge to its own
table** (found on pg15 and pg18), which otherwise made a partitioned table a
part of itself. A sequence is never folded (identity or OWNED BY): it is an
object of its own. The piece each end is recorded on comes back
(`Part`/`PartType`, `OwnPart`/`OwnPartType`), so folding loses nothing: a
view depends on `s.t` *via* `s.t.id` *from* its rule; a table depends on a
function *from* `trigger tr on s.t`. One `Dependency` per edge
(`DISTINCT`), ordered by type, identity, parts and kind under
`COLLATE "C"` — the text is `pg_identify_object`'s, which sorts under the
database's collation otherwise. Kinds are named constants per catalog
(`DependencyNormal`… for `pg_depend`, `DependencyOwner`… for
`pg_shdepend`, whose letters overlap); an unknown letter reads
`pg_depend deptype "q"`, never as another kind.

**Names to open by.** A `Dependency` carries the other object's `Schema` and
`Name` as stored, and a routine's `ArgumentTypes`/`ArgumentTypeNames` as
`RoutineIdentity` has them, so a by-name read or a Ref takes them with no
parsing of `Identity`. They are `pg_identify_object_as_address`'s
`object_names`, read by each catalog's shape (`dependencyName`), with two
exceptions checked on pg15 and pg18: it gives a type as one quoted text
(`{"\"W.x\".\"my type\""}`), so a type's come from `pg_type`; and its
`object_args` qualify `pg_catalog` (`pg_catalog.text[]`, where
`ArgumentTypeNames` has `text[]`), so the argument types are `typeName`'s,
grouped over the routines reached. What no single name picks out (a cast, a
user mapping, a publication's entry) has neither.

What the catalogs do not hold is not reported (documented on the type):
initdb's objects are pinned from 15 and have no rows (`pg_catalog`'s
dependents are none); a role owned by the bootstrap superuser has no owner
edge; a relation stored in a tablespace has none (only a partitioned
table's `'t'`); a PL/pgSQL body is not parsed. A `pg_statistic_ext` row is
not folded (it has a schema and name of its own).

Cost: plans ~1500–1900 on information_schema's dependents (15–35 ms), far below
`jit_above_cost`.

**Search.** `Database.Search(ctx, ObjectFilter)` is the filter applied to
one union of the schema-scoped families with a database listing — tables
(partitioned too), views, materialized views, sequences, foreign tables,
functions, procedures, aggregates, types and domains (`Database.Types`'
rule: no implicit arrays or relation row types), triggers (by their table's
schema; `Table` set) — pushed down by `clause` over the union's columns,
names folded and matched exactly as every listing's; gosmo's pattern search
is `Name: {TextContains, pattern}`. `SearchDefinitions(ctx, text, f)`
matches `text` **as written, case-sensitively** (`strpos`; SQL `lower()`
is refused by `TestNoCaseFoldingOfNames`) in a view's `pg_get_viewdef`, a
routine's `pg_get_function_sqlbody` (a SQL-standard body) or `prosrc` (any
language but C and internal, whose `prosrc` is a symbol). Extension
membership by a join (a trigger's is its table's), identity by
`pg_identify_object` after the filter; order by type, schema, name, table,
identity, `COLLATE "C"`. Plans ~790 over a whole database.

**Writes** (`role_write.go`): `Database.ReassignOwned(ctx, roles,
newOwner)` — REASSIGN OWNED BY … TO …, which also reassigns the databases
and tablespaces they own — and `Database.DropOwned(ctx, roles,
DropOptions{Cascade})` — DROP OWNED BY …, which revokes their privileges
on the shared objects too and drops a policy naming no other role — both
through `Database.exec` (`execIn`). An empty list, name or new owner is
`ErrInvalidRequest`; unknown role (42704), not a member (42501),
dependents without CASCADE (2BP01) are the server's.

Tests: offline `dependency_test.go` (every field and kind, NULL identity /
no row / no edge, refusals sending nothing, Address of every handle),
`dependency_internal_test.go` (the fold spliced into all three places of
both queries), `search_test.go`, `TestScriptOwnedWrites`. Live
`TestLiveDependencies`: a fixture with every kind of edge, each user
object's `Dependencies`/`Dependents` checked edge for edge against
`pg_depend`/`pg_shdepend` **folded independently in Go** (106 objects,
~2300 edges), the parts and identities pinned, dependents reopened by their names alone
(`dependentsOpen`), shared reads, both searches,
REASSIGN/DROP OWNED read back; green on pg15–pg18. Sweep:
`sweepDependencies`. 30 mutations: 29 caught, 1 equivalent (a "root is not
the object" guard `parts` already ensures; removed).

### Completion snapshot and used names (`catalog.go`, `catalog_names.go`, `used_names.go`)

`Database.Catalog` reads a database's schemas, relations, columns, sequences
(`Sequences`, apart from `Relations`: a FROM can name one), routines and types in bulk, for a caller's completion (a routine with its arguments: name,
type, mode and whether it has a default; a relation's column with its
`Identity` and `Generated` kinds), and its foreign keys: their columns
paired in key order, partitions' copies (`conparentid`) left out because the
parent's key and `CatalogRelation.PartitionOf` say the same, `Period` from
`conperiod` (18+; golden `catalog_foreign_keys.sql`). The keys are read last and
their failure is `Catalog.ForeignKeysErr`, not the snapshot's.
`Database.TableConstraints` is a read of its own (gosmo `d42bbb0`): every
constraint of the user schemas' tables as `CatalogConstraint` — table, name,
`ConstraintKind`, and what decides which statement may name it, `Inherited`
(`coninhcount`; no `DROP CONSTRAINT`) and `Deferrable` (no `ON CONFLICT`).
`Database.IndexNames` and `TriggerNames` (`catalog_names.go`, gosmo `52b6e50`)
are the same for what only DDL names: an index with its access method and what
makes the server refuse to drop it (`Constraint`, `Attached`) or take it in
`CLUSTER`, `REPLICA IDENTITY` and `ADD … USING INDEX` (`Clusterable`,
`Identity`, `Constrainable`), a trigger with
`Cloned` (`tgparentid`). `Catalog.IdentitySequences` are the sequences it
refuses to drop (`pg_depend` deptype `i`).
`Database.UsedNames` reads only the
names taken in the user schemas, in the two namespaces a `CREATE` is refused
for reusing (`pg_class`, `pg_type`), for a create dialog's check.

### Scripter (`scripter*.go`)

Landed P5.1. **`NewScripter(db, ScriptOptions)`** writes the DDL of one
object of a database per call, **`NewServerScripter(s, opts)`** of a role
or a tablespace; each `Script…` method returns the script as text and runs
nothing. gosmo's shape: a verb, options, one method per family named by the
object's identity — schema and name, a routine's argument type OIDs
(`ScriptFunction(ctx, schema, name, args)`), a cast's two type OIDs, an
operator's operand types, a table's part by table and name.

| Method | Writes |
|---|---|
| `ScriptSchema` | `CREATE SCHEMA`; default privileges `IN SCHEMA` |
| `ScriptTable` | `CREATE TABLE` (columns through `ColumnSpec.definition`, validated non-FK constraints inline, a key's index parameters and tablespace added (`withIndexParameters`), `INHERITS` / `PARTITION OF … FOR VALUES`, `PARTITION BY`, `WITH`, `TABLESPACE`); then FKs and `NOT VALID` constraints as `ALTER TABLE [ONLY] … ADD CONSTRAINT`, `SET STATISTICS`, indexes, `CLUSTER ON`, statistics objects, RLS and policies, triggers and their state, rules and their state, column ACLs; under DROP and CREATE, `ALTER PUBLICATION … ADD TABLE ONLY` for each publication naming the table |
| `ScriptView`, `ScriptMaterializedView`, `ScriptForeignTable` | `CREATE [OR REPLACE] VIEW … AS` `pg_get_viewdef`; column defaults; a view's triggers and rules, `OR REPLACE` too under `ScriptAlter`; `WITH [NO] DATA` by `Populated`, a materialized view's indexes and statistics objects; FDW `OPTIONS` per column and table |
| `ScriptViewDefinition`, `ScriptMaterializedViewDefinition` | the `CREATE` statement of `ScriptView`/`ScriptMaterializedView` alone (then owner, comment, privileges as the options ask), without the parts that follow it — a view's definition to read, as `pg_get_functiondef` is a routine's (pgMS's Object Explorer Details) |
| `ScriptIndex`, `ScriptConstraint`, `ScriptTrigger`, `ScriptPolicy`, `ScriptRule` | one part of a table (`ErrInvalidRequest` for a constraint's or an attached index, an inherited constraint, a partition's copy of a trigger); a primary key, unique or exclusion constraint with what its definition does not say of its index (`indexMarks`, `indexStatistics`, the comment); a CHECK, NOT NULL or foreign key with the comments its copies on partitions and inheritance children have (`Table.constraintCopyComments`), and under DROP and CREATE a partitioned table's foreign key with the partitions' own like it made unlike meanwhile (`Table.partitionForeignKeys`), and its primary key, unique or exclusion constraint, where a partition has a key of its own on the same columns, added to each table alone and attached (`addKeyApart`); under DROP and CREATE a partitioned table's index, where a partition has one of its own like it or a copy `CREATE INDEX` would not make as it is, likewise (`createIndexApart`), and else with what the copies have of their own (`copyIndexStatements`); a partitioned table's trigger with the states and comments its partitions' copies have of their own (`Trigger.copyStates`), a parent's before its partitions'; a rule on a table or view (`scripter_rule.go`): `pg_get_ruledef` without its `;`, `OR REPLACE` under `ScriptAlter`, `ENABLE`/`DISABLE RULE` |
| `ScriptStatisticsObject` | `pg_get_statisticsobjdef`, its name rewritten as the options write it (`IF NOT EXISTS` spliced after the keyword), `ALTER STATISTICS … SET STATISTICS` for a target ≥ 0, owner, comment; an extension's member left out of its table's script |
| `ScriptFunction`, `ScriptProcedure`, `ScriptAggregate` | `pg_get_functiondef` (its `OR REPLACE` kept only under `ScriptAlter`); `CREATE AGGREGATE` from `pg_aggregate`, each option only when not the default; a range or multirange type's constructor is a note |
| `ScriptSequence`, `ScriptType`, `ScriptDomain` | every option stated; `OWNED BY` as `ALTER SEQUENCE`; enum, composite, range, base and shell types; domain constraints `pg_get_constraintdef`, `NOT VALID` ones after |
| `ScriptExtension`, `ScriptEventTrigger`, `ScriptCollation`, `ScriptTextSearch{Parser,Template,Dictionary,Configuration}`, `ScriptLanguage`, `ScriptCast`, `ScriptOperator`, `ScriptAccessMethod`, `ScriptOperatorClass`, `ScriptOperatorFamily` (`scripter_operator_class.go`), `ScriptForeignDataWrapper`, `ScriptForeignServer`, `ScriptUserMapping` | built from the P4.9–P4.12 fields |
| `ScriptDatabase` | `CREATE DATABASE … TEMPLATE = template0` through `createDatabaseStatement`; `ALTER DATABASE … SET` |
| `ScriptSelect`, `ScriptInsert`, `ScriptUpdate`, `ScriptDelete`, `ScriptFunctionCall`, `ScriptExecute` (`scripter_dml.go`) | gosmo's DML templates, `<name, type,>` placeholders that do not parse (42601): every column for SELECT (a table, view, materialized view, foreign table); INSERT/UPDATE leave out generated columns and `GENERATED ALWAYS` identities, a materialized view refused; a function's `SELECT f(…)`, `SELECT * FROM f(…)` for rows or OUT arguments (a column definition list placeholder for a bare `record`, `OVER` for a window function, a trigger function refused); a procedure's `CALL` with `NULL` for each OUT argument. No verb; `SchemaQualify` names the object (pgMS's Script As, P10.1) |
| `ServerScripter.ScriptRole`, `ScriptTablespace` | every attribute stated; settings, memberships both ways (`grantMembershipStatement`, options by release); in-place tablespace as `LOCATION ''` |

- **Verbs** (`ScriptVerb`): CREATE (the object and what restates the
  rest: owner, comments, ACL, a table's parts); DROP alone; DROP AND CREATE
  — an error writing the CREATE discards the DROP; ALTER = `CREATE OR
  REPLACE` for views, functions, procedures, aggregates, triggers (not a
  constraint trigger), rules and languages, CREATE for every other kind.
- **Server-rendered text first** (P5.2): `pg_get_viewdef`,
  `pg_get_functiondef`, `pg_get_indexdef`, `pg_get_constraintdef`,
  `pg_get_triggerdef`, `pg_get_ruledef`, `pg_get_statisticsobjdef`,
  `pg_get_partkeydef` and `pg_get_expr` wherever PostgreSQL has one;
  built only where it has none — a table's columns and shell, a type, a
  domain's shell, a sequence, a policy, a role, a grant, the catalog
  families of P4.11–P4.12.
- **Columns** (`scripter_column.go`): a column a parent has too is created
  with the parent's default, generation expression, NOT NULL, storage and
  compression, so each is written where it differs from `Column.Inherited`'s,
  not from the type's: a partition's default, generation expression (16+; 15
  refuses one) and NOT NULL inside `PARTITION OF p (col DEFAULT x)`,
  an inheritance child's as `ALTER COLUMN`, a default only the parent has as
  `DROP DEFAULT`. Identity options are written when not the type's defaults,
  `SEQUENCE NAME` when not the server's `t_c_seq` (`defaultIdentityName`; when
  unsure, written), the sequence's comment and privileges after the table's
  (`identityStatements`; its owner is always the table's);
  a NOT NULL constraint's name (tables 18+, domains 17+) when not the
  server's `t_c_not_null`; one `NOT VALID` as `ADD CONSTRAINT`, an item of
  its own in a database script. One a partition only inherits, under
  another name than its parent's, has the partition made apart (`madeApart`):
  written in `PARTITION OF` it would be the partition's own too. So has one
  under a name the server may give the copy of the parent's key
  (`notNullTakesKeyName`), which `PARTITION OF` makes first.
- **`ScriptOptions`**: `SchemaQualify`, `IncludeOwner`, `IncludeComments`,
  `IncludePrivileges`, `IfExists` (DROP), `IfNotExists` (only where
  PostgreSQL's CREATE has it; no DO-block guard), `Cascade` (not on a
  database, role, tablespace or user mapping). `DefaultScriptOptions` is
  CREATE, qualified, with owner, comments and privileges.
- **Fixed rendering** (`renderIn`): every method reads its object in a
  transaction of its own on the object's database, after `renderSettings`
  pins `search_path` (bound as `$1`), `standard_conforming_strings`,
  `DateStyle`, `IntervalStyle`, `extra_float_digits` and
  `quote_all_identifiers` with `set_config(…, true)`, and rolls it back — so
  `pg_get_*` text is the same in any session, as `pg_dump` does. `search_path` is `pg_catalog, pg_temp` when qualifying,
  the object's schema first otherwise (names in it then rendered bare, as
  the object's own). The context carries the transaction as a `serverTx`
  whose `database` is the scripted one: `onDatabase` routes that database's
  reads to it, `on` leaves the Server's own database's (roles) on `s.q`.
  Inside the caller's `InTransaction` on the same database it is a
  savepoint (`SET LOCAL` undone by the rollback to it), seeing the
  transaction's uncommitted DDL; another database there is `ErrUnsupported`.
  `ScriptDatabase` reads on the Server's own database, so a database
  refusing connections is scripted too.
- **ACLs** (`scripter_acl.go`): restated from the kind's `acldefault`, as
  `pg_dump`: REVOKE ALL from PUBLIC or the owner when a default privilege
  is gone, then GRANTs of the rest, `WITH GRANT OPTION` apart; nothing for
  an ACL never set. Column ACLs are GRANTs. Grantors are not restated.
  Under DROP and CREATE, where the connected role's default privileges give the
  new object others (`Scripter.remaking`), the statements turn those into the
  object's ACL instead.
- **Not DDL, never written**: an extension member (a `-- … is a member of
  extension …` note whatever the verb), an identity sequence and a
  multirange (a note naming their owner), a role's password (a note), a
  user mapping's `password` option (`PasswordPlaceholder`, unquoted).
  A pseudo-type, a built-in language, the default collation and a
  data-directory tablespace are `ErrInvalidRequest`.
- **Script text** (`scriptText`): statements terminated as
  `ScriptCollector.String` does (`terminated`), notes as `--` lines through
  `CommentSafe`, a blank line between items.
- **Comment safety**: every name or server text written into a comment goes
  through `pgsql.CommentSafe` at the one place that writes it — `notef`
  (extension member, identity sequence, multirange …), `warningf`
  (`DatabaseObjectScript.Warnings`, comment-safe in the field itself),
  `DatabaseObjectScript.String` (again, for a caller-built warning), the
  `-- not scripted:` note and `ScriptCollector.String`'s `-- database` line.
  pgmo writes no `/* */` comment; one would use `BlockCommentSafe`.
  `comment_safe_test.go` drives every site with hostile names (`*/`, `/*`,
  LF, CR LF, bare CR) and lexes the result with `pgsql.Spans`: nothing may
  run as code, and nothing may stay open after the script.

Tests: `scripter_internal_test.go` (every builder: verbs, clauses, ACL
diffs by release, `topLevelKeyword`, indexes, types, aggregates, routine
headers, policies, triggers, rules, statistics objects, FDW options, the
password placeholder, collations, casts, memberships); `scripter_test.go` over `pgmotest` (the
render transaction's statements and `$1`, rollback on a failed read, the
savepoint inside `InTransaction`, another database refused).
`TestLiveScripter` scripts one object of 46 kinds and shapes in a
throwaway database, replays the scripts into it emptied, and requires
every script to come back byte-identical; then DROP AND CREATE with
CASCADE run in place, scripted again identical; then the DROPs in
reverse leave nothing. `TestLiveScripterServerObjects` round-trips a role,
an in-place tablespace and a database; `TestLiveScripterInTransaction`
scripts an uncommitted table and checks the caller's `search_path` after;
`TestLiveScripterRulesAndStatistics` (P5.2) scripts rules on a table and a
view and statistics objects on a table (one in another schema, one over
an expression) and a materialized view alone, runs DROP AND CREATE in
place and scripts them back identical, replaces a rule under
`ScriptAlter`, and runs a bare `IF NOT EXISTS` statistics script over the
object. The 46-object round-trip carries them inside their relations'
scripts.
Green on pg15–pg18. An ad-hoc `pg_dump --schema-only` of the fixture
before and after the replay differed only in the lab's own `attoptions`
(pg15, pg18) — P5.4 makes that the standing oracle.

#### Whole database (`scripter_database_objects.go`, `scripter_database_order.go`)

Landed P5.3, gosmo's shape: **`Scripter.ScriptDatabaseObjectList(ctx,
ObjectScriptOptions{Kinds, Select, Progress})`** returns a `DatabaseObjectScript` —
`Preamble`, `Objects []ScriptedObject{Kind, Schema, Name, Table, Label,
SQL, Note}`, `Warnings` — and `ScriptDatabaseObjects` its `String()`. CREATE
only (`ErrInvalidRequest` for another verb, nothing sent).

- **Selection** (`ObjectScriptOptions.Select`, `ListDatabaseObjects`): asked
  once per object that is not part of another. `dbItem.of` names the object a
  part or restatement follows (a relation's parts, a shell type, a dummy view,
  OWNED BY, a detached default or constraint). Unselected items stay in the
  order; a selected one needing one (`pg_depend`) is a warning, and is still
  scripted. `ListDatabaseObjects` is `collect` without the script.
- **One snapshot** (`renderSnapshot`): the whole read is one transaction,
  `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY` first, then
  `renderSettings`; every per-object `Script…` call and part read inside it
  is a savepoint under that object's path. Inside the caller's
  `InTransaction` the outer one is a savepoint too (no `SET TRANSACTION`).
- **Items.** The family listings (`System` false, `ExtensionMember` false,
  OID ≥ `FirstNormalObjectID`) give one item each; a table's, view's and
  foreign table's parts are read once and split: the table's own item is
  `tableScript` over its parts without the foreign keys, NOT VALID
  constraints, indexes, statistics objects, rules, triggers and policies,
  each of which is an item of its own (`addTable`, `addView`); a sequence's
  `OWNED BY` is an item after it (`sequenceScript(q, false)` +
  `sequenceOwnedBy`); a base type has a `CREATE TYPE name` shell item.
  Default privileges, the schemas' too (with `IncludePrivileges`), and event
  triggers come last, after every loop is broken (`orderGraph.waiting`): set
  earlier they would add to the ACLs of the objects the script creates after
  them. An invalid index a failed `CREATE INDEX
  CONCURRENTLY` left is a note, and so is every object of a kind pgmo does not
  script (`unscriptedObjects`, `ScriptedUnsupported`). `public` (OID 2200) only when changed
  (`publicUnchanged`), always with `IF NOT EXISTS`.
- **What initdb or an extension made** (`scripter_init_privs.go`): no DDL of it
  is written, but a GRANT or REVOKE run on it since is, as pg_dump does: the
  difference between its ACL and its starting one (`pg_init_privs`, else
  `acldefault`; `startingACLs`). A member's follows its CREATE EXTENSION, in
  `ScriptExtension` too; the rest is the `ScriptedSystemPrivileges` item.
  `information_schema` is left out: initdb records no starting ACL of it.
  `public` starts with USAGE for PUBLIC, so `scriptSchema` revokes it where
  PUBLIC does not hold it.
- **What DROP takes along without refusing** (`scripter_restore.go`,
  `scriptRestoring`) ends a DROP and CREATE script: the loose places of a
  function or operator in operator families, and `DEPENDS ON EXTENSION` on the
  object, its indexes and its triggers. `CREATE OR REPLACE` of a function,
  procedure or trigger loses the latter too, so their ALTER restates it.
- **DEPENDS ON EXTENSION** (`extensionDependencies`, deptype `x`) follows the
  item creating its object (`dbItem.after`); a constraint's index and a
  partition's copy of a trigger get an item (`dependOnExtensions`).
- **A partition's index made with its parent's** (`scripter_attached_index.go`)
  has no CREATE. What it has of its own — name, tablespace, storage parameters,
  statistics targets, comments, replica identity, CLUSTER ON — is an item
  (`indexStates`) after what makes the topmost index, and before the partition's
  own indexes, whose names it may have until then; nothing for one as the
  server makes it, its default name (`defaultIndexName`) included, unless
  another of the partition's may take that first (`hasDefaultName`). The item
  opens with a DO block (`renameAttached`) that finds the index by the topmost
  one's name (`Index.Root`) and gives it its own, swapping with an index the
  server gave that name; plain statements follow. `ScriptTable` writes the same.
  A partition's own key with a name the server may give such an index, which
  PARTITION OF makes first, is added after the CREATE (`tableParts.late`), in the
  table's item, once a DO block has freed its name (`freeKeyName`). One like
  an attached index comes last (`tableParts.last`) where nothing makes that
  index before it: ATTACH PARTITION of a partition made apart (`standalone`), or
  CREATE INDEX on the parent, takes the first key that fits for its own.
  `ScriptTable` of a partition finds all of the parent's indexes there: where a
  key of its own, attached to a plain one, is like another attached index, a DO
  block makes every attached index, by the OID of the parent's, before ATTACH
  PARTITION (`makeFirst`), and none is made anew after it. An exclusion
  constraint's is among them only where the server attaches one
  (`attachesExclusions`).
  `attachedChanges` reads the settings of the indexes above, to write only what
  differs. The server refuses storage parameters on a partitioned index once
  made, so a partitioned partition with its own gets a DO block first
  (`remakeAttached`, `dbScript.remakes`): DETACH, its indexes made anew, ATTACH,
  before the items of the partitions below (`linkAttached`). An exclusion
  constraint is only dropped there where the server attaches none
  (`attachesExclusions`) and makes its own. A key of its own
  like one of those (`tableParts.remade`) would be attached in its place: it is
  added after them, by an item of its own, which a plain index above that the key
  is attached to follows.
- **A relation named as the server names a partition's index**
  (`scripter_copy_name.go`, `linkCopyNames`), another table's index or key, an
  identity sequence, a table or a view, a materialized view's index with the
  view, follows the items renaming that partition's indexes. Such an edge is of
  the order alone (`orderGraph.follow`): the relation is scripted though the
  partition is not.
  A partition's index that has the server's name, and nothing else of its own,
  has no item, unless one that is renamed may be given that name first: then an
  item gives it back (`addDefaultNames`).
- **A partition's own index like its copy of one above**
  (`scripter_partition_index.go`, `linkPartitionIndexes`) follows what makes the
  copy and gives it its name: CREATE INDEX on the partitioned table would take
  it for the copy. A key's is in CREATE TABLE, so the whole partition follows
  the index above and what makes that one anew (`remakes`); not where a partition
  below has a key attached to that index, which has to come first
  (`earlyTables`). A key attached to one index above and like the copy of
  another comes after what makes the other, unless any other order is against it
  (`linkAttachedKeys`).
  Where the server could still take one key for another — two such keys alike, or
  one beside a copy like it in a partition made apart and attached — they and the
  table's other keys like them have items of their own (`setKeysApart`), each
  before the index above it is attached to; keys and indexes attached to nothing
  follow those. `ScriptTable` has no such items.
- **The comment of a constraint taken from a parent**
  (`scripter_inherited_constraint.go`), a CHECK, a NOT NULL (18) or a
  partition's copy of a foreign key, is an item after every table above and the
  item adding the constraint to one (`linkInheritedComments`); detached parts of
  those tables too (`dbItem.awaits`). `ScriptTable` and `ScriptForeignTable`
  write it with the other comments. A foreign key's copy under another name than
  the keys' above it loses its comment, as it does its name
  (`dropRenamedKeyComments`).
- **Operator families and classes** (`collectOperatorClasses`): the family's
  item adds its loose members, the class's names the family, as pg_dump. The
  members are parts of either (`memberParts`); a family's are detachable
  (`familyMembersPart`), for one over a range type of the family's own class.
  Members given to a family of initdb's or an extension's, which pg_dump loses,
  are a `ScriptedOperatorFamilyMembers` item (`collectAddedMembers`). One
  written by the transaction (`xmin`) that made an extension's members is that
  extension's, unless its operator or function is the user's; one that is not
  the user's is added in a `DO` block passing over `duplicate_object`, whose
  subtransaction keeps a one-transaction replay telling them apart.
- **Edges** (`readOrderGraph`): every `pg_depend` row between objects ≥
  16384, plus each part's relation or domain (`pg_attrdef`,
  `pg_constraint`, `pg_index`, `pg_trigger`, `pg_rewrite`, `pg_policy`,
  `pg_statistic_ext`) and each publication entry's publication. `fold`: an `i`, `P` or `e` edge makes its object part
  of the other (array → element type, rowtype → relation, constraint index
  → constraint, FK triggers → key, constraint → its constraint trigger,
  partition index/trigger → parent's, member → extension); such objects are
  never items. An edge from a partition's copy of a key back to the partition
  is dropped (`link`): the key is folded into the partitioned table, which
  would wait for its own partition. `node` maps an end to its item, else through its parts row
  to its relation's or domain's — a table's default (`d`), a table's or
  domain's CHECK (`c`) and a view's query and column defaults
  (`viewQueryPart`) carried as a detachable `orderPart`. Edges the other way: a sequence's `a` edge
  goes to its `OWNED BY` item; a base type's I/O function (a function the
  type also needs) needs the shell. An edge to an object no item creates
  (OID ≥ 16384) is the item's
  `unscripted`, described by `describeObjects` (`pg_describe_object`).
- **Sort** (`orderGraph.sort`): Kahn's, ties by rank (pg_dump's type
  order), schema, name with arguments, label. Stuck: `repair` walks from the
  lowest waiting item along lowest needs to a loop; an item in it needing
  the next only through detachable parts has them `detach`ed (`ALTER TABLE
  ONLY … SET DEFAULT`, `ALTER TABLE …` or `ALTER DOMAIN … ADD CONSTRAINT`,
  rank after tables), else the loop's lowest item stops waiting for the
  next, with a Warning. A view's own item becomes a `ScriptedDummyView`
  (`dummyView`: its columns, each `NULL::type`), and the detached one, a
  `ScriptedView`, is `CREATE OR REPLACE VIEW` with the options, defaults,
  owner, comments and privileges. What else needs a view or domain
  (`dbItem.awaited`) then waits for the detached item too, unless that needs
  it (`awaitDetached`): `ADD CONSTRAINT` is refused once a table has a column
  of the domain's array, and a materialized view would be filled from the
  dummy.
- **Write** (`script`): in order, `Kinds` filtered (excluded items still
  ordered and still propagate a failure); an item with `unscripted`, needing
  a noted item, or failing `ErrUnsupported` is `-- not scripted: …` with
  `Note`; with `SchemaQualify` off each object's SQL starts with
  `set_config('search_path', renderPath(path), false)` — `path` the schema
  its text was rendered under (a statistics object's: its table's).
- **Preamble**: `check_function_bodies = false` (a string-bodied SQL
  function names tables pg_depend does not record), the literal, date,
  interval and xml styles, and the qualifying `search_path`.

Found building it (fixed in the shared builders): a CHECK constraint added
after CREATE TABLE cannot be `ALTER TABLE ONLY` when the table has
inheritance children (42P16) — `addConstraint` adds it without ONLY, so the
child inherits it as it did, and `dropConstraint` (`ScriptConstraint`) drops
it so, or the child would keep it as its own; under `SchemaQualify` off a
statistics object in another schema than its table was written bare into text
rendered under the table's path, so it was created in the table's schema —
`nameIn` qualifies it.

Tests: `scripter_database_objects_internal_test.go` (sort ties, a loop
broken with its warning, detach and its refusals, only the loop's parts
detached, `link` over every edge shape, `addTable`'s items, `own`/`detach`
statements, the queue's notes, propagation through excluded kinds,
progress, bare paths, cancellation, `publicUnchanged`, `String`);
`scripter_test.go` (`TestScriptDatabaseObjectsSnapshot`: the snapshot
statements, savepoint inside `InTransaction`, a failed read rolled back,
other verbs refused sending nothing). `TestLiveScriptDatabaseObjects`:
`TestLiveScripter`'s fixture plus `loopFixture` (default and CHECK loops
through SQL-body functions, a view's and a domain's loops, two tables' foreign keys naming each other, a
base type with internal I/O functions, a serial, a string-bodied function
naming a later table, a function reading a view a view reads, a changed
`public`, an index on an operator class, a transform, the function using it and
a view calling that) scripted whole, no Warning and no note, the pairs that must be ordered checked; replayed as one
multi-statement string into the database emptied and scripted again — same
objects, order and SQL; `Kinds`; the same with `SchemaQualify` off. Green
on pg15–pg18; sweep (`sweepScripter`, both roles) green on pg15 and pg18.
35 mutations: 33 caught (4 after tests were tightened, 5 live only), 2
equivalent and removed as redundant code (a part-of-a-non-table guard
`detach` already applies; an identity-sequence skip the `i` fold already
makes).

#### Fidelity oracle (`live_scripter_fidelity_test.go`)

`TestLiveScriptFidelity` (P5.4) holds the whole-database script
against `pg_dump --schema-only`: the fixture database (`TestLiveScripter`'s,
`loopFixture`, and `fidelityFixture` — one of each table and column
option) is dumped by `pg_dump` and scripted by
`ScriptDatabaseObjectList`; each text is restored into a database of its
own, and `pg_dump` of the two restores is compared line by line (an LCS
diff). Comparing the restores' dumps rather than the two texts normalises
both, since `pg_dump` writes each. Normalised further: comments, blank
lines and psql meta-commands (`\restrict`); `SET transaction_timeout`
(pg_dump 18's, refused by 15–16); the lab clusters' own `pg_attver`
attribute option. Any difference fails the test. The test shells out to `pg_dump` (pgmo never does, D12) and skips
without one on PATH; `-livedb` must be a keyword/value string (`dbname` is
appended). The fixture's `plx` language is dropped first: `pg_dump` writes a
language with system handler functions as a bare `CREATE LANGUAGE`, which
only a template or extension can restore — `pg_dump`'s gap, not pgmo's. So is
its `ald`, a table of a looped domain's array: `pg_dump` adds the domain's
constraint after it.

A materialized view stays `WITH DATA` when populated (the P5.3 question):
in the whole-database script its tables are still empty, so the query is
cheap and the view is left scannable as in the source, where `pg_dump`
needs its data section's `REFRESH`; both restores dump as `WITH NO DATA`.

### Activity: sessions, locks, signals (`activity.go`)

Landed P6.1. gosmo's `ActiveSessions`/`SessionByID`/`KillSession` and
`BlockedRequests` adapted to `pg_stat_activity`, `pg_locks` and
`pg_blocking_pids()`. Both views have the same columns on 15–18
(`stableColumns` holds `pg_locks` too), so nothing is gated.

- **`Server.Sessions(ctx, SessionScope)`** — `ClientSessions`
  (`backend_type = 'client backend'`) or `AllSessions` — and
  **`SessionByPID(ctx, pid)`** (`ErrNotFound` for an ended PID) read
  `Session`: PID, leader PID, database, role (the session user), application
  name, client address/host/port (`-1` for a Unix socket), the four
  timestamps (zero for NULL), wait event, state, `BackendXID`/`BackendXmin`,
  query id and text, backend type, `IsCurrent` (the reading session — the
  listing includes it, unlike gosmo's), `BlockedBy` and `SampledAt` (the
  read's `statement_timestamp()`, one value per read, so a caller ages
  `XactStart`/`QueryStart` on the server's clock). Cluster-wide, through
  `s.on(ctx)`.
- **Visibility.** Without the privileges of a session's role or of
  `pg_read_all_stats`, the server returns only its PID, database, role,
  application name and xids, and `<insufficient privilege>` as its query.
  `DetailsHidden` is the server's own test (`HAS_PGSTAT_PERMISSIONS`) asked
  in SQL with `pg_has_role(…, 'USAGE')`, not inferred from the query text;
  `Query` is blanked for such a row (checked live as a fresh `NOLOGIN` role).
  A hidden row has no backend type, so `ClientSessions` keeps hidden rows
  that have a role.
- **`BlockedBy`** is `pg_blocking_pids(pid)`, which takes the lock
  manager's state exclusively per call — so it is called only for the PIDs
  one joined `pg_locks` read shows waiting (`NOT granted`), not per row.
  `pg_locks` is not privilege-filtered, so a hidden session's blockers are
  found too. The function names a parallel query's leader once per worker in
  the way, and 0 once per prepared transaction; `BlockedBy` keeps each PID
  once, in the server's order.
- **`Server.Locks(ctx)` / `Database.Locks(ctx)`** read `pg_locks` whole,
  one `Lock` per row (`PID` 0 for a prepared transaction's lock, `Page`/
  `Tuple` -1 when absent, `IsCurrent`). Relation names come from the
  catalog of the database the read runs in, joined only for that database's
  rows and shared ones (`database = 0`) — another database's OID would match
  an unrelated `pg_class` row. `Database.Locks` reads through that
  database's pool so its relations are the ones named.
- **`Database.RelationNames(ctx, oids)`** (`relation_names.go`) names the
  relations a cluster-wide read (`Locks`, `Progress`) left unnamed: one
  `pg_class` read in that database, `oid = ANY($1)`; an OID that is no
  relation there (another database's, dropped) is absent from the map. A
  caller groups the unnamed OIDs by database and asks each (pgms's
  Activity Monitor, P11.4).
- **`Server.WaitEvents(ctx)`** reads `pg_wait_events` (17+): each wait
  event's `wait_event_type`, name and the server's description, for a
  caller explaining a `Session`'s wait. Keyed by type *and* name (`SyncRep`
  is both IPC and LWLock). 15 and 16 have no such view: refused there with
  `ErrUnsupportedVersion` before anything is sent, as `IOStats` on 15.
  Event names change between releases (`AutoVacuumMain` on 15,
  `AutovacuumMain` on 18), so a caller reads them rather than keeping a
  table.
- **`BlockingTree(sessions)`** is a pure derivation: head blockers (blocking,
  not blocked) at the root, waiters below, each process once: breadth
  first, under the blocker fewest steps from a root, the lowest PID of
  several. `pg_blocking_pids` names the holder and every waiter queued
  ahead, so repeating a process under each blocker made 2^(n-1) nodes of n
  sessions queued on one lock. A wait cycle (before `deadlock_timeout`)
  nothing outside blocks is rooted at its lowest PID (`blockingRoots`); a
  blocker missing from the sessions given is a node with `Session` nil.
- **`Lock.Blocks(waiter)`** pairs an awaited lock with the held ones it waits
  for, within one `Locks` read: `SameObject`, and modes that conflict
  (`lockConflicts`, the server's table). The waiters queued ahead are not
  holders; `Session.BlockedBy` names both.
- **`Server.BackendPIDs()`** (`backends.go`) is the processes of the Server's
  own open connections — its pool's, the other databases', `OpenSession`'s —
  and sends nothing: `Backends.Track` chains a `pgconn` `AfterConnect` onto each
  configuration, and a connection counts until its `CleanupDone` closes. The
  pool given to `NewServer` is not pgmo's to see: `Track` its configuration
  before opening it and pass `WithBackends`.
- **`Server.BlockedBackends(ctx, pids)`** is gosmo's `BlockedRequests` for
  those processes: each one waiting for a lock, for how long (`waitstart`, the
  server's clock), and one blocker, the first `pg_blocking_pids` names that
  waits for no lock itself. gosmo selects by client process id, which
  PostgreSQL does not know; hence the PIDs.
- **`CancelBackend(ctx, pid)`** and **`TerminateBackend(ctx, pid, wait)`**
  are `SELECT pg_catalog.pg_cancel_backend($1)` /
  `pg_terminate_backend($1, $2)` (wait in whole ms), through `execScan` —
  never retried — and `capture` under `WithScript`, which reports `false`.
  `false` without an error is the server's answer for a PID that is not a
  backend (a WARNING) or a terminate that outlived `wait`. A PID ≤ 0 or a
  negative wait is `ErrInvalidRequest`. Signalling needs the target role's
  privileges, `pg_signal_backend` (not for a superuser's process) or
  superuser; otherwise 42501 (`IsPermissionDenied`).

Tests: `activity_test.go` (pgmotest: every `Session`/`Lock` field from its
column, NULLs, the scope's `$1`, `Database.Locks` on its own database,
`ErrNotFound`, `BlockingTree` chains, two heads, multi-blocker, missing
blocker, cycles, a queue of 500, the whole lock conflict table);
`backends_test.go` (which connections count, and until when); `script_activity_write_test.go` (the exact statements,
refusals sending nothing); `TestLiveActivity` (a holder and two waiters on
one row: both seen blocked, the tree rooted at the holder, the named
`RowExclusiveLock`, an ungranted lock with `WaitStart`, hidden details and a
42501 cancel as a plain role, cancel → 57014 with the session alive,
terminate with a wait → gone, a second signal → `false`); `sweepActivity`
in the version sweep. Green on pg15–pg18.

### Cumulative statistics and progress (`cumulative_stats.go`, `relation_stats.go`, `progress.go`)

Landed P6.2. The `pg_stat_*` counters as typed reads — gosmo's
`dm_os_performance_counters`/`dm_io_virtual_file_stats` role, replaced by
PostgreSQL's cumulative statistics system. pgmo returns **counters, not
rates**: every count and time grows from `StatsReset`, and each row carries
`SampledAt` (the server's `statement_timestamp()`), so the caller (pgMS
`internal/activity`) differences two reads; a counter smaller than the last
read's is a reset. Times are the server's milliseconds as `time.Duration`
(`msDuration`). Within a transaction the server keeps its first read
(`stats_fetch_consistency = cache`, and the process table for progress), so
a poller reads outside `InTransaction`.

- **Cluster-wide, on `Server`**: `DatabaseStats` (`pg_stat_database`, the
  shared catalogs' row — OID 0 — first), `IOStats` (`pg_stat_io`;
  `ErrUnsupportedVersion` on 15 before anything is sent — the builder renders
  `""` there), `BgWriterStats`, `CheckpointerStats` (`pg_stat_checkpointer`
  from 17, `pg_stat_bgwriter`'s checkpoint columns before: one type, the
  same meaning on every release), `WALStats`, `ArchiverStats`,
  and `LockStats` (`pg_stat_lock`: waits longer than `deadlock_timeout` that
  got their lock; `ErrUnsupportedVersion` before 19).
- **Per database, on `Database`** (the views show the reading database's
  relations only, so each reads in its own pool, with an `ObjectFilter`
  pushed into the query against `relationFilterColumns`): `TableStats`
  (`pg_stat_all_tables` joined to `pg_statio_all_tables`; `Table.Stats`
  is its row for one table, by OID), `IndexStats`
  (`pg_stat_all_indexes` + `pg_statio_all_indexes`; the filter's name is
  the index's), `SequenceStats` (`pg_statio_all_sequences`).
  `TupleCounts` sums `n_live_tup`/`n_dead_tup` over the database's tables
  (TOAST tables left out: their tuples are chunks, not rows) in one
  aggregate — pgMS's ROWS chart (P8.4c2). `AutovacuumScores`
  (`pg_stat_autovacuum_scores`, 19) is autovacuum's queue, most urgent first;
  `Table.AutovacuumScore` one table's row, `ErrNotFound` for a partitioned one.
- **`Server.Progress` / `Database.Progress`** read the six
  `pg_stat_progress_*` views — six statements, not one snapshot — into
  `Progress{Vacuum, Analyze, CreateIndex, Cluster, Copy, BaseBackup}`.
  `Cluster` reads `pg_stat_progress_repack` from 19: its
  `pg_stat_progress_cluster` calls a REPACK a CLUSTER or VACUUM FULL.
  Every kind but a base backup embeds `ProgressTarget` (PID, database,
  relation). A relation is named from the reading database's catalog (that
  database's rows, or a shared catalog — `c.relisshared`), as `Locks` names
  them. `DetailsHidden` is the server's own blanking for a role without the
  session's role or `pg_read_all_stats`: `relid` (never NULL otherwise) is
  NULL, `backup_streamed` for a base backup.

Version drift is folded into one shape per type: a field a release lacks is
zero there (documented on the field); renames read the new name or the old
(`num_dead_tuples` → `num_dead_item_ids` in 17); 16–17's `pg_stat_io` bytes
are `count × op_bytes`, 18's are counted (and a read may combine blocks).
NULL-where-not-applicable columns (`pg_stat_io`, `idx_scan` of a table with
no index, a TOAST table's blocks) read 0. Each gated builder is a
`goldenQueries` entry; `arityProblem` skips a release whose builder renders
`""` (no read there). `TableStats`' plan costs ~1500 on pg18's catalog,
far below `jit_above_cost`.

Tests: `cumulative_stats_test.go` (pgmotest: every field of every type from
its own column, `IOStats` sending nothing on 15, `CheckpointerStats`' source
by release, `TableStats`' filter and database, `Progress` reading six views
in its database); `TestLiveStatistics` (known work on a throwaway schema —
inserts, updates, deletes, a sequential and an index scan, `nextval`, a
`CHECKPOINT` — counted exactly after `pg_stat_force_next_flush()`; a COPY
FROM STDIN held open on a pipe and seen by both `Progress` forms, named, and
hidden from a plain role); `sweepStatistics` in the version sweep. Green on
pg15–pg18.

### pg_stat_statements (`stat_statements.go`)

Landed P6.3. gosmo's `QueryStore`/`TopResourceQueries` replaced by the
`pg_stat_statements` extension. Two things must hold and either can be
missing: the module **preloaded** (`shared_preload_libraries`) and the
extension **installed in the database read from**. Preloaded is detected as
`pg_stat_statements.max` being an *integer* row of `pg_settings` — the
module defines its settings only when loaded at start, any role may read
it (unlike `shared_preload_libraries`, superuser / `pg_read_all_settings`
only), and a placeholder set in `postgresql.conf` without the module is a
string. The counters are cluster-wide: any database with the extension
reads every database's statements.

- **`Database.StatStatements(ctx)`** reads the setup into a
  `StatStatements` handle: `Installed`, `Schema`, `Version`, `Preloaded`,
  `Max`, `Track`, `TrackUtility`, `TrackPlanning`, `ComputeQueryID`, the
  database's `DatabaseOID` (for Top's filter; a Ref carries none),
  `CanReset` (`has_function_privilege` EXECUTE on any overload of the
  reset function — 1.11 replaced the three-argument one; added for pgMS
  P11.5), and (1.9+, when available) `Deallocations`/`StatsReset` from
  `pg_stat_statements_info`. Missing pieces are not an error of the read;
  **`Available()`** names them: `ErrUnsupported` for no extension or no
  module (the message says what to run), `ErrUnsupportedVersion` below 1.8,
  `ErrHandleNotLoaded` for a Ref.
- **`StatStatements.Top(ctx, TopStatementsOptions)`** calls
  `<schema>.pg_stat_statements($1)` (the function, so `OmitText` skips
  rereading the query-text file), joined to `pg_roles`/`pg_database` for
  names. Ranked by a fixed expression per `StatementOrder` (total time =
  exec + plan, mean exec time, calls, rows, shared blocks, shared blocks
  read, temp blocks), ties by query id; `DatabaseOID`, `RoleOID`,
  `QueryID`, `TopLevelOnly` (1.9) and `Limit` are bound parameters.
  `StatementStats` has every column as Go names, times as `Duration`;
  another role's statement without `pg_read_all_stats` is `DetailsHidden`
  (query id NULL; the server's `<insufficient privilege>` text blanked).
- **`StatStatements.Reset(ctx, StatementReset)`** —
  `SELECT <schema>.pg_stat_statements_reset($1::oid, $2::oid, $3::bigint
  [, true])` through `execIn` (role, database, query id, `MinMaxOnly` from
  1.11). It needs only `Schema`, so **`Database.StatStatementsRef(schema)`**
  serves Script Changes without a read; superuser unless EXECUTE was
  granted.

Columns follow the **extension's** version (`extensionAtLeast`), never the
server's: 1.9 `toplevel`; 1.10 JIT and temp-block times; 1.11
`blk_*_time` → `shared_blk_*_time`, local-block times, `jit_deform_*`,
`stats_since`/`minmax_stats_since`; 1.12 `wal_buffers_full`,
`parallel_workers_*`. A field the version lacks reads zero.
`TestStatementStatsSelectAgreesWithTheExtensionInventory` renders the
builder at 1.8–1.12 against `extensionGates` (which
`TestLiveVersionGatesMatchTheServer` checks on the lab's 1.10/1.11/1.12)
and checks the arity — the golden machinery's two checks for a builder
keyed by extension version; mutation-checked.

Tests: `stat_statements_test.go` (setup fields and each `Available`
refusal sending only the setup read; every `StatementStats` field; the
hidden row; filters, order and limit as SQL and binds; refusals sending
nothing; Reset's exact statements, quoted schema),
`TestLiveStatStatements` (a workload of its own found by text, counts
exact, every order, query-id filter with `OmitText`, a plain role sees
hidden rows and is refused the reset, `MinMaxOnly` on 1.11+ /
`ErrUnsupportedVersion` on 1.10, a reset by query id removes only that
entry — never the lab's other statements), `sweepStatStatements`. Green on
pg15–pg18.

### Server log (`server_log.go`, `server_log_parse.go`)

Landed P6.4. gosmo's error log (`EnumErrorLogs`, `ReadLog`,
`CycleErrorLog`) adapted: the server's log files, as far as SQL reaches
them. Only the **logging collector** (`logging_collector`, set at start)
writes files SQL can list and read; without it the log is the server's
stderr, which no function reaches, and pgmo reads the server's filesystem
only through the functions the server offers.

- **`Server.ServerLog(ctx)`** — the settings (`logging_collector`,
  `log_destination` → `Formats`, `log_directory`, `log_filename`,
  `log_line_prefix`, `log_timezone`, `lc_messages`) as `pg_settings` rows,
  the role's privileges on the four functions (`CanList`,
  `CanNameCurrent`, `CanRead`, `CanRotate`) and the current file of each
  format (`pg_current_logfile`). Readable by any role: a hidden setting is
  a missing row (`SettingsHidden` for `log_directory`/`log_filename`,
  superuser-only but for `pg_read_all_settings`). `Available` refuses
  (`ErrUnsupported`) only a collector that is off; `Parser(format)` builds a
  `LogParser` from the settings.
- **`Server.LogFiles(ctx)`** — `pg_ls_logdir()` newest first, `Path` =
  `log_directory/name` (the form `pg_current_logfile` returns and
  `pg_read_binary_file` takes), `Format` by suffix (`LogFormatOf`: `.csv`,
  `.json`, else stderr), `Current` by comparing paths. A missing directory
  (58P01) lists nothing.
- **`LogFile.Read(ctx, offset, length)`** — one statement:
  `pg_stat_file($1, true)` for the size, then `pg_read_binary_file` at
  the resolved offset, so `LogChunk.Offset` and `FileSize` agree. A
  negative offset counts from the end (a tail), as the server's does;
  bytes, not text, so a chunk may end mid-character. Missing →
  `ErrNotFound`. **`Server.LogFileRef(path)`** is the lookup-free handle.
- **`Server.RotateLogFile(ctx)`** — `pg_rotate_logfile()` through
  `signalBackend` (`execScan`, captured under `WithScript`).

**The privilege trap.** PostgreSQL checks EXECUTE on a function when it
*prepares* the expression, not when it evaluates it: a call under
`CASE WHEN has_function_privilege(…) THEN f() END` still fails 42501 for a
role without it. So `pg_current_logfile` (superuser; `pg_monitor` from
17) is sent only after a separate privilege read: `ServerLog` reads the
privileges, then the current files if allowed; `LogFiles` asks first and
sends the listing with `false` in place of the comparison otherwise.

**Parsing** (`LogParser`, pure Go). `Feed` consecutive chunks, get the
entries they complete; `Flush` at the end (a stderr entry is complete only
when the next begins, since continuation lines may follow); `Reset(offset)`
to start mid-file, skipping the line it falls in and any continuation of an
earlier entry (csvlog resynchronises on a line starting with its
timestamp, since the offset may be inside a quoted field). The collector
writes each entry whole, so entries never interleave.

- *csvlog*: records split at a newline outside quotes, `encoding/csv`;
  the 26 columns are the same on 15–18 (`csvColumns`).
- *jsonlog*: one object per line; absent keys are absent fields;
  `state_code` is left out for 00000 and restored; `func_name`,
  `file_name`, `file_line_num` join into csvlog's `location` form.
- *stderr*: `log_line_prefix` compiled to a regexp (`compileLinePrefix`):
  every escape with its padding, `%q`'s optional tail, `%%`; names match
  lazily, the label (`\p{Lu}[\p{Lu}\p{N}]*:  `) anchors the end. A line
  with a tab continues the last field; `DETAIL`/`HINT`/`CONTEXT`/
  `STATEMENT`/`QUERY`/`LOCATION` lines of the same PID attach to the held
  entry; verbose's `SQLSTATE: ` before the message is taken out; any other
  line is an entry of its own. The labels are English: under another
  `lc_messages` continuation lines read as entries.
- *Times*: the zone is an abbreviation of `log_timezone`, resolved through
  that zone's `time.Location` (searching ±3 h and ±24 h for the
  abbreviation, so the repeated hour when DST ends reads right), numeric
  forms, UTC/GMT; with no zone database (Windows without `time/tzdata`) an
  unknown abbreviation reads as UTC.

Tests: `server_log_test.go` (every setup field, `pg_current_logfile`
never sent to a role that may not; listing fields, both listing forms,
58P01 → none, 42501 kept; Read's binds, resolved offset, `ErrNotFound`,
refusals sending nothing); `server_log_parse_test.go` over
`testdata/server_log/pg{15,18}.{log,csv,json}` — one log written in all
three formats by a scratch cluster (Europe/Berlin, verbose errors,
multi-line statement, detail and context): the three parse to the same
entries field for field, every chunk size gives the whole file's entries
and offsets, every start offset gives the right suffix, prefix escapes,
DST times; seven parser mutations caught. `TestLiveServerLog` (a warning of
its own found parsed in every format's current file, a tail, a missing
file, a plain role refused, a `pg_monitor` member listing and naming the
current files from 17 only, rotation) — green on pg15 and pg18 scratch
clusters with the collector on; skipped on the lab clusters, whose collector
is off (`OPEN-THREADS.md`). `sweepServerLog`.

**Deadlocks** (`server_log_deadlock.go`, gosmo's `deadlock_report.go`).
PostgreSQL's one record of a deadlock is the log entry of the statement it
ended. `LogEntry.IsDeadlock` finds it by SQLSTATE 40P01, or by the untranslated
message where the stderr format has no SQLSTATE; `DecodeDeadlockReport` reads
its DETAIL: a line per process of the cycle (lock mode, resource, blocker), then
each one's query, which may run over lines and so ends where the next listed
process's starts. The resource keeps the server's text, with the relation's and
database's OIDs taken out of it for `Database.RelationNames`. The victim is the
entry's PID, or the first process without one. A detail in another
`lc_messages` or left out (`terse`) is `ErrInvalidRequest`. Tests: over
`testdata/server_log/deadlock.{log,csv,json}`, three deadlocks pg15 logged in
all three formats, which read the same.

### EXPLAIN (`explain.go`, `explain_plan.go`)

Landed P6.5. gosmo's `EstimatedPlan`/`ActualPlan` adapted: PostgreSQL has
no session-wide plan capture (`SET SHOWPLAN_XML`), it has a statement,
`EXPLAIN`, wrapped around one other.

- **`Database.Explain(ctx, sql, ExplainOptions)`** → `*ExplainResult`
  (`JSON` as sent, `Plans` parsed, `RolledBack`). Sends
  `EXPLAIN (FORMAT JSON, ANALYZE …, VERBOSE …, BUFFERS …, SETTINGS …, WAL
  …, TIMING …, SUMMARY …)` with **every** ungated boolean explicit, true or
  false, so the server's defaults — which move (18 turns `BUFFERS` on under
  `ANALYZE`) — do not: the zero value is a plain estimated plan everywhere.
  `ANALYZE` alone is left out when off: `hypopg` takes the option's presence,
  `ANALYZE false` too, for an analyzed plan and ignores its indexes.
  The gated options (`GENERIC_PLAN` 16, `MEMORY` and `SERIALIZE` 17, `IO` 19) are
  sent only when set; an older server is refused `ErrUnsupportedVersion`,
  and combinations the server rejects (`WAL`/`TIMING`/`SERIALIZE` without
  `ANALYZE`, `GENERIC_PLAN` with it) `ErrInvalidRequest`, before anything
  is sent.
- **`ExplainOptions.Prefix(ServerVersion)`** is that head alone, refused as
  `Explain` refuses it, for a caller running `EXPLAIN` on a session of its
  own (pgMS's query window, whose temporary tables and open transaction a
  pool cannot see); one statement and the rollback are then the caller's.
- **The simple protocol, unbound.** A generic plan is of text still holding
  `$1`: a bound value is folded in as a constant (probed: `oid = $1` bound
  to NULL plans as a one-time-false `Result`). pgx's `Query` interpolates
  `$N` client-side even in simple-protocol mode and refuses one it has no
  argument for, so text with a `$N` outside any literal goes on the session
  itself (`PgConn().Exec`, `sendText` in `statement.go`); other text through
  `QueryRow(…, QueryExecModeSimpleProtocol)`, which a `pgmotest.Fake`
  answers. Either way pgx never prepares or caches it.
- **One statement.** The simple protocol runs every statement in the text,
  so `oneStatement` lexes it (`pgsql.Spans`) and refuses anything but white
  space, comments and `;` after the first top-level `;` — else
  `SELECT 1; COMMIT; DELETE …` would end the transaction meant to undo the
  DELETE. `sendText` refuses a session with `standard_conforming_strings`
  off, which the lexing assumes.
- **Always in a transaction, rolled back.** `sendText` begins one on the
  database's Querier (a savepoint inside `InTransaction`, so a failing
  `ANALYZE` leaves the caller's transaction usable) and rolls it back —
  also for a SELECT, which may call a function that writes — unless
  `Analyze && KeepEffects`, which commits. A rollback does not undo
  `nextval` or work done through another session.
- **Retry.** Without `ANALYZE` it is a read (`retryRead`, so not inside
  `InTransaction`); with it the statement ran and is never sent again.
  `sendText` is in the sweep's `readHelpers`. Under `WithScript`,
  `ANALYZE` is refused (`ErrInvalidRequest`); the estimated plan runs.

**Parsing** (`ParseExplainJSON`, pure Go; also for a plan saved from psql
or `auto_explain`, whose lone `{"Query Text", "Plan"}` object is taken as
one entry, its text in `QueryPlan.QueryText`). The keys are the text format's labels and grow every
release (18: fractional `Actual Rows`, `Disabled`, `WAL Buffers Full`,
`Index Searches`; 17: `Serialization`, planning `Memory Used`), so a node
has typed fields for what every reader needs — type, relationship,
relation/schema/alias/index, join type, strategy, costs, rows, width,
actuals (`Analyzed` = `Actual Loops` present; times as `Duration`),
workers, `PlanBuffers` — and **every** key in document order as
`Properties` (`PlanProperties`: objects keep their order, numbers stay
`json.Number` as the server wrote them). A `QueryPlan` holds one statement's
tree with planning/execution time, query id, settings, triggers and its own
`Properties`; a rule can make several (or none). Malformed input is
`ErrInvalidRequest`.

Tests: `explain_test.go` — the exact statement for each option set and
its transaction end (begin, EXPLAIN, rollback/commit), every refusal
sending no EXPLAIN, quoted separators accepted, `WithScript`, retry of the
estimated plan only; five mutations caught (the one-statement check, the
commit condition, retry of ANALYZE, explicit `BUFFERS false`, the
`WithScript` refusal). `TestParseExplainCorpus` over
`testdata/explain/pg{15,16,17,18}_*.json` (45 plans written by psql on the
lab: joins, aggregates, sub- and init-plans, never-executed nodes, an
UPDATE firing a trigger, a foreign-key check, a rule making two plans, a
spilling sort, a parallel Gather, a generic plan, memory and
serialization), typed fields checked against pg15 and pg18.
`TestLiveExplain` (estimated; analyzed UPDATE rolled back, then kept;
inside `InTransaction` a savepoint undoes it and a 22012 leaves the
transaction usable; two statements refused with nothing run; generic plan
`Index Cond (id = $1)` on 16+; memory and serialization on 17+; a cancelled
`pg_sleep`) — green on pg15–pg18. `sweepExplain`.

### Maintenance (`maintenance.go`, `maintenance_check.go`)

Landed P6.6. gosmo's `database_maintenance.go` (CHECKDB, fragmentation,
`sp_updatestats`) and index management, PostgreSQL's way. `REFRESH
MATERIALIZED VIEW` is `MaterializedView.Refresh` (P4.13.3); a running
command's progress is `Server.Progress`/`Database.Progress` (P6.2).

**Writes** — each through `Database.exec` on the database's own session,
captured by `WithScript`, sent once, never retried, cancelled by `Close`:

- **`Database.Vacuum(ctx, VacuumOptions, ...MaintenanceTarget)`** — no
  target is the whole database; a target is schema, name and optional
  columns. `VacuumOptions`: `Full`, `Freeze`, `Analyze`,
  `DisablePageSkipping`, `SkipLocked`, `IndexCleanup` (AUTO/ON/OFF, "" sends
  nothing), `ProcessToast`/`Truncate` (`*bool`, nil sends nothing),
  `Parallel` (`*int`, 0–1024; `PARALLEL 0` is meaningful, so nil is the
  default). Refused before sending, as the server would (probed on pg15 and
  pg18): `FULL` with `DISABLE_PAGE_SKIPPING`, with `PARALLEL`, or with
  `PROCESS_TOAST false`; columns without `ANALYZE`.
- **`Database.Analyze(ctx, AnalyzeOptions{SkipLocked}, ...MaintenanceTarget)`**.
- **`Database.Reindex`** (`REINDEX DATABASE name` — the name always
  written, which 15 requires; 15 includes the system catalogs, 16+ never
  does, probed by `pg_class_oid_index`'s file), **`ReindexSystem`**,
  **`ReindexSchema`**; `ReindexOptions{Concurrently, Tablespace}` →
  `REINDEX (TABLESPACE t) TABLE CONCURRENTLY x`.
- **`Database.Cluster`** (`CLUSTER`: every relation clustered before).
- **`Database.Repack(ctx, RepackOptions)`** (`REPACK`, 19;
  `ErrUnsupportedVersion` before): every relation the role maintains, or with
  `UsingIndex` those clustered before. `Analyze`, `Concurrently` and `Index`
  are for one relation: `Table.Repack`, `MaterializedView.Repack`.
- Handle forms on **`Table`** and **`MaterializedView`**: `Vacuum`,
  `Analyze`, `Reindex` (`REINDEX TABLE`, which takes a materialized view),
  `ReindexIndex(name)` (the index in the relation's schema, through
  `relationIndexes` as `DropIndex`), `Cluster(ClusterOptions{Index})` (""
  reuses the marked index).
- **Transactions.** Refused under `InTransaction` (`refuseInTx`): `VACUUM`,
  `REINDEX DATABASE/SYSTEM/SCHEMA`, any `REINDEX CONCURRENTLY`, `CLUSTER`
  of the database, `REPACK` of the database, with `ANALYZE` or `CONCURRENTLY`. `ANALYZE`, `REINDEX` of a table or index and `CLUSTER`
  of a table run inside — except on a partitioned table, which the server
  refuses (25001) and a name-only handle cannot tell.
- `VERBOSE` is not offered: its report is INFO notices, which a write
  does not return (`OPEN-THREADS.md`).

**Reads** (`maintenance_check.go`) — contrib extensions, so each first reads
where the extension is installed in that database (`installedExtension`,
`ErrUnsupported` naming `CREATE EXTENSION` when it is not) and calls its
function schema-qualified there, never through `search_path`. The relation
goes as its qualified name bound as text, cast `::pg_catalog.text::
pg_catalog.regclass`, so a missing one is the server's 42P01.

- pgstattuple: **`Database.TupleStats`** (`pgstattuple`, exact),
  **`ApproxTupleStats`** (`pgstattuple_approx`), **`BTreeIndexStats`**
  (`pgstatindex`; another access method is 42809). Superuser or
  `pg_stat_scan_tables`.
- amcheck: **`Database.CheckIndex(schema, index, IndexCheckOptions{Parent,
  HeapAllIndexed, RootDescend, CheckUnique})`** → `bt_index_check` or
  `bt_index_parent_check` with the arguments the options need;
  **`CheckHeap(schema, rel, HeapCheckOptions{CheckToast, OnErrorStop,
  Skip})`** → `verify_heapam`. Both return `[]Corruption` (block, offset,
  attribute — -1 for none, as `Lock.Page` — message, detail): **corruption
  is a result, not an error**, as gosmo's `CheckDB`. An index's comes as
  the server's XX001/XX002 error, turned into one row; inside
  `InTransaction` that error still aborts the transaction. Another access
  method is 0A000, an error. Superuser or an EXECUTE grant. A page
  `verify_heapam` cannot read at all (XX001) is one row too.
- **`Database.StorageRelations(ctx, f)`** → `[]*StorageRelation`: what those
  reads can take, in one round trip — heaps (TOAST tables
  included) and valid B-trees; not partitioned, temporary, of another access
  method, or unlogged on a standby. A whole-database check loops over it
  (pgMS's `maint checkdb`, `maint index-fragmentation`); pgmo has no loop of
  its own. No extension or privilege needed. Its size is `relpages`, not
  `pg_relation_size`, which waits on one ACCESS EXCLUSIVE lock for them all.
- **Gated on amcheck's installed version** (`extensionAtLeast`): 1.2 for
  any index check (the three-argument parent form), 1.3 for
  `verify_heapam`, 1.4 for `checkunique` — `ErrUnsupportedVersion` below.
  15 and 16 ship 1.3, 17 1.4, 18 1.5. The gates are function *arguments*,
  so `extensionGates` entries name the function as `"fn()"` and the
  argument as the column; `catalogHas` reads `proargnames` for those, and
  `checkExtensionGates` runs them in any database (`TestLiveMaintenance`
  installs amcheck in its own).

Tests: `script_maintenance_write_test.go` (every statement whole, hostile
names; eight mutations caught), `TestMaintenanceRefusals`,
`TestMaintenanceInTransaction`; `maintenance_check_test.go` (statement
text, argument order per option set and version, missing extension,
corruption as a row). `TestLiveMaintenance` on pg15–pg18: vacuum fills the
visibility map and leaves no dead tuple, `VACUUM FULL` rewrites,
`ANALYZE` fills `pg_stats`, each `REINDEX` form replaces its index's file,
`CLUSTER` marks and reuses its index, the transaction refusals and what
runs inside, the measures, the checks of a sound index and heap, and a
**real corrupt index** — an operator class whose comparison function is
reversed after the build — found as one row. `sweepMaintenanceChecks`
(the plain role is refused all five: `sweepPrivileged`).

### Health reads (`health.go`)

The catalog as a health report asks for it: one read per question over the
whole database or cluster, where the families' listings would need one per
table. Each returns facts; what is too old or too many is the caller's
(pgMS `internal/health`).

- **`Database.IndexInventory`** → `IndexInfo`: every index's flags, constraint,
  size (`relpages`), scans, and `Shape`, equal for two indexes that hold the
  same entries in the same order. A partition's index names its topmost `Root`.
- **`Database.TableUpkeep`** → `TableUpkeep`: primary key, dead and changed
  rows, ages (the TOAST table's included), and the thresholds autovacuum
  applies, worked out as `relation_needs_vacanalyze` does: the settings, the
  table's own over them, 18's `autovacuum_vacuum_max_threshold` and unfrozen
  share (`relallfrozen`).
- **`Database.ForeignKeySupport`** → `ForeignKeyInfo`: `Indexed` when a valid,
  not partial index has the referencing columns first, in any order.
  `ParentOID` ties the copies the server keeps for partitions, on either side.
- **`Database.SequenceUsage`** → `SequenceUsage`: the last value and the columns
  it fills (owner or default); `Limit` is the nearer of its bound and theirs,
  `Used` the share gone. `Hidden` where the role may not read it.
- **`Server.DatabaseAges`**, **`PreparedTransactions`**, **`HBARules`** (a
  superuser's; the file as on disk) and **`RolePasswords`** (a superuser's; the
  kind of verifier, never the verifier).

Tests: `TestTableUpkeepThresholds` offline, `TestLiveHealthReads` on
pg15, pg18 and pg19, `sweepHealth` in the version sweep.

### COPY (`copy.go`, `copy_value.go`)

Landed P6.7. gosmo's `BulkInsert` (bulk copy) and psql's `\copy`,
PostgreSQL's way: COPY's FROM STDIN / TO STDOUT sub-protocol, run on the
session of a transaction of its own (a savepoint inside `InTransaction`) —
`copySession`, `copyIn`, `copyOut` in `statement.go`, through `Begin` and
`tx.Conn().PgConn()`, since a `Querier` has no `CopyTo` and its `CopyFrom`
is pgx's binary one. pgmotest's fake has no pgx session: the COPY itself is
`ErrUnsupported` there (its column read is faked as any read).

- **`Database.CopyColumns(ctx, CopyTarget{Schema, Table, Columns})`** →
  `[]CopyColumn{Name, Type, BaseTypeOID, Generated, NotNull}`: the columns
  a load writes, in row order — the named ones (exact match, a missing one
  `ErrNotFound`) or every column but the generated. `BaseTypeOID` unwraps
  domains (a recursive CTE over `pg_type.typbasetype`). A read, swept.
- **`Database.CopyFrom(ctx, CopyTarget, iter.Seq2[[]any, error])`** —
  rows from Go, sent as **COPY text, not pgx's binary COPY**: binary needs
  a pgx codec for every column type, which an enum, a domain over one,
  citext or any extension type lacks. Each value goes through
  **`CopyColumn.Text`** (the value converter): string as is, `[]byte` as
  bytea hex for bytea, floats checked whole for integer columns (pgx would
  truncate 3.5 to 3), also behind a pointer or a Valuer and in arrays and
  ranges (`wholeCodec`), and NaN/±Infinity spelled for float and numeric,
  floats for money in plain decimals (it takes no exponent; NaN/±Infinity
  refused; the text is read by the session's `lc_monetary`),
  pgx's text encoders for the types it knows (arrays, json, uuid, dates
  and times with BC and zones, intervals, range-checked int2/int4), plain
  text (ints, bools, RFC 3339, `driver.Valuer`, `fmt.Stringer`) for the rest;
  a time in a string column or array is RFC 3339 however it is wrapped
  (`timeTextCodec`; pgx would write its `String`, monotonic clock included);
  NUL bytes and invalid UTF-8 refused. A refusal is **`*CopyValueError{Row,
  Column, Reason}`** (wraps `ErrInvalidRequest`); the server's own refusal
  is its `*pgconn.PgError`, whose `Where` names the line and column. The
  rows are pulled (`iter.Pull2`) by `copyRowReader` on pgconn's goroutine;
  a mutex and `close` keep the iterator from being called after `CopyFrom`
  returns (pgconn can return before its reader goroutine's last `Read`).
- **`Database.CopyFromReader(ctx, CopyTarget, io.Reader, CopyOptions)`** —
  data already in a COPY format (CSV, text, binary), streamed as is.
- **`Database.CopyTo(ctx, w, CopyTarget, CopyOptions)`** — `COPY (SELECT
  cols FROM t) TO STDOUT`: the SELECT form takes views, materialized,
  foreign and partitioned tables (a parent's rows include its children's).
  **`CopyQueryTo(ctx, w, query, CopyOptions)`** — one statement
  (`oneStatement`, shared with EXPLAIN), no `$N`; its transaction commits,
  so a writing query's effects stay. Never retried: `w` already has part.
- **`CopyOptions`**: `Format` (text/csv/binary), `Header`, `Delimiter`,
  `Null` (`*string`: an empty NULL string is meaningful), `Quote`, `Escape`,
  `ForceQuote`/`ForceQuoteAll` (export), `ForceNotNull`/`ForceNull`/`Freeze`
  (load), `Encoding`; each sent only when set. Combinations that do not fit
  the direction or format are refused before sending; the server checks the
  rest.
- **Atomic**: a load is one statement, so any failure — a refused value, a
  source or reader error (returned in place of the server's 57014 answer to
  the CopyFail it caused), a short row, ctx — stores nothing and returns 0.
- **`WithScript`**: the loads are `ErrUnsupported` (a data stream is not
  SQL), `CopyQueryTo` `ErrInvalidRequest` (it runs the query); `CopyTo`
  runs as any read.

Tests: `copy_internal_test.go` (option lists exact, refusals, the
statement cut, field escaping, the row reader and its close),
`copy_test.go` (every converter path and refusal, the methods' refusals
before sending, the fake's `ErrUnsupported`). `TestLiveCopy` on pg15–pg18:
an enum, a domain over it, an integer domain, arrays, jsonb, bytea,
timestamptz, date, numeric and a generated column left out, read back
exact; each failure stores nothing; a load rolled back with its
`InTransaction`; CSV with a header; binary out and back in. `sweepCopy`
(the plain role is refused `CopyTo` on app: `sweepPrivileged`).

### Settings (`setting.go`, `setting_write.go`)

Landed P6.8. gosmo's `Configurations`/`ConfigurationOption.SetValue`/
`Reconfigure`, PostgreSQL's way: `pg_settings`, `ALTER SYSTEM`,
`pg_reload_conf()`. No gates: `pg_settings` and `pg_file_settings` have the
same columns on 15–18, and `has_parameter_privilege` is 15+.

- **`Server.Settings(ctx, ObjectFilter)`** → `[]*Setting`, by name;
  **`SettingByName`**, **`SettingRef`** (name only; the writes need no
  more). `Setting` is every `pg_settings` column, typed: `Value` (in
  `Unit`), `Category`, `Description`, `ExtraDescription`, `Context`
  (`SettingContext`: internal … user), `Type` (`SettingType`), `Source`,
  `Min`/`Max`, `EnumValues`, `BootValue`, `ResetValue`, `SourceFile`/
  `SourceLine`, `PendingRestart`, and `CanAlterSystem`
  (`has_parameter_privilege(name, 'ALTER SYSTEM')`). `Values()` splits a
  list-quoted value as `ParameterSetting.Values` does.
- **Names are matched as the server matches a parameter's**
  (`guc_name_compare`: ASCII case-insensitive), not exactly — `pg_settings`
  spells `DateStyle`, `IntervalStyle`, `TimeZone` with capitals, and
  `SET datestyle` names it. SQL compares `lower(s.name COLLATE "C")`, which
  folds A–Z only, against the input folded the same way in Go
  (`foldSettingName`); the filter's column is the same expression, so its
  `FoldIdent`ed text matches (a criterion quoted to keep capitals matches
  nothing). The one exception to § Name matching, in
  `sqlCaseFoldingAllowed`.
- **Visibility is the server's**: a superuser-only parameter
  (`data_directory`, the file locations) has no row for a role outside
  `pg_read_all_settings` — not listed, `ErrNotFound` by name — and such a
  role reads `SourceFile`/`SourceLine` empty.
- **`Server.FileSettings(ctx)`** → `[]FileSetting{SourceFile, SourceLine,
  SeqNo, Name, Value, Applied, Error}` (`pg_file_settings`): the files as a
  reload would read them *now* — a line `ALTER SYSTEM` just wrote is there
  before any reload; a restart-only change reads `Applied` false with
  "setting could not be applied". Superuser only by default.
- **Writes**: `Setting.AlterSystemSet(ctx, values...)` (`ALTER SYSTEM SET
  name = 'v'[, …]`, the name through `QuoteIdent`, values literals —
  `parameterAssignment`, shared with `ALTER DATABASE/ROLE … SET`),
  `Setting.AlterSystemReset`, `Server.AlterSystemResetAll` — each refused
  under `InTransaction` (`refuseInTx`) — and
  `Server.ReloadConfiguration` → `(bool, error)` (`pg_reload_conf()`
  through `signalBackend`, as `RotateLogFile`). Nothing is mirrored onto
  a `Setting`: `ALTER SYSTEM` changes the file, not the value in effect.
- **`Setting.SetLocal(ctx, values...)`** (`SET LOCAL`) sets a parameter for
  the transaction `ctx` carries, and is refused with `ErrInvalidRequest`
  outside `InTransaction`, where the server only warns and sets nothing. For
  a statement whose text a setting decides, such as a COPY of `money`.
- **A reload is not applied when `pg_reload_conf()` returns**: it signals
  the postmaster, which reads the files and then signals every session; each
  takes it before its next command. A read right after can still see the old
  value and no `pending_restart` (seen from pgMS's Server Settings).
  `Server.ConfigLoadTime(ctx)` reads `pg_conf_load_time()` — the session's
  last load, or the postmaster's for one started since — and
  `Server.ReloadConfigurationAndWait(ctx, timeout)` → `(bool, error)` reads
  it, reloads, and polls it (20 ms) until a later one: true once seen,
  false with no error at the timeout or when no signal was sent, an error
  if ctx ends while waiting; under `WithScript` only the reload is captured,
  nothing read.
- **`ALTER SYSTEM` granted on a parameter does not carry the reload**:
  `Server.CanReloadConfiguration(ctx)` asks `has_function_privilege` for
  EXECUTE on `pg_reload_conf()`, which any role may read.
- **A cleared restart is not a reset**: the server re-evaluates
  `pending_restart` only for lines present in the files, so `ALTER SYSTEM
  RESET` of a postmaster parameter whose reload set the flag leaves it set
  until the restart. Writing the running value back and reloading clears
  it; the reset after that keeps it clear (checked on pg15 and pg18).

Tests: `setting_test.go` (every field, the pushed-down filter, the ASCII-
only fold, `Values`, `FileSettings`), `script_setting_write_test.go` (each
statement exact; refusals before sending, in a transaction too),
`setting_reload_test.go` (the wait: seen, timed out, not sent, ctx ended, a
failing first read sending nothing, a negative timeout, scripted).
`TestLiveSettings` on pg15–pg18: the reads against `pg_settings`; a plain
role (no `data_directory`, `FileSettings` and reload refused, then
`CanAlterSystem` after `GRANT ALTER SYSTEM ON PARAMETER`); a sighup
parameter set, reloaded into effect from `postgresql.auto.conf`, reset and
back; three rounds of set + `ReloadConfigurationAndWait`, each value read
at once after the wait (pg15 and pg18 2026-12-05); a postmaster one set,
pending after the reload, cleared — each
restored, and skipped if the parameter is in `postgresql.auto.conf`
already. `sweepSettings`; `Setting` is a swept type; `FileSettings` and
`ConfigLoadTime` and `CanReloadConfiguration` reflective (`sweepPrivileged` for the plain role).

### Physical replication (`replication.go`)

Landed P14.1. gosmo's Always On availability-group reads, replaced by
PostgreSQL's physical replication views — read only. All are cluster-wide,
on `Server`, one round trip each:

- `RecoveryStatus` — `pg_is_in_recovery` and the WAL positions: a primary's
  `CurrentLSN`/`InsertLSN`/`FlushLSN`, a standby's `ReceiveLSN`/`ReplayLSN`,
  `LastReplayTime`, `ReplayPauseState`; `ReplayDelay()` derives the time lag. From 19 `pg_stat_recovery`'s
  `PromoteTriggered`, `LastRecordLSN`, `ReplayTimeline`, `ReplayingLSN`,
  `ReplayingTimeline` and `ChunkStartTime`, zero for a role without
  `pg_read_all_stats`.
  Each of `pg_current_wal_*_lsn` and `pg_get_wal_replay_pause_state` fails on
  the other kind of server, so a `CASE` on `pg_is_in_recovery()` calls each
  only where it answers (all PUBLIC-executable on 15–18).
- `WALSenders` — `pg_stat_replication`, joined to `pg_replication_slots` on
  `active_pid` for the sender's `SlotName`; lags as `time.Duration`
  (`EXTRACT(epoch …)`) with per-field `WriteLagValid`, `FlushLagValid` and
  `ReplayLagValid` flags. PostgreSQL NULL keeps the duration at zero and its
  validity flag false; a measured zero has a true flag. `ReplayLagBytes()`.
- `ReplicationSlots` / `ReplicationSlotByName` (exact, `$1`, `ErrNotFound`) —
  `pg_replication_slots`, physical and logical; `RetainedBytes()`. The one
  gated read (`replication_slots` golden): `conflicting` 16, `inactive_since`,
  `invalidation_reason`, `failover`, `synced` 17, `two_phase_at` 18.
  `SafeWALSize` preserves the signed measurement, including negative values
  and a measured -1; SQL NULL retains the compatibility value -1 and sets
  `SafeWALSizeValid` false. The validity flag is independent of the number.
- `WALReceiver` — `pg_stat_wal_receiver`; **nil, nil** when no receiver runs
  (a primary, a standby not streaming): an absent receiver is a state, not a
  failed lookup, and keeps the method reflectively sweepable.

`LSN` (`uint64`) is a `pgtype.TextScanner`: the reads cast each `pg_lsn` to
text and scan straight into it (NULL → 0, `InvalidXLogRecPtr`); `String` is
the server's `%X/%X`, `ParseLSN` accepts it (and 19's zero-padded low half),
`Sub` is `pg_wal_lsn_diff`. Every row carries `CurrentLSN` — the server's
position read in the same statement (replay position on a standby) — and
`SampledAt`, so a byte lag never mixes two reads. `DetailsHidden` on
`WALSender`/`WALReceiver` is the server's own test (`pg_read_all_stats`),
asked with `pg_has_role`.

Tests: `replication_test.go` (pgmotest: `LSN` round trips; every field of
every type, a primary's and a standby's `RecoveryStatus`, lag NULL/zero and
independent validity transitions, a hidden sender, no receiver → nil, the
by-name read's `$1`/not-found/empty-name refusal, the slot columns each
release lacks); the replication lab checks `pg_monitor` lag validity after
WAL activity with bounded polling and confirms masked roles expose no lag
validity; `TestLiveReplication` (a temporary physical
slot reserving WAL held by its own session — `Active`, `ActivePID` — and an
unused `pgoutput` slot; the primary's positions; no receiver; the same reads
as a plain role); `sweepReplication` in the version sweep (an unreserved
physical slot). Green on pg15–pg18. The lab has no standby: the standby
half is fake-tested only (`OPEN-THREADS.md`).

### Logical replication (`logical_replication.go`)

Landed P14.2. gosmo's publication and subscription reads, replaced by
PostgreSQL's logical replication catalogs — read only.

- `Database.Publications` (`ObjectFilter`: name; System on the OID; no
  schema, no extension membership) / `PublicationByName` / `PublicationRef`,
  through the database's pool. `Publication` is `pg_publication` with its
  comment; `GeneratedColumns` is 18's `pubgencols`, `AllSequences` 19's
  `puballsequences` (`publications` golden). `ExceptTables` is 19's
  FOR ALL TABLES EXCEPT: `pg_publication_rel` rows with `prexcept`, which
  `Tables` leaves out. `Address()` is `pg_publication`.
- A publication's members, each read by its *name* (`$1`) so a Ref reads
  them: `Tables` — `pg_publication_rel` (FOR TABLE), the column list as
  names (`prattrs` joined to `pg_attribute` and grouped, `nil` for none) and
  the row filter (`pg_get_expr`); `Schemas` — `pg_publication_namespace`
  (TABLES IN SCHEMA); `PublishedTables` — the server's own expansion,
  `pg_publication_tables`, whose `Columns` are those actually sent (18
  leaves generated columns out unless published).
- `Server.Subscriptions`, `Database.Subscriptions`, `SubscriptionByName`,
  `SubscriptionRef`. `pg_subscription` is shared, but a subscription's
  comment is in its own database's `pg_description` (not
  `pg_shdescription` — checked on 18), so the Database reads go through
  that database's pool and `Server.Subscriptions` (the Server's connection)
  has comments only for its database's subscriptions. `subconninfo` is
  superuser-only by column ACL, checked at prepare time: `connInfoReadable`
  asks `has_column_privilege` first and the read leaves the column out
  (`ConnInfoHidden`). A password in `ConnInfo` is masked
  (`MaskedPassword`, the string re-rendered keyword/value), as the server
  masks `pg_stat_wal_receiver.conninfo`. `substream` changed type on 16
  (boolean → "char"): its text is mapped in Go (`true`/`t` → on, `p` →
  parallel), no gate. Gated: `subpasswordrequired`, `subrunasowner`,
  `suborigin` (16), `subfailover` (17), and 19's foreign server (`subserver`,
  whose subscription has no `subconninfo`), dead-tuple retention and receiver
  timeout — `subscriptions` golden.
- `Subscription.Tables` — `pg_subscription_rel` through the subscription's
  database's pool; `SubscriptionTableState` is the server's code. 19 lists
  sequences there too: `Kind` (`relkind`) tells them apart.
- `Server.SubscriptionWorkers` — `pg_stat_subscription`, a row per worker
  and one with PID 0 for a subscription none runs for; `WorkerType` is 17's
  column, derived the same way before (relid → sync, leader_pid → parallel
  apply). `Server.SubscriptionStats` — `pg_stat_subscription_stats`, the
  conflict counters 18's; 19 splits the sync errors into tables and
  sequences. Both join `pg_subscription`/`pg_database` for the
  database's name.

Tests: `logical_replication_test.go` (pgmotest: every field of every type,
the codes, masking, the hidden conninfo read never naming the column, each
release's gated columns, the derived worker types, per-database routing);
`TestLiveLogicalReplication` (two throwaway databases of one cluster, a slot
made first and a subscription connecting as postgres over the Unix socket —
peer auth, no password — so a real apply worker runs and the table reaches
ready; column list and row filter applied; plain role sees no conninfo);
`sweepLogicalReplication` in the version sweep (publications with a column
list, a row filter and a schema; a `connect = false` subscription). Green on
pg15–pg18.

### pg_cron (`cron.go`)

Landed P14.4. gosmo's SQL Server Agent jobs (`agent_job.go`,
`agent_job_history.go`), replaced by pg_cron's tables and functions; the
names are gosmo's (`Jobs`, `JobByName`, `JobRef`, `History`, `JobHistory`,
`SearchJobHistory`, `CreateJob`, `Alter`, `SetEnabled`, `Drop`). pg_cron has
no steps, schedules of their own, categories, operators, alerts or
run-now: a job is one command on one schedule.

- Where it is. pg_cron lives in one database per cluster
  (`cron.database_name`; `CREATE EXTENSION` is refused elsewhere), and its
  objects are always in schema `cron` (installed into `pg_catalog`, the
  script creating the schema — so no schema is read, the SQL names
  `cron.job`). `Server.Cron` reads the setting and then that database's
  `Database.Cron`; the `cron.*` settings are superuser-only (or
  `pg_read_all_settings`; `SettingsVisible` asks `pg_has_role`), so for
  another role the setting reads empty and `Server.Cron` reads the
  connected database — no other catalog names the database to such a role
  (`pg_stat_activity` hides the launcher's `backend_type`; checked on 15
  and 18). `Cron` reports the extension (`Installed`, `Version`), the
  scheduler's settings, and the role's privileges asked by OID
  (`has_schema_privilege` on `cron` — PUBLIC has no USAGE — and EXECUTE on
  `schedule_in_database`/`alter_job`, revoked from PUBLIC by the
  extension). `Available` refuses a missing extension (naming the database
  it is in when known) and a version before 1.4 (`cronMinimum`: 1.4 added
  `alter_job` and `schedule_in_database`, the two `extensionGates`
  entries, written `cron.alter_job()` as the gate's relation may now name
  its schema). No USAGE is not a refusal: the server's `42501` is.
  `CronRef` reads unchecked.
- `Cron.Jobs` / `JobByID` / `JobByName` / `JobRef(id)`: `cron.job` with each
  job's latest run — `max(runid)` per job, grouped, joined back on the
  primary key (no per-row subquery; `job_run_details` has no index on
  `jobid`). `jobname` was `name` in 1.4, so it is cast to text. A name is
  unique per user only: `JobByName` tells two users' jobs apart for a
  superuser (`ErrAmbiguous`). Row-level security keeps a non-superuser to
  its own jobs and runs.
- `CronJob.History` / `Cron.JobHistory` / `SearchJobHistory`
  (`CronJobHistoryFilter`: job, start-time bounds, statuses, max; newest
  first by `runid`, 100 by default): `cron.job_run_details`, the job's
  name joined from `cron.job`. `CronRunStatus` keeps pg_cron's strings
  (`starting`, `connecting`, `sending`, `running`, `succeeded`, `failed`).
- Writes, every value bound, the job named by id: `CreateJob` —
  `cron.schedule(schedule, command)` unnamed, `cron.schedule(name, …)`
  named, `cron.schedule_in_database` for a job naming its database or user
  or created inactive — through `execScanIn` (`script.go`: `execIn` that
  reads the returned job id once, never retried), read back by `JobByID`;
  a name scheduled again replaces that user's job in place (pg_cron's
  rule). `Alter` (`CronJobChanges`) is one `cron.alter_job` with named
  arguments; `SetEnabled` its `active`; `Drop` is `cron.unschedule(id)`.
  pg_cron reports a missing job or another's as `XX000`, so those
  refusals have no predicate. pg_cron has no rename.

Tests: `cron_test.go` (pgmotest: every field, the refusals and their
messages, ambiguity, filters bound, the exact statement of each write
form); `TestLiveCron` (named, unnamed and inactive jobs in another
database, the rescheduled name keeping its id, alter through a Ref, a
`1 seconds` job's run read back through each history read, a plain role
refused by the server and, granted USAGE, seeing none of the others' jobs
and refused `alter_job`; every job unscheduled and its runs deleted);
`sweepCron` in the version sweep (the sweep's own inactive job). Green on
pg15–pg18.

### Live-run guard (`live_guard_test.go`)

Every live test works in a database, schema or role of its own, named
`pgmo_live_<area>_<UnixNano>` (the stamp keeps two runs on one cluster
apart), drops it in a `t.Cleanup`, and leaves what was on the cluster before
it untouched (P15.1.3). The package's `TestMain` enforces that for the whole
run under `-livedb`: it fingerprints the cluster before `m.Run` and after,
and fails the run — exit 1 even when every test passed — listing each
pre-existing object **changed** or **dropped** and each object **left
behind**, whichever test did it.

The fingerprint is an md5 per row: every row of each `pg_catalog` table with
an `oid` column (`to_jsonb` of the row, less the columns VACUUM, ANALYZE and
autovacuum move: `relpages`, `reltuples`, `relallvisible`, `relallfrozen`,
`relfrozenxid`, `relminmxid`, `datfrozenxid`, `datminmxid`); the columns
(`pg_attribute`), `pg_index` and `pg_sequence` entries of user relations;
comments and security labels; `pg_cron`'s `cron.job` where installed; and,
read once in the `-livedb` database, the per-database/per-role settings,
`postgresql.auto.conf`, replication slots and the statistics reset times
(`pg_stat_database`, bgwriter/archiver/WAL, `pg_stat_statements_info`).
Shared catalogs are read in the `-livedb` database; the rest in every
database that took connections before the run, all at once (about a second
per snapshot on the lab); each connection is closed before `m.Run`, so none
holds `template1` against a test's `CREATE DATABASE`. A rewrite of a
pre-existing table (`VACUUM FULL`, `CLUSTER`) shows as a changed
`relfilenode`. Built-in rows are named by catalog and oid in the report
(`pg_describe_object` on thousands of them was most of the cost); user
objects by `pg_describe_object`. Allowed: the `pg_temp_N`/`pg_toast_temp_N`
schemas the server keeps after a backend's first temporary table, and
rotating the server log (`TestLiveServerLog`), which changes no catalog.
Someone else's DDL on the cluster during the run shows too.

### Version sweep (`live_versionsweep_test.go`)

gosmo's `TestLiveVersionSweep`, landed P3.8: call every read pgmo sends
against a real server and report what it rejects. A query naming a column,
view or function the server lacks fails its whole read, and no offline test
notices — the fake answers whatever is asked. Run it on **pg15** after any
query change:

    go test -tags livedb . -run '^TestLiveVersionSweep$' -v -livedb 'service=pg15'

It creates a throwaway database holding one of each object kind the families
read (`sweepSchema`: tables with keys, an index, partitions, a view, a
materialized view, a foreign table, a sequence, enum/composite/domain types, a
collation, overloaded functions, a procedure, an aggregate, a trigger, a
statistics object, a policy, a publication, a rule, an extension; from
P4.11 a text search parser, template, dictionary and configuration, a
language, a cast and two operators, one with a shell negator) — a read
finding nothing can succeed on a version its query cannot run on — and sweeps
it twice: as the connected role, and as a plain `NOLOGIN` role with no
privileges, each call then its own transaction opened by `SET LOCAL ROLE`, so
one failure does not abort the next. Each pass reports calls made, failures,
and pgmo's own `ErrUnsupportedVersion` refusals apart (the gate working, not
a defect), and logs every label called.

A read the server refuses a role without some privilege is named in
`sweepPrivileged` (`Server.LogFiles`, `LogFile.Read`, P6.4): under the
plain role its permission error (42501) counts as refused, any other
error still fails; an entry must name a `sweepMustCall` read.

Two halves, as gosmo:

- **Reflective** (`versionsweep_reflect_test.go`, offline): `reflectSweep`
  calls every exported method of a `sweptTypes` receiver taking only `ctx`
  (or `ctx` and a zero `ObjectFilter`) and returning an error, so a new
  listing is swept without anyone adding it. Each call runs under
  `WithScript`: a read still reaches the server, a write is collected and
  fails the sweep as one that wrote — `sweepSkip` (empty today) names the
  context-only writes. A family type joins `sweptTypes` when it lands.
- **By hand** (`live_versionsweep_test.go`): reads taking arguments or not
  exported — `routineByName` over the fixture's overloads, procedure and
  aggregate; `passwordVerifier`; `NewServer`'s version read; and, until a
  family read sends them, the fragments `originColumns` (over `pg_class`,
  `pg_proc`, `pg_type`, `pg_namespace`) and `ObjectFilter.clause` (every
  criterion). Each asserts the fixture's row, not only no error.

Completeness is held offline, so a read cannot drop out of the sweep
silently: `TestSweepCoversEveryRead` finds every function calling a read
helper (`query`, `queryRow`, `queryRowScan`, `scanRows`, `readByName`) and
requires it in `sweepReaders`, mapped to a label in `sweepMustCall`;
`TestSweepReachesEveryContextMethod` requires every exported context-first
method of a swept type to be reflectable, driven by hand (`sweepMustCall`) or
named in `sweepNotReads` with why (`InTransaction`, `OpenSession`); stale
`sweepSkip`/`sweepNotReads` entries fail `TestSweepSkipNamesRealMethods`. Live,
`checkCoverage` fails a `sweepMustCall` entry no label matched. Self-tests:
`TestSweepReadersScan`, `TestReflectSweepRefusesWrites`,
`TestSweepCallUnderARole`, `TestCheckCoverage`. Fourteen mutations caught,
among them a planted `pg_stat_io` read in `Server.Info` (42P01 on pg15, in
both passes) and a planted unswept reader. Result: 17 calls per role, 0
failed, on pg15–pg18.

`Database` is a swept type (P4.1): the scratch database, read by name, is
swept reflectively (`Database.Size`), and `sweepDatabases` drives the
listing narrowed to it, the by-name read of it and of template0, and the
size of template0 (no connections), asserting the fixture's setting and
comment. Result: 23 calls per role, 0 failed, on pg15–pg18.

`Role` is a swept type (P4.2; no context method of its own yet). The fixture
adds a group the plain role is a member of, plain's settings in every
database and in the scratch one, and a comment; `sweepRoles` drives the
listing narrowed to plain, the by-name read of it (asserting each) and of
`pg_monitor` (predefined, three grants). Result: 27 calls per role, 0
failed, on pg15–pg18.

`Table` is a swept type (P4.4): `app.child`, read by name, is swept
reflectively (each part read and `Size`), and `sweepTables` drives the
listing narrowed to `app`, the by-name read of `app.parent` (comment,
`ANALYZE`d estimate, never-set ACL) and each part read on the fixture table
that has one — `app.parent`'s columns and size, `app.child`'s constraints,
index, trigger and policy, `app.part`'s partition. Result: 50 calls per
role, 0 failed, on pg15–pg18.

`View` and `MaterializedView` are swept types (P4.5): `app.parent_names`
(made `security_barrier`) and `app.parent_totals` (given a unique index),
read by name, are swept reflectively, and `sweepViews` drives both listings
narrowed to `app`, both by-name reads and each part read, asserting their
rows. Result: 64 calls per role, 0 failed, on pg15–pg18.

`Trigger` and `EventTrigger` are swept types (P4.9; no context method of
their own yet): `app.parent_names`' INSTEAD OF trigger `names_update`
(with arguments) and the commented event trigger `sweep_ddl`, read by name.
`sweepTriggers` drives the database's triggers narrowed to `app`, both
by-name reads, `View.Triggers` (the read `Table.Triggers` shares,
`relationTriggers`) and the event trigger listing, asserting their rows.
Result: 111 calls per role, 0 failed, on pg15–pg18.

`Extension` is a swept type (P4.10): the fixture's citext (commented), read
by name, has its `Members` swept reflectively, as are both database
listings. `sweepExtensions` drives the installed listing narrowed to `app`,
plpgsql by name (the system one), citext's members, and the available
listing and by-name read of citext and postgres_fdw, asserting their rows.
Result: 119 calls per role, 0 failed, on pg15–pg18.

## Feature map

Each family's section above gives pgmo's names, the catalogs it reads and the
statements it writes; there is no separate table.

## Errors

Sentinels as gosmo (`errors.go`, landed P1.3.1): `ErrNotFound`, `ErrUnsupported`, `ErrInvalidRequest`,
`ErrAmbiguous`, `ErrSchemaRequired`, `ErrHandleNotLoaded`,
`ErrUnsupportedVersion`, `ErrDefinitionHidden`. A server error is a
`*pgconn.PgError`; `AsPgError` exposes it, and classification is by SQLSTATE,
never message text (landed P1.3.2; every code confirmed live on pg15–pg18 by
`TestLiveErrorPredicates`):

| Predicate | File | SQLSTATEs |
|---|---|---|
| `IsPermissionDenied` | `errors.go` | `42501` |
| `IsUndefinedObject` | `errors.go` | `42P01` relation, `42704` object/role/type, `42883` function, `3F000` schema, `3D000` database |
| `IsAlreadyExists` | `errors.go` | `42P07` relation, `42710` object/role/type/constraint, `42723` function, `42P06` schema, `42P04` database |
| `IsQueryCanceled` | `errors.go` | `57014` |
| `IsRetryable` | `retry.go` | class `08`, `40001`, `40P01`, `57P01`, `57P02`, `57P03`, `57P05`; plus network errors and `io.EOF`/`io.ErrUnexpectedEOF`; never a context error |

Column codes (`42703`, `42701`) are deliberately in no predicate: from
pgmo's own read they mean a broken read or a missing version gate, not
absence. A `PgError` in the chain decides `IsRetryable` alone, so a refused
login (`28P01`) over a flaky dial is not retried.

pgmo's own refusals (landed P1.3.3, `errors.go` § Refusals) are built by
`invalidf` (`ErrInvalidRequest`), `unsupportedf` (`ErrUnsupported`),
`notFoundf` (`ErrNotFound`) or `ambiguousf` (`ErrAmbiguous`), never a bare `fmt.Errorf`/`errors.New`: the
message is exactly the format, the sentinel is reached through the chain, and
a `%w` keeps its cause reachable (`unsupportedf("…: %w", ErrDefinitionHidden)`
satisfies both). The text carries `pgmo: ` + the operation once: the exported
method adds it, an unexported helper leaves it off, and a caller of an
exported method returns its error as is. `invalid_request_test.go` enforces
both by reading the source.

## Authentication

v1: password, md5 and SCRAM-SHA-256 (negotiated by pgx), TLS client
certificates, `.pgpass`, service files. Post-v1 (P16.2): cloud IAM
tokens supplied as the password via pgx's `BeforeConnect`. GSSAPI is not
planned for v1.

## Text layer (`pgsql/`)

Landed (P1.2). Stdlib only (`TestImportsOnlyStdlib`); the server's rules,
with `standard_conforming_strings` on.

| API | Rule | Pinned by |
|---|---|---|
| `QuoteIdent` | bare only for `[a-z_][a-z0-9_]*` that is not a C/T/R keyword; else `"…"`, `"` doubled — `quote_ident` (D14) | `TestLiveQuoteIdentMatchesServer`: exact on pg18; on older servers only stricter |
| `QualifiedName` | `schema.name`, each part `QuoteIdent`; just the name when schema is `""` | `TestQuote`, `FuzzNames` |
| `QuoteLiteral` | `'…'`, `'` doubled; `E'…'` with `\` doubled when it holds a backslash — `quote_literal` | `TestLiveQuoteLiteralMatchesServer`, with `standard_conforming_strings` on and off |
| `UnquoteIdent` | `"a""b"` → `a"b`; anything else unchanged, never case-folded | `TestUnquoteIdent`, `FuzzNames` |
| `FoldIdent` | typed input → the stored name: trimmed; a whole `"…"` unquoted; else ASCII `A`–`Z` lowered only — `parse_ident` on one part, no truncation | `TestFoldIdent`, `FuzzNames`, `TestLiveFoldIdentMatchesServer` |
| `Spans`, `Span.Unescape` | scan.l: `--` (ends at CR or LF), nested `/* */`, `$N`, `'…'`/`N'…'`, `E'…'`, `U&'…'`, `B''`/`X''` (no escape), `$tag$…$tag$`, `"…"`, `U&"…"`; a prefix or `$` starts a token only as a word of its own | `TestSpans`, `FuzzSpans` (every span re-scans alone as itself), `TestLiveSpanUnescapeMatchesServer` |
| `CommentSafe`, `BlockCommentSafe` | control characters → space; a space splits `*/` and `/*` | `TestCommentSafe`, `TestBlockCommentSafe`, `FuzzNames` |

`keywords.go` is the union of every supported version's non-unreserved
keywords (pg18's list: keywords are only ever added). Regenerate it from
`pg_catalog.pg_get_keywords()` on a new major release; the live test fails
on pg18 (or newer) until it is.

## Security

Identifiers and literals through `pgsql`, one implementation, pinned to the
server's own `quote_ident`/`quote_literal` by live tests. Passwords are never
sent in cleartext in DDL (SCRAM verifiers computed client-side), and are
replaced by a bare placeholder in `WithScript` captures unless the caller
opts in (`WithScriptSecrets`) — § Secrets and passwords.

## Maintaining this document

A new family or mechanism adds its section here in the same change, and its
types to the diagram that covers its file (§ Class map). Diagrams are as
gosmo's: `diagram/*.mmd`, only `00-map.mmd` inlined here.
