# Changelog

All notable changes to pgmo are documented here, newest first — this is the
history. `RELEASE.md` carries the current release only, as a short summary of
the entry below it.

## v0.1.0

The first release: PostgreSQL management objects in Go, the counterpart of
gosmo. Pure Go (no CGO) over pgx v5, for **PostgreSQL 15 and later**, with
newer features gated on the server (or extension) version.

### Added

**Connecting**

- `Connect` with `ConnectionOptions` (libpq parameters, service files, `.pgpass`, `PG*`) and `NewServer` over an existing pool; `ParseConnectionString` and `ConnectionString` convert between text and fields.
- Lazy, capped per-database connection pools, since PostgreSQL has no `USE`.
- Sessions with notice handlers, `LISTEN` notifications and query cancel.
- Reads are retried on transient errors, writes never; `InTransaction` carries a transaction in the context.

**Server and security**

- Server information, the connected role's capabilities, settings (`pg_settings`, `ALTER SYSTEM`, per-role and per-database), tablespaces.
- Roles, memberships, passwords sent as SCRAM verifiers, privileges, default privileges, `DROP OWNED`/`REASSIGN OWNED` and row-level security policies.

**Databases and objects**

- Create, alter and drop databases; schemas, sizes, dependencies and object search.
- Tables, columns, constraints, indexes of every access method, triggers, event triggers, rules and extended statistics.
- Views, materialized views, sequences, domains, enum, composite and range types.
- Functions, procedures and aggregates identified by signature; languages, casts, operators and classes, collations, conversions, transforms and text search.
- Extensions, foreign data wrappers, servers, user mappings and foreign tables.
- Catalog snapshots and name-only reads for completion.
- Listings take an `ObjectFilter` that is applied in the query.

**Scripting**

- `Scripter` for CREATE, ALTER, DROP and DML templates of single objects; whole-database scripts in dependency order; server-level objects through `ServerScripter`.
- `WithScript` collects the statements a write would run; secrets are masked unless `WithScriptSecrets` is set.

**Operations**

- Sessions, locks, blocking tree, wait events, cancel and terminate.
- Cumulative, I/O, relation and progress statistics; `pg_stat_statements`.
- Server log reading and parsing (stderr, CSV, JSON) and deadlock reports.
- Estimated and actual `EXPLAIN` plans as parsed JSON.
- VACUUM, ANALYZE, REINDEX, CLUSTER, REPACK (19), materialized view refresh, `amcheck` and `pgstattuple`.
- Health reads: index use, autovacuum thresholds, unindexed foreign keys, sequence exhaustion, transaction ID age, prepared transactions, `pg_hba.conf` rules, password kinds.
- COPY in and out.
- Physical and logical replication (read-only) and pg_cron jobs.

**Packages and documents**

- `pgsql`: identifier and literal quoting, a lexer and comment safety, standard library only.
- `pgmotest`: a scripted fake for testing code that calls pgmo without a server.
- `version`: pgmo's own version, resolved from the build.
- Class diagrams in `diagram/`.

### Known limits

- No runnable examples yet (`examples/README.md` lists the plan).
- The standby side of replication and managed services are not tested against a live server.
- Other work left undone is in `OPEN-THREADS.md`.
