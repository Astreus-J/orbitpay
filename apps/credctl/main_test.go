package main

import "testing"

func env(kv map[string]string) func(string) string { return func(k string) string { return kv[k] } }

// The environment maps onto the connection settings; the TLS behaviour itself is tested where
// the pool configuration is built (adapters/postgres).
func TestSettingsFromEnv(t *testing.T) {
	s, err := settingsFromEnv(env(map[string]string{
		"ORBITPAY_DB_PASSWORD": "s3cret", "ORBITPAY_DB_HOST": "10.0.0.5", "ORBITPAY_DB_PORT": "6543",
		"ORBITPAY_DB_USER": "owner", "ORBITPAY_DB_NAME": "pay", "ORBITPAY_DB_SSLMODE": "verify-full",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if s.Host != "10.0.0.5" || s.Port != 6543 || s.User != "owner" || s.Database != "pay" || s.Password != "s3cret" || s.SSLMode != "verify-full" {
		t.Errorf("settings = %+v", s)
	}
	def, err := settingsFromEnv(env(map[string]string{"ORBITPAY_DB_PASSWORD": "p"}))
	if err != nil || def.Host != "127.0.0.1" || def.Port != 5432 || def.User != "orbitpay" || def.Database != "orbitpay" || def.SSLMode != "" {
		t.Errorf("defaults = %+v, %v", def, err)
	}
}

func TestSettingsFromEnvRefusals(t *testing.T) {
	for name, kv := range map[string]map[string]string{
		"no password":    {},
		"bad port":       {"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_PORT": "http"},
		"port too large": {"ORBITPAY_DB_PASSWORD": "p", "ORBITPAY_DB_PORT": "70000"},
	} {
		if _, err := settingsFromEnv(env(kv)); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}
