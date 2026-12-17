// Package config loads and validates the API process configuration from the environment.
//
// Configuration is read once at start-up and validated eagerly: a bad value stops the
// process instead of surfacing later as a payment-time surprise.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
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
	// Payments is the payment API: the database, the credential key and the intent rules. It is
	// the zero value (Enabled false) when the process is not configured for it.
	Payments Payments
}

// Payments configures the payment-intent endpoints. They are served only when the API's database
// password and the credential key are both set; one without the other is an error, so a half
// configured deployment fails at start-up instead of quietly serving nothing.
type Payments struct {
	Enabled bool
	// DB is where the API connects, as a login that is a member of orbitpay_api and nothing more
	// (never the owner that runs the migrations and credctl).
	DBHost, DBUser, DBPassword, DBName, DBSSLMode string
	DBPort                                        uint16
	// CredentialKey is the hex key credentials are hashed with (ADR-0018).
	CredentialKey string
	// MaxIntentExpiry is the furthest an intent's expiry may lie in the future.
	MaxIntentExpiry time.Duration
}

// Networks the process may be configured for.
//
// Only testnet is enabled during the hackathon phase. Mainnet is refused on purpose:
// enabling it is a security decision tracked in the backlog, not a configuration toggle.
var allowedNetworks = map[string]bool{"testnet": true}

// Load builds a Config from a lookup function such as os.LookupEnv. Secrets given as a file
// (ORBITPAY_..._FILE) are read with os.ReadFile.
func Load(lookup func(string) (string, bool)) (Config, error) {
	return LoadWith(lookup, os.ReadFile)
}

// LoadWith is Load with the file reader supplied, for tests.
func LoadWith(lookup func(string) (string, bool), readFile func(string) ([]byte, error)) (Config, error) {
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

	payments, perrs := loadPayments(get, lookup, readFile)
	errs = append(errs, perrs...)
	cfg.Payments = payments

	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

const (
	defaultIntentExpiry   = 24 * time.Hour
	maxConfigurableExpiry = 30 * 24 * time.Hour
)

// loadPayments reads the payment API settings. Secrets are read from NAME_FILE (preferred) or
// NAME; setting both is an error. Error messages name the variable, never its value.
func loadPayments(get func(key, def string) string, lookup func(string) (string, bool), readFile func(string) ([]byte, error)) (Payments, []error) {
	var errs []error
	// A secret comes from NAME_FILE or NAME. It is used as given: only the newline an editor or
	// `echo` leaves at the end of a file is removed, so a password with spaces in it survives.
	// A variable that is set and yields nothing is an error, never "not configured": an empty
	// secret volume must stop the process, not quietly turn the payment API off.
	secret := func(name string) string {
		file, hasFile := lookup(name + "_FILE")
		inline, hasInline := lookup(name)
		hasFile = hasFile && file != ""
		hasInline = hasInline && inline != ""
		switch {
		case hasFile && hasInline:
			errs = append(errs, fmt.Errorf("set %s or %s_FILE, not both", name, name))
			return ""
		case hasFile:
			b, err := readFile(file)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s_FILE: cannot be read", name))
				return ""
			}
			v := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
			if v == "" {
				errs = append(errs, fmt.Errorf("%s_FILE: the file is empty", name))
			}
			return v
		}
		return inline
	}

	password := secret("ORBITPAY_API_DB_PASSWORD")
	key := secret("ORBITPAY_CREDENTIAL_SECRET")
	switch {
	case password == "" && key == "":
		// Not configured, unless a variable was set and failed above: that is already an error.
		return Payments{}, errs
	case len(errs) > 0:
		return Payments{}, errs
	case password == "":
		errs = append(errs, errors.New("ORBITPAY_CREDENTIAL_SECRET is set but ORBITPAY_API_DB_PASSWORD is not: the payment API needs both"))
	case key == "":
		errs = append(errs, errors.New("ORBITPAY_API_DB_PASSWORD is set but ORBITPAY_CREDENTIAL_SECRET is not: the payment API needs both"))
	}

	p := Payments{
		Enabled:       true,
		DBHost:        get("ORBITPAY_DB_HOST", "127.0.0.1"),
		DBUser:        get("ORBITPAY_API_DB_USER", "orbitpay_app"),
		DBPassword:    password,
		DBName:        get("ORBITPAY_DB_NAME", "orbitpay"),
		DBSSLMode:     get("ORBITPAY_DB_SSLMODE", ""),
		CredentialKey: key,
	}
	port, err := strconv.ParseUint(get("ORBITPAY_DB_PORT", "5432"), 10, 16)
	if err != nil || port == 0 {
		errs = append(errs, errors.New("ORBITPAY_DB_PORT is not a port"))
	}
	p.DBPort = uint16(port)
	switch p.DBSSLMode {
	case "", "disable", "require", "verify-ca", "verify-full":
	default:
		errs = append(errs, errors.New("ORBITPAY_DB_SSLMODE must be disable, require, verify-ca or verify-full"))
	}
	d, err := time.ParseDuration(get("ORBITPAY_INTENT_MAX_EXPIRY", defaultIntentExpiry.String()))
	switch {
	case err != nil:
		errs = append(errs, fmt.Errorf("ORBITPAY_INTENT_MAX_EXPIRY: %w", err))
	case d <= 0 || d > maxConfigurableExpiry:
		errs = append(errs, errors.New("ORBITPAY_INTENT_MAX_EXPIRY must be positive and at most 720h"))
	default:
		p.MaxIntentExpiry = d
	}
	return p, errs
}
