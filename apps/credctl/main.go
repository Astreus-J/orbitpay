package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strconv"
	"syscall"

	"github.com/Astreus-J/orbitpay/adapters/postgres"
	"github.com/Astreus-J/orbitpay/services/access"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], productionDeps(), os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// openPostgres connects as the database owner.
func openPostgres(ctx context.Context, getenv func(string) string) (access.Writer, func(), error) {
	settings, err := settingsFromEnv(getenv)
	if err != nil {
		return nil, nil, err
	}
	settings.MaxConns = 1
	pool, err := postgres.Open(ctx, settings)
	if err != nil {
		return nil, nil, err
	}
	store, err := postgres.NewCredentialStore(pool)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	return store, pool.Close, nil
}

// settingsFromEnv reads the connection settings, the same ones scripts/migrate.sh uses. TLS is off
// only for a loopback host, and ORBITPAY_DB_SSLMODE can change it either way.
func settingsFromEnv(getenv func(string) string) (postgres.ConnSettings, error) {
	def := func(k, v string) string {
		if s := getenv(k); s != "" {
			return s
		}
		return v
	}
	password := getenv("ORBITPAY_DB_PASSWORD")
	if password == "" {
		return postgres.ConnSettings{}, errors.New("set ORBITPAY_DB_PASSWORD")
	}
	port, err := strconv.ParseUint(def("ORBITPAY_DB_PORT", "5432"), 10, 16)
	if err != nil {
		return postgres.ConnSettings{}, errors.New("ORBITPAY_DB_PORT is not a port")
	}
	return postgres.ConnSettings{
		Host:     def("ORBITPAY_DB_HOST", "127.0.0.1"),
		Port:     uint16(port),
		User:     def("ORBITPAY_DB_USER", "orbitpay"),
		Password: password,
		Database: def("ORBITPAY_DB_NAME", "orbitpay"),
		SSLMode:  getenv("ORBITPAY_DB_SSLMODE"),
	}, nil
}
