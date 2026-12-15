// Package config loads and validates the API process configuration from the environment.
//
// Configuration is read once at start-up and validated eagerly: a bad value stops the
// process instead of surfacing later as a payment-time surprise.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

// Config is the validated runtime configuration of the API process.
type Config struct {
	// HTTPAddr is the listen address, for example ":8080".
	HTTPAddr string
	// StellarNetwork is the Stellar network OrbitPay is allowed to talk to.
	StellarNetwork string
	// LogLevel is the minimum slog level.
	LogLevel slog.Level
	// ShutdownTimeout bounds graceful shutdown.
	ShutdownTimeout time.Duration
}

// Networks the process may be configured for.
//
// Only testnet is enabled during the hackathon phase. Mainnet is refused on purpose:
// enabling it is a security decision tracked in the backlog, not a configuration toggle.
var allowedNetworks = map[string]bool{"testnet": true}

// Load builds a Config from a lookup function such as os.LookupEnv.
func Load(lookup func(string) (string, bool)) (Config, error) {
	get := func(key, def string) string {
		if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
		return def
	}

	cfg := Config{
		HTTPAddr:       get("ORBITPAY_HTTP_ADDR", ":8080"),
		StellarNetwork: get("ORBITPAY_STELLAR_NETWORK", "testnet"),
	}

	var errs []error

	if !allowedNetworks[cfg.StellarNetwork] {
		errs = append(errs, fmt.Errorf("ORBITPAY_STELLAR_NETWORK=%q is not allowed (allowed: testnet)", cfg.StellarNetwork))
	}

	if err := cfg.LogLevel.UnmarshalText([]byte(get("ORBITPAY_LOG_LEVEL", "info"))); err != nil {
		errs = append(errs, fmt.Errorf("ORBITPAY_LOG_LEVEL: %w", err))
	}

	d, err := time.ParseDuration(get("ORBITPAY_SHUTDOWN_TIMEOUT", "15s"))
	switch {
	case err != nil:
		errs = append(errs, fmt.Errorf("ORBITPAY_SHUTDOWN_TIMEOUT: %w", err))
	case d <= 0:
		errs = append(errs, errors.New("ORBITPAY_SHUTDOWN_TIMEOUT must be positive"))
	default:
		cfg.ShutdownTimeout = d
	}

	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
