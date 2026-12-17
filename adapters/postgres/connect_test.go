package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func settings(host string) ConnSettings {
	return ConnSettings{Host: host, Port: 5432, User: "u", Password: "p", Database: "d"}
}

func TestPoolConfigDefaultsToTLSForRemoteHosts(t *testing.T) {
	for host, wantTLS := range map[string]bool{
		"127.0.0.1": false, "localhost": false, "::1": false,
		"db.example.org": true, "localhost.example.org": true, "10.0.0.5": true,
	} {
		cfg, err := NewPoolConfig(settings(host))
		if err != nil {
			t.Errorf("%s: %v", host, err)
			continue
		}
		tc := cfg.ConnConfig.TLSConfig
		if (tc != nil) != wantTLS {
			t.Errorf("%s: TLS configured = %v; want %v", host, tc != nil, wantTLS)
		}
		if tc != nil && (tc.InsecureSkipVerify || tc.ServerName != host) {
			t.Errorf("%s: certificate not verified for the host (skip=%v, server name %q)", host, tc.InsecureSkipVerify, tc.ServerName)
		}
		if len(cfg.ConnConfig.Fallbacks) != 0 {
			t.Errorf("%s: %d fallback configs: a failed TLS handshake must not fall back to plaintext", host, len(cfg.ConnConfig.Fallbacks))
		}
	}
	s := settings("127.0.0.1")
	s.SSLMode = "verify-full"
	if cfg, err := NewPoolConfig(s); err != nil || cfg.ConnConfig.TLSConfig == nil {
		t.Errorf("loopback with verify-full: %v, TLS %v", err, cfg != nil && cfg.ConnConfig.TLSConfig != nil)
	}
}

func TestPoolConfigSettings(t *testing.T) {
	cfg, err := NewPoolConfig(ConnSettings{Host: "10.0.0.5", Port: 6543, User: "owner", Password: "s3cret", Database: "pay", MaxConns: 7})
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.ConnConfig
	if c.Host != "10.0.0.5" || c.Port != 6543 || c.User != "owner" || c.Database != "pay" || c.Password != "s3cret" || cfg.MaxConns != 7 {
		t.Errorf("config = %+v max %d", c, cfg.MaxConns)
	}
	if def, _ := NewPoolConfig(settings("127.0.0.1")); def.MaxConns != 4 {
		t.Errorf("default MaxConns = %d", def.MaxConns)
	}
}

func TestPoolConfigRefusals(t *testing.T) {
	for name, s := range map[string]ConnSettings{
		"no host":         {Port: 5432, User: "u", Password: "p", Database: "d"},
		"no port":         {Host: "h", User: "u", Password: "p", Database: "d"},
		"no user":         {Host: "h", Port: 5432, Password: "p", Database: "d"},
		"no database":     {Host: "h", Port: 5432, User: "u", Password: "p"},
		"no password":     {Host: "h", Port: 5432, User: "u", Database: "d"},
		"unknown sslmode": {Host: "h", Port: 5432, User: "u", Password: "p", Database: "d", SSLMode: "sometimes"},
	} {
		if cfg, err := NewPoolConfig(s); err == nil || cfg != nil {
			t.Errorf("%s: want an error, got %v", name, err)
		}
	}
}

// Values with spaces, quotes and backslashes arrive intact, and cannot add or change another
// keyword of the connection string.
func TestPoolConfigValuesAreQuoted(t *testing.T) {
	cfg, err := NewPoolConfig(ConnSettings{
		Host: "db.example.org sslmode=disable", Port: 5432, User: `o'wner\x`, Password: "p", Database: "n dbname=other",
	})
	if err != nil {
		t.Fatalf("a quoted value was refused: %v", err)
	}
	c := cfg.ConnConfig
	if c.Host != "db.example.org sslmode=disable" || c.User != `o'wner\x` || c.Database != "n dbname=other" || c.TLSConfig == nil {
		t.Errorf("a value changed the connection: host %q user %q db %q tls %v", c.Host, c.User, c.Database, c.TLSConfig != nil)
	}
}

func TestScrubKeepsThePasswordOut(t *testing.T) {
	err := scrub(errors.New("failed to connect: password=hunter2 rejected, hunter2"), "hunter2")
	if strings.Contains(err.Error(), "hunter2") || !strings.Contains(err.Error(), "failed to connect") {
		t.Errorf("scrub = %q", err)
	}
}

// The scrubbed error still answers errors.Is and errors.As for what the driver returned.
func TestScrubKeepsTheErrorChain(t *testing.T) {
	err := fmt.Errorf("connect: %w", context.Canceled)
	got := scrub(err, "hunter2")
	if !errors.Is(got, context.Canceled) {
		t.Errorf("errors.Is lost the cause: %v", got)
	}
}
