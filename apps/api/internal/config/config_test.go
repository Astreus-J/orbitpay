package config

import (
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPAddr != ":8080" || cfg.StellarNetwork != "testnet" || cfg.LogLevel != slog.LevelInfo || cfg.ShutdownTimeout != 15*time.Second {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadRefusesMainnet(t *testing.T) {
	for _, n := range []string{"pubnet", "mainnet", "public", "TESTNET"} {
		_, err := Load(env(map[string]string{"ORBITPAY_STELLAR_NETWORK": n}))
		if err == nil || !strings.Contains(err.Error(), "ORBITPAY_STELLAR_NETWORK") {
			t.Errorf("network %q must be refused, got %v", n, err)
		}
	}
}

func TestLoadReportsAllErrors(t *testing.T) {
	_, err := Load(env(map[string]string{
		"ORBITPAY_LOG_LEVEL":        "loud",
		"ORBITPAY_SHUTDOWN_TIMEOUT": "-1s",
	}))
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"ORBITPAY_LOG_LEVEL", "ORBITPAY_SHUTDOWN_TIMEOUT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}

func TestLoadBlankValueFallsBackToDefault(t *testing.T) {
	cfg, err := Load(env(map[string]string{"ORBITPAY_HTTP_ADDR": "   "}))
	if err != nil || cfg.HTTPAddr != ":8080" {
		t.Fatalf("got %+v, %v", cfg, err)
	}
}

const goodKey = "0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20"

func files(m map[string]string) func(string) ([]byte, error) {
	return func(p string) ([]byte, error) {
		if c, ok := m[p]; ok {
			return []byte(c), nil
		}
		return nil, os.ErrNotExist
	}
}

func TestPaymentsAreOffByDefault(t *testing.T) {
	cfg, err := Load(env(nil))
	if err != nil || cfg.Payments.Enabled || cfg.Payments != (Payments{}) {
		t.Fatalf("payments = %+v, %v; want the zero value", cfg.Payments, err)
	}
}

func TestPaymentsFromEnvironment(t *testing.T) {
	cfg, err := LoadWith(env(map[string]string{
		"ORBITPAY_API_DB_PASSWORD": "pw", "ORBITPAY_CREDENTIAL_SECRET": goodKey,
	}), files(nil))
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Payments
	if !p.Enabled || p.DBHost != "127.0.0.1" || p.DBPort != 5432 || p.DBUser != "orbitpay_app" || p.DBName != "orbitpay" ||
		p.DBPassword != "pw" || p.CredentialKey != goodKey || p.MaxIntentExpiry != 24*time.Hour || p.DBSSLMode != "" {
		t.Errorf("payments = %+v", p)
	}

	cfg, err = LoadWith(env(map[string]string{
		"ORBITPAY_API_DB_PASSWORD_FILE": "/run/pw", "ORBITPAY_CREDENTIAL_SECRET_FILE": "/run/key",
		"ORBITPAY_DB_HOST": "db.internal", "ORBITPAY_DB_PORT": "6432", "ORBITPAY_API_DB_USER": "app", "ORBITPAY_DB_NAME": "pay",
		"ORBITPAY_DB_SSLMODE": "verify-full", "ORBITPAY_INTENT_MAX_EXPIRY": "2h",
	}), files(map[string]string{"/run/pw": "filepw\n", "/run/key": goodKey + "\n"}))
	if err != nil {
		t.Fatal(err)
	}
	p = cfg.Payments
	if p.DBPassword != "filepw" || p.CredentialKey != goodKey || p.DBHost != "db.internal" || p.DBPort != 6432 || p.DBUser != "app" ||
		p.DBName != "pay" || p.DBSSLMode != "verify-full" || p.MaxIntentExpiry != 2*time.Hour {
		t.Errorf("payments = %+v", p)
	}
}

func TestPaymentsConfigurationErrors(t *testing.T) {
	base := func(extra map[string]string) map[string]string {
		m := map[string]string{"ORBITPAY_API_DB_PASSWORD": "pw-secret-value", "ORBITPAY_CREDENTIAL_SECRET": goodKey}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	for name, c := range map[string]struct {
		env  map[string]string
		want string
	}{
		"password without a key":  {map[string]string{"ORBITPAY_API_DB_PASSWORD": "pw-secret-value"}, "ORBITPAY_CREDENTIAL_SECRET"},
		"key without a password":  {map[string]string{"ORBITPAY_CREDENTIAL_SECRET": goodKey}, "ORBITPAY_API_DB_PASSWORD"},
		"both password forms":     {base(map[string]string{"ORBITPAY_API_DB_PASSWORD_FILE": "/run/pw"}), "not both"},
		"unreadable key file":     {map[string]string{"ORBITPAY_API_DB_PASSWORD": "pw-secret-value", "ORBITPAY_CREDENTIAL_SECRET_FILE": "/nope"}, "ORBITPAY_CREDENTIAL_SECRET_FILE"},
		"bad port":                {base(map[string]string{"ORBITPAY_DB_PORT": "http"}), "ORBITPAY_DB_PORT"},
		"zero port":               {base(map[string]string{"ORBITPAY_DB_PORT": "0"}), "ORBITPAY_DB_PORT"},
		"bad sslmode":             {base(map[string]string{"ORBITPAY_DB_SSLMODE": "sometimes"}), "ORBITPAY_DB_SSLMODE"},
		"bad expiry":              {base(map[string]string{"ORBITPAY_INTENT_MAX_EXPIRY": "soon"}), "ORBITPAY_INTENT_MAX_EXPIRY"},
		"zero expiry":             {base(map[string]string{"ORBITPAY_INTENT_MAX_EXPIRY": "0s"}), "ORBITPAY_INTENT_MAX_EXPIRY"},
		"expiry beyond the limit": {base(map[string]string{"ORBITPAY_INTENT_MAX_EXPIRY": "721h"}), "ORBITPAY_INTENT_MAX_EXPIRY"},
	} {
		_, err := LoadWith(env(c.env), files(nil))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v; want one naming %s", name, err, c.want)
			continue
		}
		for _, secret := range []string{"pw-secret-value", goodKey} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: the error repeats a secret", name)
			}
		}
	}
}

// A secret that is set but yields nothing stops the process: an empty secret volume must not
// quietly turn the payment API off.
func TestAnEmptySecretFileIsAnError(t *testing.T) {
	for name, c := range map[string]struct {
		env   map[string]string
		files map[string]string
		want  string
	}{
		"both files empty":    {map[string]string{"ORBITPAY_API_DB_PASSWORD_FILE": "/a", "ORBITPAY_CREDENTIAL_SECRET_FILE": "/b"}, map[string]string{"/a": "", "/b": ""}, "ORBITPAY_API_DB_PASSWORD_FILE"},
		"a lone newline":      {map[string]string{"ORBITPAY_API_DB_PASSWORD_FILE": "/a", "ORBITPAY_CREDENTIAL_SECRET_FILE": "/b"}, map[string]string{"/a": "\n", "/b": "\r\n"}, "the file is empty"},
		"only the key's file": {map[string]string{"ORBITPAY_CREDENTIAL_SECRET_FILE": "/b"}, map[string]string{"/b": ""}, "ORBITPAY_CREDENTIAL_SECRET_FILE"},
		"valid key, empty pw": {map[string]string{"ORBITPAY_API_DB_PASSWORD_FILE": "/a", "ORBITPAY_CREDENTIAL_SECRET": goodKey}, map[string]string{"/a": "\n"}, "ORBITPAY_API_DB_PASSWORD_FILE"},
	} {
		cfg, err := LoadWith(env(c.env), files(c.files))
		if err == nil || !strings.Contains(err.Error(), c.want) || cfg.Payments.Enabled {
			t.Errorf("%s: payments enabled=%v, err=%v; want an error naming %q", name, cfg.Payments.Enabled, err, c.want)
		}
		// The cause is the empty file, not a second, misleading complaint about a missing one.
		if err != nil && strings.Contains(err.Error(), "is set but") {
			t.Errorf("%s: the error blames a variable that is set: %v", name, err)
		}
	}
}

// Only the newline at the end of a file is removed; nothing else is changed.
func TestSecretsAreUsedAsGiven(t *testing.T) {
	cfg, err := LoadWith(env(map[string]string{
		"ORBITPAY_API_DB_PASSWORD_FILE": "/a", "ORBITPAY_CREDENTIAL_SECRET": goodKey,
	}), files(map[string]string{"/a": " pw with spaces \r\n"}))
	if err != nil || cfg.Payments.DBPassword != " pw with spaces " {
		t.Errorf("file: password = %q, err = %v", cfg.Payments.DBPassword, err)
	}
	cfg, err = LoadWith(env(map[string]string{ //nolint:gosec // a fake password, to prove it is used as given
		"ORBITPAY_API_DB_PASSWORD": " inline pw ", "ORBITPAY_CREDENTIAL_SECRET": goodKey,
	}), files(nil))
	if err != nil || cfg.Payments.DBPassword != " inline pw " {
		t.Errorf("inline: password = %q, err = %v", cfg.Payments.DBPassword, err)
	}
}
