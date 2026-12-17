//go:build integration

package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// These tests need a PostgreSQL where ORBITPAY_DB_USER may create databases and roles (the
// compose stack's superuser, or the CI service). They never touch an existing database: each
// test creates its own scratch database, applies the real migrations, and connects as a login
// user that is a member of orbitpay_api, exactly as the API will. A missing setting fails the
// test: an integration test that silently skips proves nothing.
//
//	ORBITPAY_DB_PASSWORD=... go test -race -tags integration ./adapters/postgres/

type testDB struct {
	admin *pgxpool.Pool // the creating role, on the scratch database
	api   *pgxpool.Pool // a member of orbitpay_api, on the scratch database
	name  string
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func randomHex(t testing.TB, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func pool(t testing.TB, ctx context.Context, user, password, database string, maxConns int32) *pgxpool.Pool {
	t.Helper()
	host := env("ORBITPAY_DB_HOST", "127.0.0.1")
	sslmode := "disable"
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		sslmode = env("ORBITPAY_DB_SSLMODE", "verify-full")
	}
	port, err := strconv.ParseUint(env("ORBITPAY_DB_PORT", "5432"), 10, 16)
	if err != nil {
		t.Fatalf("ORBITPAY_DB_PORT: %v", err)
	}
	// The host goes into the parsed string: the driver builds its TLS settings at parse time, and
	// setting the host afterwards would leave a remote connection without TLS.
	cfg, err := pgxpool.ParseConfig(fmt.Sprintf("host=%s port=%d user=%s dbname=%s sslmode=%s", host, port, user, database, env("ORBITPAY_DB_SSLMODE", sslmode)))
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.Password = password
	cfg.MaxConns = maxConns
	p, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Ping(ctx); err != nil {
		p.Close()
		t.Fatalf("cannot connect as %s to %s: %v", user, database, err)
	}
	return p
}

func newTestDB(t *testing.T) *testDB {
	t.Helper()
	ctx := context.Background()
	password := os.Getenv("ORBITPAY_DB_PASSWORD")
	if password == "" {
		t.Fatal("set ORBITPAY_DB_PASSWORD (and optionally ORBITPAY_DB_HOST, _PORT, _USER): see the top of testdb_integration_test.go")
	}
	user := env("ORBITPAY_DB_USER", "orbitpay")

	boot := pool(t, ctx, user, password, "postgres", 1)
	defer boot.Close()
	dropStaleScratchDatabases(ctx, t, boot)
	suffix := randomHex(t, 6)
	name := "orbitpay_it_" + suffix
	login := "orbitpay_it_" + suffix
	loginPassword := randomHex(t, 16)
	if _, err := boot.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := pool(t, context.Background(), user, password, "postgres", 1)
		defer c.Close()
		_, _ = c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
		_, _ = c.Exec(context.Background(), "DROP ROLE IF EXISTS "+login)
	})

	admin := pool(t, ctx, user, password, name, 4)
	t.Cleanup(admin.Close)
	applyMigrations(t, ctx, admin)

	// The role expires: if the test is killed before its cleanup, nobody logs in as it for long.
	until := time.Now().UTC().Add(10 * time.Minute).Format("2006-01-02 15:04:05+00")
	if _, err := admin.Exec(ctx, fmt.Sprintf("CREATE ROLE %s LOGIN PASSWORD '%s' VALID UNTIL '%s' IN ROLE orbitpay_api", login, loginPassword, until)); err != nil {
		t.Fatal(err)
	}
	api := pool(t, ctx, login, loginPassword, name, 32)
	t.Cleanup(api.Close)
	return &testDB{admin: admin, api: api, name: name}
}

// applyMigrations applies db/migrations in order, one transaction per file, like the tool does.
func applyMigrations(t *testing.T, ctx context.Context, p *pgxpool.Pool) {
	t.Helper()
	dir := filepath.Join("..", "..", "db", "migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var files []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".up.sql") {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatal("no migrations found")
	}
	conn, err := p.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f)) //nolint:gosec // the repository's own migrations
		if err != nil {
			t.Fatal(err)
		}
		// With no arguments pgx sends the text as one simple query, which runs several
		// statements in one implicit transaction.
		if _, err := conn.Conn().Exec(ctx, string(b)); err != nil {
			t.Fatalf("migration %s: %v", f, err)
		}
	}
}

// queryOne runs a query on the admin pool and scans one row.
func (d *testDB) queryOne(t *testing.T, query string, args []any, dest ...any) {
	t.Helper()
	if err := d.admin.QueryRow(context.Background(), query, args...).Scan(dest...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

var _ = pgx.ErrNoRows

// dropStaleScratchDatabases removes scratch databases and roles that an earlier run left
// behind because it was killed before its cleanup. Only names made by this file, and only
// older than an hour, so a run in progress is never touched.
func dropStaleScratchDatabases(ctx context.Context, t *testing.T, boot *pgxpool.Pool) {
	t.Helper()
	rows, err := boot.Query(ctx, `
		SELECT d.datname FROM pg_database d
		WHERE d.datname ~ '^orbitpay_it_[0-9a-f]{12}$'
		  AND (pg_stat_file('base/' || d.oid || '/PG_VERSION', true)).modification < now() - interval '1 hour'`)
	if err != nil {
		t.Logf("not cleaning stale scratch databases: %v", err) // needs a superuser or pg_read_server_files
		return
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return
		}
		names = append(names, n)
	}
	rows.Close()
	for _, n := range names {
		_, _ = boot.Exec(ctx, "DROP DATABASE IF EXISTS "+n+" WITH (FORCE)")
		_, _ = boot.Exec(ctx, "DROP ROLE IF EXISTS "+n)
	}
}
