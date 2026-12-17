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

// openPostgres connects as the database owner. The settings are the ones scripts/migrate.sh uses;
// the password never goes through a connection string.
func openPostgres(ctx context.Context, getenv func(string) string) (access.Writer, func(), error) {
	def := func(k, v string) string {
		if s := getenv(k); s != "" {
			return s
		}
		return v
	}
	password := getenv("ORBITPAY_DB_PASSWORD")
	if password == "" {
		return nil, nil, errors.New("set ORBITPAY_DB_PASSWORD")
	}
	host := def("ORBITPAY_DB_HOST", "127.0.0.1")
	sslmode := "disable"
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		sslmode = "verify-full"
	}
	port, err := strconv.ParseUint(def("ORBITPAY_DB_PORT", "5432"), 10, 16)
	if err != nil {
		return nil, nil, errors.New("ORBITPAY_DB_PORT is not a port")
	}
	cfg, err := pgxpool.ParseConfig("sslmode=" + def("ORBITPAY_DB_SSLMODE", sslmode))
	if err != nil {
		return nil, nil, errors.New("ORBITPAY_DB_SSLMODE is not valid")
	}
	cfg.ConnConfig.Host = host
	cfg.ConnConfig.Port = uint16(port)
	cfg.ConnConfig.User = def("ORBITPAY_DB_USER", "orbitpay")
	cfg.ConnConfig.Password = password
	cfg.ConnConfig.Database = def("ORBITPAY_DB_NAME", "orbitpay")
	cfg.MaxConns = 1
	cfg.ConnConfig.ConnectTimeout = 10 * time.Second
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

// scrub keeps the password out of an error, in case a driver ever repeats its configuration.
func scrub(err error, secret string) error {
	return fmt.Errorf("%s", strings.ReplaceAll(err.Error(), secret, "[redacted]"))
}
