// Command api is the OrbitPay HTTP API process (the composition root of the modular monolith).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Astreus-J/orbitpay/apps/api/internal/config"
	"github.com/Astreus-J/orbitpay/apps/api/internal/httpapi"
	"github.com/Astreus-J/orbitpay/services/kernel"
)

// version is set at build time: -ldflags "-X main.version=<value>".
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "orbitpay-api:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var routes []httpapi.Option
	if cfg.Payments.Enabled {
		var release func()
		routes, release, err = buildPayments(ctx, cfg.Payments, kernel.SystemClock{}, log)
		if err != nil {
			return fmt.Errorf("payment API: %w", err)
		}
		defer release()
		log.Info("payment API enabled", "database", cfg.Payments.DBHost, "max_intent_expiry", cfg.Payments.MaxIntentExpiry.String())
	} else {
		log.Warn("payment API disabled: set ORBITPAY_API_DB_PASSWORD and ORBITPAY_CREDENTIAL_SECRET to serve /v1/payment-intents")
	}

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           httpapi.New(log, version, cfg.StellarNetwork, routes...),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", cfg.HTTPAddr, "network", cfg.StellarNetwork, "version", version)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}
