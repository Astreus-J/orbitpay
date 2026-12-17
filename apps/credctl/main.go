package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Astreus-J/orbitpay/adapters/postgres"
	"github.com/Astreus-J/orbitpay/services/access"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], productionDeps(), os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// openPostgres connects as the database owner, with the settings poolConfig builds.
func openPostgres(ctx context.Context, getenv func(string) string) (access.Writer, func(), error) {
	cfg, err := poolConfig(getenv)
	if err != nil {
		return nil, nil, err
	}
	password := cfg.ConnConfig.Password
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, nil, scrub(err, password)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, nil, scrub(err, password)
	}
	store, err := postgres.NewCredentialStore(pool)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	return store, pool.Close, nil
}

// poolConfig reads the connection settings, the same ones scripts/migrate.sh uses. The password
// never goes through a connection string. TLS is off only for a loopback host, and
// ORBITPAY_DB_SSLMODE can change it either way.
func poolConfig(getenv func(string) string) (*pgxpool.Config, error) {
	def := func(k, v string) string {
		if s := getenv(k); s != "" {
			return s
		}
		return v
	}
	password := getenv("ORBITPAY_DB_PASSWORD")
	if password == "" {
		return nil, errors.New("set ORBITPAY_DB_PASSWORD")
	}
	host := def("ORBITPAY_DB_HOST", "127.0.0.1")
	sslmode := "disable"
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		sslmode = "verify-full"
	}
	port, err := strconv.ParseUint(def("ORBITPAY_DB_PORT", "5432"), 10, 16)
	if err != nil {
		return nil, errors.New("ORBITPAY_DB_PORT is not a port")
	}
	// The host must be in the string that is parsed: the driver builds its TLS settings from it
	// at parse time, and setting the host afterwards would leave a remote connection without TLS.
	// The password is not part of the string; it is set below.
	dsn := fmt.Sprintf("host=%s port=%d user=%s dbname=%s sslmode=%s",
		quote(host), port, quote(def("ORBITPAY_DB_USER", "orbitpay")), quote(def("ORBITPAY_DB_NAME", "orbitpay")),
		quote(def("ORBITPAY_DB_SSLMODE", sslmode)))
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		// The error names the offending keyword and may quote the string: say only what is wrong.
		return nil, errors.New("the ORBITPAY_DB_* settings are not valid (check ORBITPAY_DB_HOST and ORBITPAY_DB_SSLMODE)")
	}
	cfg.ConnConfig.Password = password
	cfg.MaxConns = 1
	cfg.ConnConfig.ConnectTimeout = 10 * time.Second
	return cfg, nil
}

// quote makes a value safe inside a libpq keyword/value connection string.
func quote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// scrub keeps the password out of an error, in case a driver ever repeats its configuration.
func scrub(err error, secret string) error {
	return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), secret, "[redacted]"))
}
