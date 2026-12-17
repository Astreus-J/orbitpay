package main

import (
	"errors"
	"strings"
	"testing"
)

func env(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }

func TestPoolConfigDefaultsToTLSForRemoteHosts(t *testing.T) {
	for name, c := range map[string]struct {
		env     map[string]string
		wantTLS bool
	}{
		"loopback ip":            {map[string]string{"ORBITPAY_DB_PASSWORD": "p"}, false},
		"localhost":              {map[string]string{"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_HOST": "localhost"}, false},
		"ipv6 loopback":          {map[string]string{"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_HOST": "::1"}, false},
		"remote host":            {map[string]string{"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_HOST": "db.example.org"}, true},
		"remote, lookalike host": {map[string]string{"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_HOST": "localhost.example.org"}, true},
		"loopback, forced TLS":   {map[string]string{"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_SSLMODE": "verify-full"}, true},
	} {
		cfg, err := poolConfig(env(c.env))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got := cfg.ConnConfig.TLSConfig != nil; got != c.wantTLS {
			t.Errorf("%s: TLS configured = %v; want %v", name, got, c.wantTLS)
		}
		if tc := cfg.ConnConfig.TLSConfig; c.wantTLS && tc != nil {
			// verify-full: the certificate is verified and checked against the host name.
			if tc.InsecureSkipVerify || tc.ServerName != cfg.ConnConfig.Host {
				t.Errorf("%s: certificate not verified for the host (skip=%v, server name %q, host %q)", name, tc.InsecureSkipVerify, tc.ServerName, cfg.ConnConfig.Host)
			}
		}
		if len(cfg.ConnConfig.Fallbacks) != 0 {
			t.Errorf("%s: %d fallback configs: a failed TLS handshake must not fall back to plaintext", name, len(cfg.ConnConfig.Fallbacks))
		}
	}
}

func TestPoolConfigSettings(t *testing.T) {
	cfg, err := poolConfig(env(map[string]string{
		"ORBITPAY_DB_PASSWORD": "s3cret", "ORBITPAY_DB_HOST": "10.0.0.5", "ORBITPAY_DB_PORT": "6543",
		"ORBITPAY_DB_USER": "owner", "ORBITPAY_DB_NAME": "pay",
	}))
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.ConnConfig
	if c.Host != "10.0.0.5" || c.Port != 6543 || c.User != "owner" || c.Database != "pay" || c.Password != "s3cret" || cfg.MaxConns != 1 {
		t.Errorf("config = %+v max %d", c, cfg.MaxConns)
	}
	def, err := poolConfig(env(map[string]string{"ORBITPAY_DB_PASSWORD": "p"}))
	if err != nil || def.ConnConfig.Host != "127.0.0.1" || def.ConnConfig.Port != 5432 || def.ConnConfig.User != "orbitpay" || def.ConnConfig.Database != "orbitpay" {
		t.Errorf("defaults = %+v, %v", def, err)
	}
}

func TestPoolConfigRefusals(t *testing.T) {
	for name, kv := range map[string]map[string]string{
		"no password":     {},
		"bad port":        {"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_PORT": "http"},
		"port too large":  {"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_PORT": "70000"},
		"unknown sslmode": {"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_SSLMODE": "sometimes"},
	} {
		if cfg, err := poolConfig(env(kv)); err == nil || cfg != nil {
			t.Errorf("%s: want an error, got %v", name, err)
		}
	}
}

func TestScrubKeepsThePasswordOut(t *testing.T) {
	err := scrub(errors.New("failed to connect: password=hunter2 rejected, hunter2"), "hunter2")
	if strings.Contains(err.Error(), "hunter2") || !strings.Contains(err.Error(), "failed to connect") {
		t.Errorf("scrub = %q", err)
	}
}

// Values with spaces, quotes and backslashes arrive intact, and cannot add or change another
// keyword of the connection string.
func TestPoolConfigValuesAreQuoted(t *testing.T) {
	cfg, err := poolConfig(env(map[string]string{
		"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_HOST": "db.example.org sslmode=disable",
		"ORBITPAY_DB_USER": `o'wner\x`, "ORBITPAY_DB_NAME": "n dbname=other",
	}))
	if err != nil {
		t.Fatalf("a quoted value was refused: %v", err)
	}
	c := cfg.ConnConfig
	if c.Host != "db.example.org sslmode=disable" || c.User != `o'wner\x` || c.Database != "n dbname=other" || c.TLSConfig == nil {
		t.Errorf("a value changed the connection: host %q user %q db %q tls %v", c.Host, c.User, c.Database, c.TLSConfig != nil)
	}
}
