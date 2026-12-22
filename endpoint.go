package pgmo

import (
	"context"
	"crypto/tls"
	"net"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Endpoint is one server a connection can reach: a host as
// ConnectionOptions.Host names it (a name, an IP address or a socket
// directory) and its port. A host name is not resolved further: one with
// several addresses is one Endpoint.
type Endpoint struct {
	Host string
	Port int
}

// Endpoint is the server the connection is on: of the several a multi-host
// connection names, the one that answered Connect. Every connection the
// Server opens afterwards — its own pool's, another database's, OpenSession's
// — tries that one only, so a Server never reads two servers; following a
// failover takes a new Connect.
//
// NewServer pins nothing. Its Endpoint is the only one its pool or *pgx.Conn
// is configured with, and the zero Endpoint when there are several or the
// Querier is anything else.
func (s *Server) Endpoint() Endpoint { return s.endpoint }

// PinnedTo is o reaching ep alone, for another connection to the server a
// multi-host connection is on (Server.Endpoint): Connect with it, or give it
// to a client tool. o is returned as it is when ep is already the only
// server it names.
//
// Password is set when o has none and ep's own password file entry is not
// what o resolves to: a multi-host connection looks the file up for its first
// host, and that is the password ep accepted.
//
// It fails as Connect does when o does not resolve.
func (o ConnectionOptions) PinnedTo(ep Endpoint) (ConnectionOptions, error) {
	cfg, err := o.poolConfig()
	if err != nil {
		return o, err
	}
	if only, ok := onlyEndpoint(&cfg.ConnConfig.Config); ok && only == ep {
		return o, nil
	}
	password := cfg.ConnConfig.Password
	o.Host, o.Port = ep.Host, ep.Port
	if cfg, err = o.poolConfig(); err != nil {
		return o, err
	}
	if cfg.ConnConfig.Password != password {
		o.Password = password
	}
	return o, nil
}

// endpoints is every distinct Endpoint c dials, in order. pgx lists a host
// twice when its sslmode has a second try (prefer, allow).
func endpoints(c *pgconn.Config) []Endpoint {
	eps := []Endpoint{{c.Host, int(c.Port)}}
	seen := map[Endpoint]bool{eps[0]: true}
	for _, f := range c.Fallbacks {
		if ep := (Endpoint{f.Host, int(f.Port)}); !seen[ep] {
			seen[ep] = true
			eps = append(eps, ep)
		}
	}
	return eps
}

// onlyEndpoint is the one Endpoint c dials; false when there are several.
func onlyEndpoint(c *pgconn.Config) (Endpoint, bool) {
	eps := endpoints(c)
	if len(eps) > 1 {
		return Endpoint{}, false
	}
	return eps[0], true
}

// querierEndpoint is Server.Endpoint for a Querier given to NewServer.
func querierEndpoint(q Querier) Endpoint {
	var ep Endpoint
	switch q := q.(type) {
	case *pgxpool.Pool:
		ep, _ = onlyEndpoint(&q.Config().ConnConfig.Config)
	case *pgx.Conn:
		ep, _ = onlyEndpoint(&q.Config().Config)
	}
	return ep
}

// answeringEndpoint is which of cc's Endpoints accepts a connection, found by
// making one and closing it: pgx tries them in order, target_session_attrs
// included, but does not say which it settled on.
//
// pgx dials one address at a time, so the last one dialled is the one that
// answered; the lookups made on the way say which host it belongs to. Two
// hosts can share an address, and then a TLS session's server name decides:
// a certificate may be good for one name only.
func answeringEndpoint(ctx context.Context, cc *pgx.ConnConfig) (Endpoint, error) {
	cc = cc.Copy()
	addrs := map[string][]string{} // by host
	lookup, dial := cc.LookupFunc, cc.DialFunc
	cc.LookupFunc = func(ctx context.Context, host string) ([]string, error) {
		ips, err := lookup(ctx, host)
		addrs[host] = ips
		return ips, err
	}
	var dialled string
	cc.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialled = addr
		return dial(ctx, network, addr)
	}
	conn, err := pgx.ConnectConfig(ctx, cc)
	if err != nil {
		return Endpoint{}, err
	}
	serverName := ""
	if tc, ok := conn.PgConn().Conn().(*tls.Conn); ok {
		serverName = tc.ConnectionState().ServerName
	}
	_ = conn.Close(ctx)

	var found []Endpoint
	for _, ep := range endpoints(&cc.Config) {
		hosts := addrs[ep.Host]
		if hosts == nil { // a socket directory, which is not looked up
			hosts = []string{ep.Host}
		}
		for _, h := range hosts {
			if _, addr := pgconn.NetworkAddress(h, uint16(ep.Port)); addr == dialled {
				if ep.Host == serverName {
					return ep, nil
				}
				found = append(found, ep)
				break
			}
		}
	}
	if len(found) == 0 {
		return Endpoint{}, invalidf("connected to %s, which is none of the hosts given", dialled)
	}
	return found[0], nil
}
