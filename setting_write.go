package pgmo

// setting_write.go changes the server's configuration: ALTER SYSTEM SET and
// RESET, which rewrite postgresql.auto.conf in the data directory, and
// pg_reload_conf, which tells the server to read its files again — the
// counterparts of gosmo's ConfigurationOption.SetValue and
// Server.Reconfigure. The reads are in setting.go. P6.8.
//
// ALTER SYSTEM changes nothing in effect: the value is in the file at once
// (FileSettings shows it) and is applied by the next reload, or for a
// parameter of ContextPostmaster by the next restart. So no write here
// mirrors onto a Setting: read it again after ReloadConfiguration.
//
// ALTER SYSTEM cannot run in a transaction block: under InTransaction it is
// refused before anything is sent (refuseInTx). It needs a superuser or
// ALTER SYSTEM granted on the parameter (Setting.CanAlterSystem), and from
// 17 allow_alter_system on.
//
// SetLocal is the other way round: one transaction's own value, so it runs
// only under InTransaction.

import (
	"context"
	"fmt"
	"time"

	"github.com/radix29/pgmo/pgsql"
)

// AlterSystemSet writes the parameter's value into postgresql.auto.conf:
// ALTER SYSTEM SET name = 'value'[, …]. Each value is a string literal the
// server parses as the parameter's type ('64MB', 'on'), and checks before it
// writes anything; several set a list parameter one element each
// (search_path: "$user", public), as Values splits a read one, so a Setting
// is written back with AlterSystemSet(ctx, st.Values()...).
//
// An empty name in a preload library list or unix_socket_directories is
// refused with ErrInvalidRequest: the server would store it, and then not
// start, or refuse every new session. AlterSystemReset removes the setting.
//
// The value takes effect at the next ReloadConfiguration, or restart for
// ContextPostmaster; nothing is mirrored onto the handle.
func (st *Setting) AlterSystemSet(ctx context.Context, values ...string) error {
	if st.Name == "" {
		return invalidf("pgmo: alter system set: no parameter name")
	}
	op := "alter system set " + pgsql.QuoteIdent(st.Name)
	if len(values) == 0 {
		return invalidf("pgmo: %s: no value; AlterSystemReset removes one", op)
	}
	if err := checkFileList(st.Name, values); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	if err := refuseInTx(ctx, st.server, op); err != nil {
		return err
	}
	if _, err := st.server.exec(ctx, "ALTER SYSTEM SET "+parameterAssignment(st.Name, values)); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

// AlterSystemReset removes the parameter's line from postgresql.auto.conf
// (ALTER SYSTEM RESET name), so postgresql.conf's value, or the built-in
// one, applies from the next reload. Removing one that is not there
// succeeds.
//
// A parameter of ContextPostmaster whose PendingRestart a reload set stays
// pending after the reset until a restart (the server compares only the
// lines in the files); writing its running value back with AlterSystemSet
// and reloading before the reset clears it.
func (st *Setting) AlterSystemReset(ctx context.Context) error {
	if st.Name == "" {
		return invalidf("pgmo: alter system reset: no parameter name")
	}
	op := "alter system reset " + pgsql.QuoteIdent(st.Name)
	if err := refuseInTx(ctx, st.server, op); err != nil {
		return err
	}
	if _, err := st.server.exec(ctx, "ALTER SYSTEM RESET "+pgsql.QuoteIdent(st.Name)); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

// AlterSystemResetAll empties postgresql.auto.conf (ALTER SYSTEM RESET
// ALL): every value ALTER SYSTEM ever wrote, by anyone — often
// shared_preload_libraries and the like a packaging or an operator set
// there — goes at the next reload or restart. Only a superuser may.
func (s *Server) AlterSystemResetAll(ctx context.Context) error {
	const op = "alter system reset all"
	if err := refuseInTx(ctx, s, op); err != nil {
		return err
	}
	if _, err := s.exec(ctx, "ALTER SYSTEM RESET ALL"); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

// SetLocal sets the parameter for the rest of the transaction ctx carries:
// SET LOCAL name = 'value'[, …], values as AlterSystemSet takes them. The
// session has its own value again when the transaction ends, committed or
// not, so a pooled session is handed back as it was.
//
// Outside InTransaction it is refused with ErrInvalidRequest: the server
// would only warn, and set nothing. Nothing is mirrored onto the handle.
func (st *Setting) SetLocal(ctx context.Context, values ...string) error {
	if st.Name == "" {
		return invalidf("pgmo: set local: no parameter name")
	}
	op := "set local " + pgsql.QuoteIdent(st.Name)
	if len(values) == 0 {
		return invalidf("pgmo: %s: no value", op)
	}
	if txFrom(ctx, st.server) == nil {
		return invalidf("pgmo: %s: only inside InTransaction, whose transaction it lasts for", op)
	}
	if _, err := st.server.exec(ctx, "SET LOCAL "+parameterAssignment(st.Name, values)); err != nil {
		return fmt.Errorf("pgmo: %s: %w", op, err)
	}
	return nil
}

const reloadConfigurationStmt = `SELECT pg_catalog.pg_reload_conf()`

// ReloadConfiguration tells the server to read its configuration files
// again (pg_reload_conf, SIGHUP to the postmaster), which applies every
// changed parameter not of ContextPostmaster or ContextInternal and sets
// PendingRestart on a changed one of ContextPostmaster. It reports whether
// the signal was sent. The server reloads once the signal arrives, not
// necessarily when the call returns, and each session applies the new values
// when it next goes idle; a bad line is logged, and FileSettings shows it.
//
// Only a superuser may, unless EXECUTE on the function was granted
// (IsPermissionDenied otherwise; CanReloadConfiguration asks first). Under WithScript the statement is captured
// and it reports false.
func (s *Server) ReloadConfiguration(ctx context.Context) (bool, error) {
	return s.signalBackend(ctx, "reload the configuration", reloadConfigurationStmt)
}

// canReloadConfigurationQuery asks for the privilege; any role may read it.
const canReloadConfigurationQuery = `SELECT pg_catalog.has_function_privilege('pg_catalog.pg_reload_conf()', 'EXECUTE')`

// CanReloadConfiguration reports whether the connected role may call
// ReloadConfiguration: a superuser, or a role granted EXECUTE on
// pg_reload_conf. ALTER SYSTEM granted on a parameter
// (Setting.CanAlterSystem) does not carry it: such a role writes
// postgresql.auto.conf, and the value waits for another's reload.
func (s *Server) CanReloadConfiguration(ctx context.Context) (bool, error) {
	var can bool
	if err := queryRowScan(ctx, s.on(ctx), canReloadConfigurationQuery, nil, &can); err != nil {
		return false, fmt.Errorf("pgmo: read the privilege to reload the configuration: %w", err)
	}
	return can, nil
}

// configLoadTimeQuery reads when this session last read the configuration
// files: at its start (the postmaster's last load, inherited) or at the last
// reload it took.
const configLoadTimeQuery = `SELECT pg_catalog.pg_conf_load_time()`

// ConfigLoadTime reads pg_conf_load_time(): when the session the read runs on
// last read the configuration files — the postmaster's last load for a
// session started since, or the moment the session took the last reload.
// Sessions differ: each takes a reload when it next goes idle. ServerInfo's
// ConfigLoadTime is the same value, read with the rest of Info.
func (s *Server) ConfigLoadTime(ctx context.Context) (time.Time, error) {
	var t time.Time
	if err := queryRowScan(ctx, s.on(ctx), configLoadTimeQuery, nil, &t); err != nil {
		return time.Time{}, fmt.Errorf("pgmo: read configuration load time: %w", err)
	}
	return t, nil
}

// configReloadPoll is how often ReloadConfigurationAndWait reads the load
// time while it waits.
const configReloadPoll = 20 * time.Millisecond

// ReloadConfigurationAndWait is ReloadConfiguration, then waits up to
// timeout for the reload to take effect: pg_reload_conf only signals the
// postmaster, which reads the files and then signals every session, so a read
// right after ReloadConfiguration can still see the old values (and no
// PendingRestart). It reads ConfigLoadTime before the signal and polls it
// until a session reports a later one — that session took the reload, or
// started after the postmaster did, which signalled the others with it.
//
// It reports whether the reload was seen to take effect: false with no error
// when timeout passed first (the signal was sent), or when the signal was
// not (pg_reload_conf returned false). A ctx ending while it waits is an
// error, the signal sent all the same. Under WithScript the reload is only
// captured, nothing is read, and it reports false. The privileges are
// ReloadConfiguration's.
func (s *Server) ReloadConfigurationAndWait(ctx context.Context, timeout time.Duration) (bool, error) {
	const op = "reload the configuration and wait"
	if timeout < 0 {
		return false, invalidf("pgmo: %s: the timeout %v is negative", op, timeout)
	}
	if Scripting(ctx) {
		return s.ReloadConfiguration(ctx)
	}
	before, err := s.ConfigLoadTime(ctx)
	if err != nil {
		return false, err
	}
	sent, err := s.ReloadConfiguration(ctx)
	if err != nil || !sent {
		return false, err
	}
	deadline := time.Now().Add(timeout)
	for {
		now, err := s.ConfigLoadTime(ctx)
		if err != nil {
			return false, err
		}
		if now.After(before) {
			return true, nil
		}
		wait := min(configReloadPoll, time.Until(deadline))
		if wait <= 0 {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, fmt.Errorf("pgmo: %s: %w", op, ctx.Err())
		case <-time.After(wait):
		}
	}
}
