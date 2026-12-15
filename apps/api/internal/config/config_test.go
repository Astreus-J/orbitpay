package config

import (
	"log/slog"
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
