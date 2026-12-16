# Replication integration lab

This disposable Compose lab exercises pgmo's physical and logical replication
read APIs against PostgreSQL 15–18. It complements the single-server livedb
tests with a primary, physical standby and optional cascading standby. The Go
checks import the pgmo source in this checkout; no database connection string
or reusable credential is stored in the repository.

## Requirements

- Docker Engine with Compose v2.
- Linux or macOS host (the runner uses Bash and POSIX file locking).
- Go 1.27.4, matching the project toolchain.
- Python 3.10+ and Bash.
- PostgreSQL image tags `15.20`, `16.13`, `17.10`, and `18.7` for the full
  matrix. These exact tags are maintained in `scripts/lab.py`; Docker pulls
  missing images.

## Run

From this directory, validate one version (defaults to PostgreSQL 18.7):

```sh
./lab.sh validate 15.20
```

Run all four pinned versions and clean up after each:

```sh
./lab.sh matrix
```

The runner creates and tears down the topology around every validation,
including failures, timeouts, SIGINT and SIGTERM. It reports each API
scenario and returns nonzero if any check fails. `./lab.sh down` is safe to
rerun after a forced termination. Validation ends by promoting the standby
before cleanup.
The Go checks include pgmo's livedb logical replication test, which validates
publication, subscription, table, worker and statistics APIs against a real
logical subscription.

## Coverage

- Primary and standby recovery status, WAL sender/receiver and slot APIs.
- Logical decoding slot and sender plus pgmo's publication/subscription APIs.
- Asynchronous and synchronous (`remote_apply`) streaming.
- Cascading standby receiver state.
- `pg_monitor` sees valid WAL sender lag measurements after WAL activity;
  bounded polling avoids assuming a particular sample time or duration.
- Restricted-role visibility and masked sender fields, including invalid lag
  flags.
- Standby disconnect, retained physical slot, reconnect and promotion.

The lab binds only to `127.0.0.1` on ports 55418–55420 by default and uses a
project-scoped Compose bridge network. Set `PRIMARY_PORT`, `STANDBY_PORT` and
`CASCADE_PORT` to distinct available ports to avoid a local collision. The
runner rejects overlapping invocations that would share the Compose project
or ports. It creates random credentials in mode-0600 ignored files with
lab-specific names; pre-existing unowned files are left untouched and cause a
clear refusal. Cleanup removes only the `pgmo-replication-lab` project, its
named volumes and generated credential files. `matrix` cleans up after every
version, including failures. Do not run `docker system prune` for lab cleanup.
