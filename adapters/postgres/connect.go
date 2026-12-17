package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ConnSettings are the parts of a PostgreSQL connection. The password is kept apart from the
// rest and never goes through a connection string.
type ConnSettings struct {
	Host     string
	Port     uint16
	User     string
	Password string
	Database string
	// SSLMode is a libpq sslmode. Empty means DefaultSSLMode(Host).
	SSLMode  string
	MaxConns int32
}

// DefaultSSLMode is "disable" for a loopback host and "verify-full" for any other: a connection
// that leaves the machine is encrypted and the server's certificate is checked against its name.
func DefaultSSLMode(host string) string {
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return "disable"
	}
	return "verify-full"
}

// NewPoolConfig builds the pool configuration for the settings.
//
// The host goes into the string that is parsed: the driver derives its TLS settings from it at
// parse time, so setting the host afterwards would leave a remote connection without TLS. Values
// are quoted so none of them can add or change another keyword. A failed handshake does not
// fall back to plaintext (verify-full has no fallback).
func NewPoolConfig(s ConnSettings) (*pgxpool.Config, error) {
	switch {
	case s.Host == "" || s.User == "" || s.Database == "" || s.Port == 0:
		return nil, errors.New("postgres: host, port, user and database are required")
	case s.Password == "":
		return nil, errors.New("postgres: a password is required")
	}
	mode := s.SSLMode
	if mode == "" {
		mode = DefaultSSLMode(s.Host)
	}
	dsn := fmt.Sprintf("host=%s port=%d user=%s dbname=%s sslmode=%s",
		quote(s.Host), s.Port, quote(s.User), quote(s.Database), quote(mode))
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		// The driver's error may quote the string: say only what is wrong.
		return nil, errors.New("postgres: the connection settings are not valid (check the host and the sslmode)")
	}
	cfg.ConnConfig.Password = s.Password
	cfg.ConnConfig.ConnectTimeout = 10 * time.Second
	cfg.MaxConns = s.MaxConns
	if cfg.MaxConns == 0 {
		cfg.MaxConns = 4
	}
	return cfg, nil
}

// Open creates the pool and proves it can reach the database. Errors never contain the password.
func Open(ctx context.Context, s ConnSettings) (*pgxpool.Pool, error) {
	cfg, err := NewPoolConfig(s)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, scrub(err, s.Password)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, scrub(err, s.Password)
	}
	return pool, nil
}

// apiNeeds is what the API's login must be able to do, from the grants of the migrations. A login
// that lacks one passes no request; it is better found at start-up than as a 503 on every call.
var apiNeeds = []struct{ table, privilege string }{
	{"access_credentials", "SELECT"},
	{"core_payment_intents", "SELECT"},
	{"core_payment_intents", "INSERT"},
	{"core_idempotency_keys", "SELECT"},
	{"core_idempotency_keys", "INSERT"},
	{"core_audit_events", "INSERT"},
}

// CheckAPIRole fails unless the pool's login is what the API process must run as: a member of
// orbitpay_api that uses its privileges, not a superuser, without write access to the
// credentials, and able to do what the API does. It is the start-up check that the database, not
// only the Go code, limits what a compromised API can do.
func CheckAPIRole(ctx context.Context, pool *pgxpool.Pool) error {
	var inherits, super, writes bool
	err := pool.QueryRow(ctx, `
		SELECT pg_has_role(current_user, 'orbitpay_api', 'usage'),
		       (SELECT rolsuper FROM pg_roles WHERE rolname = current_user),
		       has_table_privilege(current_user, 'access_credentials', 'INSERT')
		    OR has_table_privilege(current_user, 'access_credentials', 'UPDATE')
		    OR has_table_privilege(current_user, 'access_credentials', 'DELETE')
		    OR has_table_privilege(current_user, 'access_credentials', 'TRUNCATE')`).Scan(&inherits, &super, &writes)
	if err != nil {
		return fmt.Errorf("postgres: checking the API role: %w", err)
	}
	switch {
	case !inherits:
		return errors.New("postgres: the API must connect as a member of orbitpay_api that inherits its privileges (not NOINHERIT)")
	case super:
		return errors.New("postgres: the API must not connect as a superuser")
	case writes:
		return errors.New("postgres: the API's role can write credentials: it must connect as a plain member of orbitpay_api, not as the owner of the schema")
	}
	for _, n := range apiNeeds {
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT has_table_privilege(current_user, $1, $2)`, n.table, n.privilege).Scan(&ok); err != nil {
			return fmt.Errorf("postgres: checking the API role: %w", err)
		}
		if !ok {
			return fmt.Errorf("postgres: the API's role cannot %s %s: has the schema been migrated?", n.privilege, n.table)
		}
	}
	return nil
}

// quote makes a value safe inside a libpq keyword/value connection string.
func quote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// scrub keeps the password out of an error, in case a driver ever repeats its configuration. The
// error keeps its chain: errors.Is and errors.As still see what the driver returned.
func scrub(err error, secret string) error {
	return &scrubbed{msg: strings.ReplaceAll(err.Error(), secret, "[redacted]"), err: err}
}

type scrubbed struct {
	msg string
	err error
}

func (e *scrubbed) Error() string { return e.msg }
func (e *scrubbed) Unwrap() error { return e.err }
