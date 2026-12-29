# pgmo
PostgreSQL Management Objects Library

A Go library of PostgreSQL management objects — the PostgreSQL counterpart of
[gosmo](https://github.com/radix29/gosmo) (SQL Server Management Objects in
Go). Pure Go, no CGO, over [pgx v5](https://github.com/jackc/pgx).

```
go get github.com/radix29/pgmo
```

> **Status: v0.1.0, the first release.** The API may still change before v1.0.
> What changed: [`RELEASE.md`](RELEASE.md) and [`CHANGELOG.md`](CHANGELOG.md).
> [pgMS](https://github.com/radix29/pgms), the terminal management tool, is
> built on pgmo.

## Supported PostgreSQL versions

**PostgreSQL 15 and later.** Features added after 15 are version-gated, not
assumed.

## What it covers

- **Server** — version and settings (`pg_settings`, `ALTER SYSTEM`), roles
  and their attributes and memberships, tablespaces, the connected role's
  capabilities, the server log, activity and statistics views.
- **Database** — create/alter/drop, owner, encoding and locale, connection
  limits, per-database settings, sizes, extensions, schemas, privileges and
  default privileges, comments.
- **Objects** — tables (partitioned, foreign, unlogged), columns, constraints
  (including exclusion), indexes of every access method, triggers, row-level
  security policies, extended statistics, views and materialized views,
  functions, procedures and aggregates (identified by signature), sequences,
  domains, enums, composite and range types, event triggers, foreign data
  wrappers, servers and user mappings, text search objects, collations.
- **Scripting** — a `Scripter` generating CREATE/ALTER/DROP DDL, whole-database
  scripts in dependency order, and `WithScript`, which collects the
  statements a write *would* run instead of running them.
- **Monitoring** — `pg_stat_activity`, locks and blocking, `pg_stat_*` and
  `pg_statio_*` views, `pg_stat_io`, `pg_stat_statements`, progress views,
  cancel and terminate.
- **EXPLAIN** — estimated and actual plans as parsed JSON.
- **Health reads** — every index's shape and use, tables against their autovacuum
  thresholds, foreign keys without an index, sequences against their columns, transaction
  ID ages, prepared transactions, `pg_hba.conf` rules, password kinds.
- **Maintenance** — VACUUM, ANALYZE, REINDEX, CLUSTER, REPACK, REFRESH MATERIALIZED
  VIEW, `amcheck` and `pgstattuple` reads.
- **Bulk** — COPY in and out.
- **Replication (read-only) and pg_cron jobs.**

Conventions follow gosmo's: every database method takes a `context.Context`
first and has one form; `XByName` reads the catalog while `XRef` is a
lookup-free handle; catalog state is exported fields; every `Create*` takes a
request value. Code that calls pgmo can be tested without a server through
`pgmotest`.

## Server log SQLSTATE parsing

`NewLogParser` takes SQLSTATE only from fields that identify it: `%e` in a
stderr `log_line_prefix`, or the explicit SQLSTATE column in CSV and JSON
logs. It keeps message text intact when stderr contains a prefix that merely
looks like a five-character SQLSTATE. PostgreSQL `log_error_verbosity` may
vary by session or during one file, so the parser does not infer codes from
stderr message text. As a result, a genuine SQLSTATE printed by VERBOSE in
stderr is left at the start of `Message` unless `%e` is also configured.

Use a `LogParser` with `LogFile.Read` as usual; no verbosity setting is
required. CSV and JSON continue to provide `LogEntry.SQLState` directly.

For example, with `LinePrefix: "%m [%p] "`, stderr text
`ERROR:  42P01: relation missing` produces an empty `SQLState` and keeps
`42P01: relation missing` as `Message`. With `LinePrefix: "%e %m [%p] "`,
the SQLSTATE comes from `%e`, and the message remains untouched even if it
starts with the same code.

## Documentation

| Document | |
| --- | --- |
| [`ARCHITECTURE.md`](ARCHITECTURE.md) | API map, feature map, errors, connection internals |
| [`diagram/`](diagram/) | The class map: `00-map.mmd` plus fifteen Mermaid class diagrams |
| [`CHANGELOG.md`](CHANGELOG.md) | Full history; [`RELEASE.md`](RELEASE.md) is the current release in brief |
| [`OPEN-THREADS.md`](OPEN-THREADS.md) | Work knowingly left undone |
| [`examples/README.md`](examples/README.md) | Planned runnable examples |
| [`CONTRIBUTING.md`](CONTRIBUTING.md) | How to contribute |

## Contributors

- [Claudio Ferrari](https://github.com/cferr72)

## License

pgmo is MIT licensed (see [`LICENSE`](LICENSE)).
