package main

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/Astreus-J/orbitpay/adapters/postgres"
	"github.com/Astreus-J/orbitpay/adapters/stellar"
	"github.com/Astreus-J/orbitpay/apps/api/internal/config"
	"github.com/Astreus-J/orbitpay/apps/api/internal/httpapi"
	"github.com/Astreus-J/orbitpay/services/access"
	"github.com/Astreus-J/orbitpay/services/kernel"
	paymentengine "github.com/Astreus-J/orbitpay/services/payment-engine"
)

// buildPayments wires the payment-intent endpoints: the database (as the API's own least
// privileged login), the credential check and the payment engine. It returns the routes to mount
// and the function that releases the database.
//
// It fails, so the process does not start, if the database cannot be reached, if the login is
// not a plain member of orbitpay_api (an owner or a superuser could write credentials), or if
// the credential key is unusable.
func buildPayments(ctx context.Context, cfg config.Payments, clock kernel.Clock, log *slog.Logger) ([]httpapi.Option, func(), error) {
	pepper, err := access.ParsePepper(cfg.CredentialKey)
	if err != nil {
		return nil, nil, fmt.Errorf("ORBITPAY_CREDENTIAL_SECRET: %w", err)
	}
	pool, err := postgres.Open(ctx, postgres.ConnSettings{
		Host: cfg.DBHost, Port: cfg.DBPort, User: cfg.DBUser, Password: cfg.DBPassword,
		Database: cfg.DBName, SSLMode: cfg.DBSSLMode, MaxConns: 10,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("connecting to the database: %w", err)
	}
	if err := postgres.CheckAPIRole(ctx, pool); err != nil {
		pool.Close()
		return nil, nil, err
	}
	intents, err := postgres.NewStore(pool, clock)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	creds, err := postgres.NewCredentialStore(pool)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	auth, err := access.NewAuthenticator(creds, pepper)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	catalog, err := paymentCatalog()
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	svc, err := paymentengine.NewService(intents, clock, kernel.RandomIDs{}, paymentengine.Rules{Catalog: catalog, MaxExpiry: cfg.MaxIntentExpiry})
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	return httpapi.PaymentIntentRoutes(log, auth, svc), pool.Close, nil
}

// paymentCatalog says what this deployment accepts: the assets of the Stellar testnet (lumens and
// USDC) and nothing else, with the Stellar adapter's address check, the only one that knows what an
// account looks like. No other network is enabled and no cross-network route exists. Creating an
// intent only records it: nothing in this process prepares or submits a payment yet.
func paymentCatalog() (paymentengine.Catalog, error) {
	return paymentengine.NewStaticCatalog(
		stellar.TestnetAssets(), nil,
		map[kernel.Network]paymentengine.AddressCanonicalizer{kernel.StellarTestnet: stellar.CanonicalAddress},
	)
}
